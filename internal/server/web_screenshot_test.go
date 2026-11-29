package server

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/css"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	cdruntime "github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/prompts"
)

const (
	screenshotCount    = 412
	screenshotChromium = "156.0.8078.114-1~deb13u1"
	screenshotFonts    = "1:20240730+repack1-1"
	screenProject      = "fixture-project"
	screenNamespace    = "/mash/kioku"
	screenSession      = "fixture-web-session"
	screenWikiHeading  = "Kioku の開発ノート"
	screenViewTitle    = "Project map"
	screenJobReason    = "Generation failed for [project]: budget exceeded before publishing the new Wiki."
)

type webScreenCase struct {
	name, path, role, headingJA, headingEN string
	status                                 int
	project                                bool
}

var webScreenCases = []webScreenCase{
	{"project-owner", screenNamespace, "owner", screenWikiHeading, screenWikiHeading, 200, true},
	{"project-member", screenNamespace, "member", screenWikiHeading, screenWikiHeading, 200, true},
	{"project-unpublished", screenNamespace, "owner", "", "", 200, true},
	{"project-failed-view", screenNamespace, "owner", screenWikiHeading, screenWikiHeading, 200, true},
	{"project-source-open", screenNamespace, "owner", screenWikiHeading, screenWikiHeading, 200, true},
	{"project-wiki-language", screenNamespace, "owner", screenWikiHeading, screenWikiHeading, 200, true},
	{"project-view-presets", screenNamespace, "owner", screenWikiHeading, screenWikiHeading, 200, true},
	{"jobs-history", screenNamespace + "/jobs", "owner", "生成ジョブ", "Generation jobs", 200, false},
	{"jobs-empty", screenNamespace + "/jobs", "member", "生成ジョブ", "Generation jobs", 200, false},
	{"view-owner", screenNamespace + "/views/project-map", "owner", screenViewTitle, screenViewTitle, 200, false},
	{"view-member", screenNamespace + "/views/project-map", "member", screenViewTitle, screenViewTitle, 200, false},
	{"view-wiki", screenNamespace + "/views/wiki", "owner", "Wiki", "Wiki", 200, false},
	{"view-no-language", screenNamespace + "/views/project-map", "member", screenViewTitle, screenViewTitle, 200, false},
	{"view-invalid-language", screenNamespace + "/views/project-map", "member", screenViewTitle, screenViewTitle, 200, false},
	{"home-anonymous", "/", "", "原資料に基づく、チームの共有知識。", "Shared context, grounded in sources.", 200, false},
	{"home-logged-in", "/", "owner", "原資料に基づく、チームの共有知識。", "Shared context, grounded in sources.", 200, false},
	{"not-found-anonymous", "/mash/unknown", "", "ページが見つかりません", "Page not found", 404, false},
	{"not-found-logged-in", "/mash/unknown", "owner", "ページが見つかりません", "Page not found", 404, false},
	{"signup-initial", "", "", "アカウントを作成", "Create an account", 200, false},
	{"signup-invalid", "", "", "アカウントを作成", "Create an account", 400, false},
	{"signup-denied", "", "", "このログイン ID では Kioku のアカウントを作れません。管理者に問い合わせてください。", "This sign-in ID cannot create a Kioku account. Contact your administrator.", 403, false},
	{"cli-expired", "", "", "CLI ログインの期限が切れました。kioku login をもう一度実行してください。", "CLI login expired; run kioku login again", 410, false},
	{"connector-consent", "", "owner", "Kioku コネクターを許可", "Authorize Kioku connector", 200, false},
	{"invite", "/invite/fixture-invitation", "", "プロジェクトへの招待", "Project invitation", 200, false},
}

func screenText(lang, ja, en string) string {
	if lang == "ja" {
		return ja
	}
	return en
}

func (tc webScreenCase) hasViewDocument() bool {
	return strings.HasSuffix(tc.path, "/views/project-map")
}

func (tc webScreenCase) hasLanguageLinks() bool {
	return tc.path != "" && tc.name != "invite"
}

func newScreenshotBrowser(t *testing.T) context.Context {
	t.Helper()
	binary := os.Getenv("KIOKU_CHROME")
	if binary == "" {
		if os.Getenv("KIOKU_REQUIRE_SCREENSHOTS") == "1" {
			t.Fatal("KIOKU_CHROME is required by the screenshot runner")
		}
		t.Skip("KIOKU_CHROME is unset; use make screenshots")
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != "arm64" || os.Getenv("KIOKU_REQUIRE_SCREENSHOTS") != "1" {
		t.Fatal("run browser tests in the pinned linux/arm64 image with make screenshots")
	}
	versionCtx, cancelVersion := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancelVersion()
	for _, pkg := range []struct{ name, version string }{
		{"chromium", screenshotChromium}, {"fonts-noto-cjk", screenshotFonts},
	} {
		out, err := exec.CommandContext(versionCtx, "dpkg-query", "-W", "-f", "${Version}", pkg.name).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != pkg.version {
			t.Fatalf("%s version = %q (%v), want %s", pkg.name, out, err, pkg.version)
		}
	}
	opts := append(slices.Clone(chromedp.DefaultExecAllocatorOptions[:]),
		chromedp.ExecPath(binary), chromedp.NoSandbox, chromedp.DisableGPU,
		chromedp.Flag("disable-dev-shm-usage", true), chromedp.Flag("force-color-profile", "srgb"),
		chromedp.Flag("lang", "ja-JP"), chromedp.Flag("hide-scrollbars", true))
	alloc, stop := chromedp.NewExecAllocator(t.Context(), opts...)
	t.Cleanup(stop)
	browser, closeBrowser := chromedp.NewContext(alloc)
	t.Cleanup(closeBrowser)
	timeout := time.AfterFunc(30*time.Second, closeBrowser)
	err := chromedp.Do(browser)
	timeout.Stop()
	if err != nil {
		t.Fatal("starting Chrome:", err)
	}
	return browser
}

func screenCall[P, R any](method cdp.Command[P, R], params P) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
		_, err := cdp.Call(ctx, target, method, params)
		return err
	})
}

func screenContext(t *testing.T, browser context.Context, width int, scheme string) context.Context {
	t.Helper()
	tab, closeTab := chromedp.NewContext(browser, chromedp.WithNewBrowserContext())
	t.Cleanup(closeTab)
	ctx, cancel := context.WithTimeout(tab, 20*time.Second)
	t.Cleanup(cancel)
	fixtureCheck(t, chromedp.Do(ctx, chromedp.EmulateViewport(int64(width), 900),
		screenCall(emulation.SetTimezoneOverride, emulation.SetTimezoneOverrideParams{TimezoneID: "UTC"}),
		screenCall(emulation.SetEmulatedMedia, emulation.SetEmulatedMediaParams{Features: []*emulation.MediaFeature{
			{Name: "prefers-color-scheme", Value: scheme}, {Name: "prefers-reduced-motion", Value: "reduce"},
		}}),
	))
	return ctx
}

func screenAcceptLanguage(t *testing.T, ctx context.Context, lang string) {
	t.Helper()
	fixtureCheck(t, chromedp.Do(ctx, screenCall(network.Enable, network.EnableParams{}),
		screenCall(network.SetExtraHTTPHeaders, network.SetExtraHTTPHeadersParams{
			Headers: network.Headers{"Accept-Language": lang},
		}),
	))
}

func screenSetCookie(t *testing.T, ctx context.Context, base, name, value string) {
	t.Helper()
	fixtureCheck(t, chromedp.Do(ctx, screenCall(network.SetCookie, network.SetCookieParams{Name: name, Value: value, URL: base + "/", Path: "/", SameSite: network.CookieSameSiteLax, HTTPOnly: new(true)})))
}

func recordScreenshotResponse(t *testing.T, ctx context.Context, want int, actions ...chromedp.Action[chromedp.Void]) {
	t.Helper()
	response, err := chromedp.RunResponse(ctx, actions...)
	fixtureCheck(t, err)
	if response == nil || response.Status != int64(want) || !strings.HasPrefix(response.MimeType, "text/html") {
		t.Fatalf("navigation response = %+v, want HTML %d", response, want)
	}
}

func seedScreenProject(t *testing.T, e *e2e, s *Server, tc webScreenCase) {
	t.Helper()
	at := webFixtureTime.UnixMilli()
	expires := time.Now().Add(time.Hour).UnixMilli()
	hasView := tc.hasViewDocument()
	hasFailedView := tc.name == "project-failed-view"
	var bundleHash *string
	if hasView || hasFailedView {
		lang := ` lang="ja"`
		switch tc.name {
		case "view-no-language":
			lang = ""
		case "view-invalid-language":
			lang = ` lang="invalid_tag"`
		}
		b := viewZIPFixture(t, map[string][]byte{
			"index.html": []byte(`<!doctype html><html` + lang + `><head><meta charset="utf-8"><title>Project map</title></head><body><h1>今週の状況</h1><p>Wiki を更新しました。</p><a href="wiki/overview.md">実装メモ</a></body></html>`),
		})
		hash := model.HashContent(b)
		fixtureCheck(t, s.Blobs.Put(t.Context(), model.ViewContentKey(screenProject, "fixture-map", hash), b))
		bundleHash = store.NullableString(string(hash))
	}
	fixtureCheck(t, e.db.Write(t.Context(), func(q *store.Queries) error {
		uid := "fixture-user"
		if err := q.PutUser(store.UserRow{ID: uid, Email: "reader@example.com", Data: store.UserData{Name: "Kioku User"}}); err != nil {
			return err
		}
		if err := q.PutOrganization(store.OrganizationRow{ID: "fixture-org", Slug: "mash", Data: store.OrganizationData{Name: "Kioku", Created: at}}); err != nil {
			return err
		}
		if err := q.PutProject(store.ProjectRow{ID: screenProject, OrgID: "fixture-org", Slug: "kioku", Created: at, Data: store.ProjectData{Name: "Kioku 開発", WikiLanguage: "fr-CA"}}); err != nil {
			return err
		}
		role := tc.role
		if role == "" {
			role = "owner"
		}
		if err := q.PutProjectMember(screenProject, uid, role); err != nil {
			return err
		}
		raw, err := store.EncodeSessionData(store.IdentitySessionData{})
		if err != nil {
			return err
		}
		if err := q.PutSession(store.SessionRow{ID: auth.Hash(screenSession), Kind: "user", Status: "active", UserID: uid, Created: at, Expires: expires, Data: raw}); err != nil {
			return err
		}
		if tc.name == "invite" {
			return q.PutInvite(store.InviteRow{ID: "fixture-invite", ProjectID: screenProject, CreatedBy: uid, Expires: expires, TokenHash: auth.Hash("fixture-invitation")})
		}
		view := store.ViewRow{ProjectID: screenProject, ID: "fixture-map", Slug: "project-map", CreatedAt: new(at + 1000), BundleHash: bundleHash,
			Data: store.ViewData{Title: store.NullableString(screenViewTitle), Prompt: store.NullableString("Wiki の現在地と次の予定をまとめる。"), Status: store.NullableString("pending")}}
		if hasView || hasFailedView {
			view.Data.Status = store.NullableString("completed")
			view.Data.GeneratedAt = &at
			view.Data.JobID = store.NullableString("job-map")
			view.Data.WikiSnapshotID = store.NullableString("web-" + screenProject)
		}
		if hasFailedView {
			view.Data.Status = store.NullableString("failed")
			view.Data.Error = store.NullableString("budget exceeded")
		}
		if err := q.PutView(view); err != nil {
			return err
		}
		if tc.name == "jobs-history" {
			for i, status := range []string{"completed", "failed", "queued", "failed"} {
				data := store.JobData{UserID: uid, AgentBudgetCents: 50, Automatic: i%2 == 0}
				switch i {
				case 1:
					data.Error = store.NullableString(strings.ReplaceAll(screenJobReason, "[project]", screenProject))
				case 3:
					data.Error = store.NullableString("invalid output: provider error 7")
				}
				if err := q.PutJob(store.JobRow{ID: fmt.Sprintf("generation-2026-11-28-%02d", i+1), ProjectID: screenProject, Kind: "generate", Status: status, Created: at + int64(i)*60_000, Data: data}); err != nil {
					return err
				}
			}
		}
		return nil
	}))
	if tc.project && tc.name != "project-unpublished" || tc.name == "view-wiki" || hasView {
		publishWebWiki(t, e.db, s.Blobs, screenProject, map[string]string{
			"wiki/index.md": "# " + screenWikiHeading + "\n\n" +
				"プロジェクトの決定事項と根拠を集めた Wiki です。関連資料は [実装メモ](overview.md) を参照してください。This workspace keeps the implementation notes close to their sources.\n\n" +
				"## 開発と検証\n\n- Web 画面と CLI の契約を検証する\n- ライト・ダーク両方の表示を確認する\n\n" +
				"  ```sh\n  kioku -n mash/kioku pull --description \"Implementation decisions, verification steps, release notes, and the source of each change.\"\n  ```\n\n" +
				"| コンポーネント | 実行環境 | 確認項目 | ビューポート | 書体 | 検証結果 | 撮影枚数 |\n" +
				"| --- | --- | --- | --- | --- | --- | ---: |\n" +
				"| Wiki ビューアー | Chromium | Markdown テーブル | モバイルとデスクトップ | Geist Sans | 確認済み | 8 |\n",
			"wiki/overview.md":      "# 実装メモ\n",
			"wiki/source-screen.md": "# 入力資料\n",
			"wiki/log.md":           "# Publication log\n",
		})
	}
}

func screenFixture(t *testing.T, tc webScreenCase) (string, []*http.Cookie) {
	t.Helper()
	var s *Server
	allowlist := ""
	if tc.name == "signup-denied" || tc.name == "cli-expired" {
		allowlist = "nature.global"
	}
	allowed, err := ParseSignupAllowlist(allowlist)
	fixtureCheck(t, err)
	e := newConfiguredE2E(t, func(server *Server) {
		s = server
		s.Config.SignupAllowlist = allowed
		if tc.name == "invite" {
			s.Config.BaseURL = "https://kioku.example"
		}
		if strings.HasPrefix(tc.name, "signup") || tc.name == "cli-expired" {
			s.Config.Providers = testOAuthProviders(t, s.Config.BaseURL, map[string]oauthTestLogin{
				"outside": {subject: "Aki", email: "aki@nature.global", userInfoHD: "nature.global"},
			})
		}
	})
	seedScreenProject(t, e, s, tc)
	var cookies []*http.Cookie
	if tc.role != "" {
		cookies = append(cookies, &http.Cookie{Name: "kioku_session", Value: screenSession})
	}
	switch tc.name {
	case "signup-initial", "signup-invalid", "signup-denied":
		req := e.oauthCallbackRequest("/auth/google/start", "outside", "")
		return req.URL.String(), req.Cookies()
	case "cli-expired":
		a := e.startLoopback()
		req := e.oauthCallbackRequest(a.startURL, "outside", "")
		_, err := e.signupSQL().ExecContext(t.Context(), "UPDATE sessions SET expires=0 WHERE id=?", auth.Hash(a.device))
		fixtureCheck(t, err)
		return req.URL.String(), req.Cookies()
	case "connector-consent":
		const redirect = "https://client.example:8443/oauth/callback"
		var client struct {
			ID string `json:"client_id"`
		}
		e.expect(e.call("POST", "/oauth/register", "", map[string]any{"client_name": "Claude", "redirect_uris": []string{redirect}}), 201, &client)
		form := url.Values{"client_id": {client.ID}, "redirect_uri": {redirect}, "response_type": {"code"}, "state": {"fixture-state"},
			"code_challenge_method": {"S256"}, "code_challenge": {auth.Challenge("fixed-screen-verifier")}}
		return e.url + "/oauth/authorize?" + form.Encode(), cookies
	default:
		return e.url + tc.path, cookies
	}
}

func screenEval[T any](t *testing.T, ctx context.Context, expr string) T {
	t.Helper()
	result, err := chromedp.Run(ctx, chromedp.Evaluate[T](expr))
	fixtureCheck(t, err)
	return result
}

func runScreenJS(t *testing.T, ctx context.Context, script string) {
	t.Helper()
	fixtureCheck(t, chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, target *chromedp.Target) error {
		result, err := cdp.Call(ctx, target, cdruntime.Evaluate, cdruntime.EvaluateParams{
			Expression: script, AwaitPromise: new(true), ReturnByValue: new(true),
		})
		if err == nil && result.ExceptionDetails != nil {
			return fmt.Errorf("page JavaScript: %s (%+v)", result.ExceptionDetails.Text, result.ExceptionDetails.Exception)
		}
		return err
	})))
}

func prepareScreen(t *testing.T, ctx context.Context, tc webScreenCase, lang string) {
	t.Helper()
	screenAcceptLanguage(t, ctx, lang)
	address, cookies := screenFixture(t, tc)
	parsed, err := url.Parse(address)
	fixtureCheck(t, err)
	for _, cookie := range cookies {
		screenSetCookie(t, ctx, parsed.Scheme+"://"+parsed.Host, cookie.Name, cookie.Value)
	}
	first := tc.status
	if tc.name == "signup-invalid" {
		first = 200
	}
	recordScreenshotResponse(t, ctx, first, chromedp.Navigate(address))
	switch tc.name {
	case "signup-invalid":
		recordScreenshotResponse(t, ctx, tc.status,
			chromedp.SetValue(chromedp.CSS("input[name=slug]"), "assets"),
			chromedp.Click(chromedp.CSS("form button")))
	case "project-source-open":
		fixtureCheck(t, chromedp.Do(ctx, chromedp.Click(chromedp.CSS(".project-columns section details:not(.wiki-language) > summary"))))
	case "project-wiki-language":
		fixtureCheck(t, chromedp.Do(ctx, chromedp.Click(chromedp.CSS(".wiki-language > summary"))))
	case "project-view-presets":
		fixtureCheck(t, chromedp.Do(ctx, chromedp.Click(chromedp.CSS(".views-sidebar .view-settings > summary"))))
	}
	runScreenJS(t, ctx, `(async () => {
	  const style = document.createElement('style');
	  style.textContent = '* { animation: none !important; transition: none !important; caret-color: transparent !important; }';
	  document.head.append(style);
	  await document.fonts.ready;
	  const form = document.querySelector('details.wiki-language[open] form, .views-sidebar details[open] form');
	  if (form) form.scrollIntoView({block: 'center', behavior: 'instant'});
	  await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
	})()`)
}

type screenDOM struct {
	Lang, Heading                                                         string
	HasRemovedText, Namespace, Overflow, DetailsOpen, Iframe, WikiDetails bool
	Background, Foreground, Muted, Link, Line, ControlLine, Font, Mono    string
	Columns, PageHeight                                                   int
	Paragraph, ParagraphMax, Paragraph40IC, Code, FileList                float64
	ScrollCode, ScrollTable, ScrollWikiTable                              bool
}

func inspectScreen(t *testing.T, ctx context.Context, tc webScreenCase, width int, scheme, lang string) {
	t.Helper()
	got := screenEval[screenDOM](t, ctx, `(() => {
	  const q = s => document.querySelector(s), body = getComputedStyle(document.body);
	  const style = el => el && getComputedStyle(el);
	  const link = q('main a[href]') || q('header a[href]:not(.brand, .login)');
	  // Native checkboxes and radios do not use the CSS border.
	  const input = q('input:not([type=hidden], [type=checkbox], [type=radio])');
	  const measure = s => q(s)?.getBoundingClientRect().width || 0;
	  const overflow = s => !!q(s) && q(s).scrollWidth > q(s).clientWidth;
	  const grid = q('.project-columns'), p = q('.wiki-body p');
	  const wikiTable = q('.wiki-body .table-scroll > table');
	  const wikiScroll = wikiTable?.parentElement;
	  let scrollWikiTable = false;
	  if (wikiScroll) {
	    wikiScroll.scrollLeft = 1;
	    scrollWikiTable = wikiScroll.scrollLeft > 0;
	    wikiScroll.scrollLeft = 0;
	  }
	  let paragraph40ic = 0;
	  if (p) {
	    const probe = document.createElement('span');
	    probe.style.cssText = 'position:absolute;visibility:hidden;width:40ic';
	    p.append(probe);
	    paragraph40ic = probe.getBoundingClientRect().width;
	    probe.remove();
	  }
	  return {
	    Lang: document.documentElement.getAttribute('lang'),
	    Heading: q('main h1')?.textContent.trim() || '',
	    HasRemovedText: /Shared project context|ログイン済み/.test(q('header').textContent),
	    Namespace: !!q('header .namespace'),
	    Overflow: document.documentElement.scrollWidth > innerWidth,
	    DetailsOpen: !!q('.project-columns section details[open]:not(.wiki-language)'),
	    Iframe: !!q('iframe.view-content[sandbox]'),
	    WikiDetails: !!q('.project-columns section details:not(.wiki-language)'),
	    Background: body.backgroundColor,
	    Foreground: body.color,
	    Muted: style(q('small, .muted'))?.color || '',
	    Link: style(link)?.color || '',
	    Line: getComputedStyle(q('header')).borderBottomColor,
	    ControlLine: style(input)?.borderTopColor || '',
	    Font: body.fontFamily,
	    Mono: q('pre, code') ? getComputedStyle(q('pre, code')).fontFamily : body.getPropertyValue('--mono').trim(),
	    Columns: grid ? getComputedStyle(grid).gridTemplateColumns.split(' ').length : 0,
	    PageHeight: innerHeight,
	    Paragraph: measure('.wiki-body p'),
	    ParagraphMax: p ? parseFloat(getComputedStyle(p).maxWidth) : 0,
	    Paragraph40IC: paragraph40ic,
	    Code: measure('.wiki-body li > pre'),
	    FileList: measure('.wiki-files'),
	    ScrollCode: overflow('.wiki-body li > pre'),
	    ScrollTable: overflow('.table-scroll'),
	    ScrollWikiTable: scrollWikiTable,
	  };
	})()`)
	if got.Lang != lang || got.Heading != screenText(lang, tc.headingJA, tc.headingEN) || got.HasRemovedText || got.Namespace != (tc.project || strings.HasPrefix(tc.name, "jobs-")) ||
		got.Iframe != tc.hasViewDocument() ||
		got.DetailsOpen != (tc.name == "project-source-open") ||
		got.WikiDetails != (tc.project && tc.name != "project-unpublished") || got.PageHeight != 900 || got.Overflow {
		t.Fatalf("page DOM differs for %s: %+v", tc.name, got)
	}
	colors := []string{"rgb(255, 255, 255)", "rgb(23, 23, 23)", "rgb(230, 230, 230)"}
	muted, link, controlLine := "rgb(77, 77, 77)", "rgb(0, 100, 226)", "rgb(144, 144, 144)"
	if scheme == "dark" {
		colors = []string{"rgb(10, 10, 10)", "rgb(237, 237, 237)", "rgb(46, 46, 46)"}
		muted, link, controlLine = "rgb(161, 161, 161)", "rgb(80, 168, 255)", "rgb(98, 98, 98)"
	}
	if actual := []string{got.Background, got.Foreground, got.Line}; !slices.Equal(actual, colors) ||
		got.Muted != "" && got.Muted != muted || got.Link != "" && got.Link != link ||
		got.ControlLine != "" && got.ControlLine != controlLine ||
		!strings.HasPrefix(got.Font, `"Geist Sans"`) || !strings.HasPrefix(got.Mono, `"Geist Mono"`) {
		t.Fatalf("unexpected color palette or font-family: %+v", got)
	}
	if tc.project {
		want := 1
		if width > 760 {
			want = 2
		}
		if got.Columns != want {
			t.Fatalf("project grid at %d = %d columns, want %d", width, got.Columns, want)
		}
		if width == 1280 && tc.name != "project-unpublished" {
			if got.Paragraph <= 0 || got.Paragraph > got.Paragraph40IC+1 || math.Abs(got.ParagraphMax-got.Paragraph40IC) > 1 ||
				got.Code <= got.Paragraph || tc.name == "project-source-open" && got.FileList <= got.Paragraph {
				t.Fatalf("Wiki measure also constrains code/files, or not prose: %+v", got)
			}
		}
		if width == 375 && tc.name != "project-unpublished" {
			if !got.ScrollCode || !got.ScrollWikiTable {
				t.Fatalf("long Wiki code or table does not scroll inside its frame: %+v", got)
			}
		}
	}
	if width == 375 && tc.name == "jobs-history" && !got.ScrollTable {
		t.Fatal("jobs table does not scroll inside its frame")
	}
	if scheme == "dark" && got.Iframe {
		if bg := screenEval[string](t, ctx, `getComputedStyle(document.querySelector('iframe.view-content')).backgroundColor`); bg != "rgb(255, 255, 255)" {
			t.Fatalf("View iframe background in dark mode = %q, want white", bg)
		}
	}
	inspectScreenLanguage(t, ctx, tc, lang)
	if tc.name == "view-owner" {
		const settings = `document.querySelector('.view-settings > summary')`
		checkScreenText(t, ctx, settings+`?.textContent.trim()`, screenText(lang, "View の設定", "View settings"))
		runScreenJS(t, ctx, `(() => {
		  const summary = `+settings+`;
		  summary.scrollIntoView({block: 'center', behavior: 'instant'});
		  const rect = summary.getBoundingClientRect();
		  if (!summary.checkVisibility({visibilityProperty: true, opacityProperty: true}) ||
		      rect.height <= 0 || rect.top < 0 || rect.bottom > innerHeight) {
		    throw Error('View settings summary is not visible in the viewport');
		  }
		})()`)
	}
}

func checkScreenText(t *testing.T, ctx context.Context, expr, want string) {
	t.Helper()
	if got := screenEval[string](t, ctx, "("+expr+") ?? ''"); got != want {
		t.Fatalf("%s = %q, want %q", expr, got, want)
	}
}

func inspectScreenLanguage(t *testing.T, ctx context.Context, tc webScreenCase, lang string) {
	t.Helper()
	links := screenEval[[]struct{ Text, Path, Choice, Return, Lang, HrefLang string }](t, ctx, `Array.from(
	  document.querySelectorAll('a[href^="/settings/language"]'), a => {
	    const url = new URL(a.href);
	    return {Text: a.textContent.trim(), Path: url.pathname, Choice: url.searchParams.get('lang'),
	      Return: url.searchParams.get('return'), Lang: a.lang, HrefLang: a.hreflang};
	  })`)
	if tc.hasLanguageLinks() {
		other := screenText(lang, "en", "ja")
		if len(links) != 2 || links[0].Text != screenText(lang, "English", "日本語") ||
			links[0].Choice != other || links[0].Lang != other || links[0].HrefLang != other ||
			links[1].Text != screenText(lang, "自動", "Auto") || links[1].Choice != "auto" {
			t.Fatalf("unexpected language links: %+v", links)
		}
		target := screenEval[string](t, ctx, "location.pathname + location.search")
		for _, link := range links {
			if link.Path != "/settings/language" || link.Return != target {
				t.Fatalf("wrong language link return for %q: %+v", target, link)
			}
		}
	} else if len(links) != 0 {
		t.Fatalf("unexpected language links: %+v", links)
	}

	if tc.project {
		inspectScreenProjectSettings(t, ctx, tc, lang)
	}
	if strings.HasPrefix(tc.name, "view-") {
		want := ""
		if tc.name == "view-owner" || tc.name == "view-member" {
			want = screenText(lang, "出力の言語: ja", "Output language: ja")
		}
		checkScreenText(t, ctx, `Array.from(document.querySelectorAll('main small'), el => el.textContent.trim())
		  .filter(text => /^(出力の言語|Output language):/.test(text)).join(' | ')`, want)
		if tc.hasViewDocument() {
			if !screenEval[bool](t, ctx, `document.querySelector('iframe.view-content')?.getAttribute('sandbox') === ''`) {
				t.Fatal("View iframe must not grant any sandbox permissions")
			}
		}
		if tc.role == "owner" {
			checkScreenUnknownLanguage(t, ctx, "form[data-view-action=PATCH] textarea[name=prompt]")
		} else if screenEval[bool](t, ctx, `!!document.querySelector('.view-settings')`) {
			t.Fatal("View settings must not exist for a member")
		}
	}
	switch tc.name {
	case "jobs-history":
		checkScreenText(t, ctx, `document.querySelector('.table-scroll table')?.getAttribute('aria-label')`, screenText(lang, "ジョブ履歴", "Job history"))
		type jobReason struct {
			Text string
			Raw  bool
		}
		reasons := screenEval[[]jobReason](t, ctx, `Array.from(document.querySelectorAll('tbody td:last-child'), el => ({
		  Text: el.textContent.trim(), Raw: el.getAttribute('lang') === ''
		})).filter(reason => reason.Text !== '—')`)
		want := []jobReason{
			{Text: screenText(lang, "無効な出力: provider error 7", "invalid output: provider error 7")},
			{Text: screenJobReason, Raw: true},
		}
		if !slices.Equal(reasons, want) {
			t.Fatalf("unexpected job reasons (including lang): %+v, want %+v", reasons, want)
		}
	case "jobs-empty":
		checkScreenText(t, ctx, `document.querySelector('main h1 + p')?.textContent.trim()`, screenText(lang, "生成ジョブはまだありません", "No generation jobs yet"))
	case "signup-initial", "signup-invalid":
		checkScreenText(t, ctx, `document.querySelector('input[name=slug]')?.labels[0]?.textContent.trim()`, screenText(lang, "ユーザースラッグ", "User slug"))
		if tc.name == "signup-invalid" {
			checkScreenText(t, ctx, `document.querySelector('main [role=alert]')?.textContent.trim()`, screenText(lang,
				"ユーザースラッグには半角小文字、数字、単独のハイフンを使ってください。予約語は使えません。",
				"Use lowercase ASCII letters, digits, and single hyphens in the user slug. Reserved words are not allowed."))
		}
	case "connector-consent":
		checkScreenText(t, ctx, `document.querySelector('input[type=search]')?.getAttribute('aria-label')`, screenText(lang, "プロジェクトを検索", "Search projects"))
	}
}

func checkScreenUnknownLanguage(t *testing.T, ctx context.Context, selector string) {
	t.Helper()
	if !screenEval[bool](t, ctx, fmt.Sprintf(`document.querySelector(%q)?.getAttribute('lang') === ''`, selector)) {
		t.Fatalf("%s must exist and explicitly set lang to the empty string", selector)
	}
}

func inspectScreenProjectSettings(t *testing.T, ctx context.Context, tc webScreenCase, lang string) {
	t.Helper()
	got := screenEval[struct {
		WikiForm, WikiOpen, ViewForm, ViewOpen bool
		OpenFormInViewport                     bool
		Tag, WikiLabel, ViewLabel              string
		Options, Presets, Titles, Prompts      []string
	}](t, ctx, `(() => {
	  const q = s => document.querySelector(s);
	  const wiki = q('.wiki-language'), view = q('.views-sidebar .view-settings');
	  const openForm = q('details.wiki-language[open] form, .views-sidebar details[open] form');
	  const rect = openForm?.getBoundingClientRect();
	  const presets = Array.from(document.querySelectorAll('button[data-preset-title]'));
	  return {
	    WikiForm: !!q('form[data-wiki-language]'), WikiOpen: !!wiki?.open,
	    ViewForm: !!q('form[data-view-action=POST]'), ViewOpen: !!view?.open,
	    OpenFormInViewport: !!rect && rect.height > 0 && rect.top >= 0 && rect.bottom <= innerHeight,
	    Tag: q('input[name=wiki_language]')?.value,
	    WikiLabel: wiki?.querySelector('summary').textContent.trim(),
	    ViewLabel: view?.querySelector('summary').getAttribute('aria-label'),
	    Options: Array.from(q('input[name=wiki_language]')?.list?.options ?? [], option => option.value),
	    Presets: presets.map(button => button.textContent.trim()),
	    Titles: presets.map(button => button.dataset.presetTitle),
	    Prompts: presets.map(button => button.dataset.presetPrompt),
	  };
	})()`)
	owner := tc.role == "owner"
	if got.WikiForm != owner || got.ViewForm != owner || got.WikiOpen != (tc.name == "project-wiki-language") ||
		got.ViewOpen != (tc.name == "project-view-presets") || got.OpenFormInViewport != (got.WikiOpen || got.ViewOpen) {
		t.Fatalf("unexpected project settings visibility: %+v", got)
	}
	if !owner {
		return
	}
	checkScreenUnknownLanguage(t, ctx, "form[data-view-action=POST] textarea[name=prompt]")
	wantKanban := screenText(lang, "カンバン", "Kanban")
	if got.Tag != "fr-CA" || got.WikiLabel != screenText(lang, "Wiki の言語", "Wiki language") ||
		got.ViewLabel != screenText(lang, "View を追加", "Add View") || !slices.Equal(got.Options, []string{"en", "ja", "en-GB"}) ||
		!slices.Equal(got.Presets, []string{screenText(lang, "自由入力", "Custom"), screenText(lang, "プロジェクトのステータス", "Project status"), wantKanban}) ||
		!slices.Equal(got.Titles, []string{"", screenViewTitle, wantKanban}) ||
		!slices.Equal(got.Prompts, []string{"", prompts.ProjectMapRequest, prompts.KanbanRequest}) {
		t.Fatalf("unexpected project settings text or preset defaults: %+v", got)
	}
}

func platformFont(t *testing.T, ctx context.Context, selector string) []*css.PlatformFontUsage {
	t.Helper()
	fonts, err := chromedp.Run(ctx, func(ctx context.Context, target *chromedp.Target) ([]*css.PlatformFontUsage, error) {
		root, err := cdp.Call(ctx, target, dom.GetDocument, dom.GetDocumentParams{})
		if err != nil {
			return nil, err
		}
		node, err := cdp.Call(ctx, target, dom.QuerySelector, dom.QuerySelectorParams{NodeID: root.Root.NodeID, Selector: selector})
		if err != nil {
			return nil, err
		}
		result, err := cdp.Call(ctx, target, css.GetPlatformFontsForNode, css.GetPlatformFontsForNodeParams{NodeID: node.NodeID})
		return result.Fonts, err
	})
	fixtureCheck(t, err)
	if len(fonts) == 0 {
		t.Fatalf("no font observed for %s", selector)
	}
	return fonts
}

func checkActualFonts(t *testing.T, ctx context.Context) {
	t.Helper()
	fixtureCheck(t, chromedp.Do(ctx, screenCall(dom.Enable, dom.EnableParams{}), screenCall(css.Enable, cdp.Empty{})))
	runScreenJS(t, ctx, `(async () => {
	  const probe = document.createElement('div');
	  probe.id = 'screen-probes';
	  probe.innerHTML = '<span id="probe-sans">Kioku</span> <code id="probe-mono">git</code> <span id="probe-ja">日本語</span>';
	  document.body.append(probe);
	  await Promise.all([document.fonts.load('16px "Geist Sans"', 'Kioku'), document.fonts.load('16px "Geist Mono"', 'git')]);
	  await document.fonts.ready;
	  if (!document.fonts.check('16px "Geist Sans"', 'Kioku') || !document.fonts.check('16px "Geist Mono"', 'git')) throw Error('Geist was not loaded');
	})()`)
	for _, tc := range []struct {
		id, name string
		custom   bool
	}{
		{"#probe-sans", "Geist", true}, {"#probe-mono", "Geist Mono", true}, {"#probe-ja", "Noto Sans CJK JP", false},
	} {
		for _, font := range platformFont(t, ctx, tc.id) {
			if !strings.HasPrefix(font.FamilyName, tc.name) || font.IsCustomFont != tc.custom ||
				(tc.id == "#probe-sans" && strings.Contains(font.FamilyName, "Mono")) {
				t.Fatalf("%s rendered with %s (custom=%t), want %s (custom=%t)", tc.id, font.FamilyName, font.IsCustomFont, tc.name, tc.custom)
			}
		}
	}
	runScreenJS(t, ctx, `document.getElementById('screen-probes').remove()`)
}

func checkFocusRing(t *testing.T, ctx context.Context) {
	t.Helper()
	fixtureCheck(t, chromedp.Do(ctx, chromedp.KeyEvent(kb.Tab)))
	if !screenEval[bool](t, ctx, `document.activeElement.matches(':focus-visible') &&
	  getComputedStyle(document.activeElement).outlineStyle !== 'none' &&
	  parseFloat(getComputedStyle(document.activeElement).outlineWidth) >= 3`) {
		t.Fatal("Tab must show a visible keyboard focus ring")
	}
}

func TestWebScreenshots(t *testing.T) {
	browser := newScreenshotBrowser(t)
	start := time.Now()
	out := os.Getenv("KIOKU_SCREENSHOT_OUT")
	if out == "" {
		out = filepath.Join("..", "..", "bin", ".screenshots", "head")
	}
	fixtureCheck(t, os.MkdirAll(out, 0755))
	var captured atomic.Int32
	var cases sync.WaitGroup
	workers := make(chan struct{}, 4)
	run := func(tc webScreenCase) {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			written := 0
			defer func() {
				t.Logf("%d captured in %s", written, time.Since(start).Round(time.Millisecond))
			}()
			widths := []int{375, 760, 768, 1280}
			if tc.project {
				widths = []int{375, 760, 761, 768, 1280}
			}
			for _, width := range widths {
				for _, scheme := range []string{"light", "dark"} {
					for _, lang := range []string{"ja", "en"} {
						variant := fmt.Sprintf("%d-%s", width, scheme)
						// Keep Japanese filenames compatible with the baseline.
						if lang == "en" {
							variant += "-en"
						}
						t.Run(variant, func(t *testing.T) {
							ctx := screenContext(t, browser, width, scheme)
							prepareScreen(t, ctx, tc, lang)
							inspectScreen(t, ctx, tc, width, scheme, lang)
							if tc.name == "project-owner" && (width == 375 || width == 1280) {
								checkActualFonts(t, ctx)
							}
							data, err := chromedp.Run(ctx, chromedp.CaptureScreenshot())
							fixtureCheck(t, err)
							checkFocusRing(t, ctx)
							name := tc.name + "-" + variant + ".png"
							if config, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || config.Width != width || config.Height != 900 {
								t.Fatalf("unexpected screenshot dimensions: %+v (%v)", config, err)
							}
							fixtureCheck(t, os.WriteFile(filepath.Join(out, name), data, 0644))
							written++
							captured.Add(1)
						})
					}
				}
			}
		})
	}
	for _, tc := range webScreenCases {
		cases.Go(func() {
			workers <- struct{}{}
			defer func() { <-workers }()
			run(tc)
		})
	}
	cases.Wait()
	got := captured.Load()
	t.Logf("web screenshots: captured=%d planned=%d elapsed=%s", got, screenshotCount, time.Since(start).Round(time.Millisecond))
	if got != screenshotCount {
		t.Errorf("screenshot run must capture all %d planned images", screenshotCount)
	}
}

func TestWebFontFallback(t *testing.T) {
	browser := newScreenshotBrowser(t)
	ctx := screenContext(t, browser, 375, "light")
	e := newE2E(t)
	recordScreenshotResponse(t, ctx, 200, chromedp.Navigate(e.url))
	fixtureCheck(t, chromedp.Do(ctx, screenCall(network.Enable, network.EnableParams{}),
		screenCall(dom.Enable, dom.EnableParams{}), screenCall(css.Enable, cdp.Empty{})))
	legacy := e.url + "/assets/geist-sans-old.woff2"
	request := make(chan int64, 1)
	listener, cancel := context.WithCancel(ctx)
	defer cancel()
	events := chromedp.Events(listener, network.ResponseReceived)
	go func() {
		for event, err := range events {
			if err != nil {
				return
			}
			if event.Response.URL == legacy {
				request <- event.Response.Status
				return
			}
		}
	}()
	runScreenJS(t, ctx, `(async () => {
		const style = document.createElement('style');
		style.textContent = '@font-face {font-family:"Old Geist"; src:url("/assets/geist-sans-old.woff2");font-display:swap} #old-probe {font-family:"Old Geist",monospace}';
		document.head.append(style);
		const probe = document.createElement('span');
		probe.id = 'old-probe'; probe.textContent = 'Old font fallback'; document.body.append(probe);
		try { await document.fonts.load('16px "Old Geist"'); } catch (_) {}
		await document.fonts.ready;
	})()`)
	select {
	case status := <-request:
		if status != 404 {
			t.Fatalf("old font returned %d, want 404", status)
		}
	case <-ctx.Done():
		t.Fatal("no HTTP response for old font URL:", ctx.Err())
	}
	for _, font := range platformFont(t, ctx, "#old-probe") {
		if font.IsCustomFont || strings.Contains(font.FamilyName, "Geist") {
			t.Fatalf("old font did not fall back to a local typeface: %+v", font)
		}
	}
	t.Log("old font: HTTP 404 and local typeface verified")
}

func TestWebViewCreationBrowser(t *testing.T) {
	browser := newScreenshotBrowser(t)
	for _, lang := range []string{"ja", "en"} {
		t.Run(lang+"/view-creation", func(t *testing.T) {
			ctx, e := openScreenProject(t, browser, lang)
			fixtureCheck(t, chromedp.Do(ctx, chromedp.Click(chromedp.CSS(".views-sidebar .view-settings > summary"))))
			const viewForm = "form[data-view-action=POST]"
			for _, preset := range []struct {
				button        int
				title, prompt string
			}{
				{2, screenViewTitle, prompts.ProjectMapRequest},
				{3, screenText(lang, "カンバン", "Kanban"), prompts.KanbanRequest},
				{1, "", ""},
			} {
				selector := fmt.Sprintf("%s button[data-preset-title]:nth-of-type(%d)", viewForm, preset.button)
				fixtureCheck(t, chromedp.Do(ctx, chromedp.Click(chromedp.CSS(selector))))
				checkScreenText(t, ctx, `document.querySelector('form[data-view-action=POST] input[name=title]').value`, preset.title)
				checkScreenText(t, ctx, `document.querySelector('form[data-view-action=POST] textarea').value`, preset.prompt)
			}
			recordScreenshotResponse(t, ctx, 200,
				chromedp.SetValue(chromedp.CSS(viewForm+" input"), "Browser View"),
				chromedp.SetValue(chromedp.CSS(viewForm+" textarea"), "A real browser form"),
				chromedp.Click(chromedp.CSS(viewForm+" button:not([type=button])")),
			)
			fixtureCheck(t, e.db.Read(t.Context(), func(q *store.Queries) error {
				rows, err := q.ProjectViews(screenProject)
				if err != nil {
					return err
				}
				if !slices.ContainsFunc(rows, func(row store.ViewRow) bool {
					return store.ValueString(row.Data.Title) == "Browser View" && store.ValueString(row.Data.Prompt) == "A real browser form"
				}) {
					return fmt.Errorf("browser form did not save the View")
				}
				return nil
			}))
		})
		t.Run(lang+"/wiki-language", func(t *testing.T) {
			ctx, e := openScreenProject(t, browser, lang)
			checkWikiLanguageBrowser(t, ctx, e, lang)
			checkRawWikiBrowser(t, ctx, e, lang)
		})
	}
}

func openScreenProject(t *testing.T, browser context.Context, lang string) (context.Context, *e2e) {
	t.Helper()
	ctx := screenContext(t, browser, 375, "light")
	var s *Server
	e := newConfiguredE2E(t, func(server *Server) { s = server })
	seedScreenProject(t, e, s, webScreenCase{name: "view-owner", path: screenNamespace + "/views/project-map", role: "owner"})
	screenAcceptLanguage(t, ctx, lang)
	screenSetCookie(t, ctx, e.url, "kioku_session", screenSession)
	recordScreenshotResponse(t, ctx, 200, chromedp.Navigate(e.url+screenNamespace))
	checkScreenText(t, ctx, "document.documentElement.lang", lang)
	return ctx, e
}

func checkWikiLanguageBrowser(t *testing.T, ctx context.Context, e *e2e, lang string) {
	t.Helper()
	state := func(tag string) (string, int64, string) {
		var revision, bundle string
		var updated int64
		fixtureCheck(t, e.db.Read(t.Context(), func(q *store.Queries) error {
			p, err := q.Project(screenProject)
			if err != nil {
				return err
			}
			v, err := q.View(screenProject, "fixture-map")
			if err != nil {
				return err
			}
			jobs, err := q.ProjectJobs(screenProject)
			if err != nil {
				return err
			}
			if p.Data.WikiLanguage != tag || p.WikiRevision == nil || p.Data.WikiUpdatedAt == nil || v.BundleHash == nil || len(jobs) != 0 {
				return fmt.Errorf("Wiki settings or publication state changed unexpectedly: tag=%q, Wiki=%v, View=%v, jobs=%d",
					p.Data.WikiLanguage, p.WikiRevision, v.BundleHash, len(jobs))
			}
			revision, updated, bundle = *p.WikiRevision, *p.Data.WikiUpdatedAt, *v.BundleHash
			return nil
		}))
		return revision, updated, bundle
	}
	beforeWiki, beforeTime, beforeView := state("fr-CA")
	fixtureCheck(t, chromedp.Do(ctx, chromedp.Click(chromedp.CSS(".wiki-language > summary"))))
	const form = "form[data-wiki-language]"
	submit := func(value, role, want string) {
		t.Helper()
		button := chromedp.CSS(form + " button")
		text := fmt.Sprintf("document.querySelector(%q)?.textContent.trim()", form+" [role="+role+"]")
		fixtureCheck(t, chromedp.Do(ctx,
			chromedp.SetValue(chromedp.CSS(form+" input"), value),
			chromedp.Click(button),
			chromedp.Poll[chromedp.Void](fmt.Sprintf("%s === %q", text, want), chromedp.WithPollingTimeout(3*time.Second)),
		))
	}
	submit("ja_JP", "alert", screenText(lang,
		"wiki_language が不正です。BCP 47 言語タグを指定してください",
		"invalid wiki_language: expected a BCP 47 language tag"))
	const input = `document.querySelector('input[name=wiki_language]').value`
	checkScreenText(t, ctx, input, "ja_JP")
	checkScreenText(t, ctx, `document.querySelector('form[data-view-action=POST] [role=alert]').textContent.trim()`, "")
	state("fr-CA")
	submit("EN-gb", "status", screenText(lang,
		"Wiki の言語を保存しました: en-GB\n原資料以外の全ページを書き直すには kioku generate --rewrite を実行してください。それまでは、生成で追加・更新するページだけが新しい言語になります。",
		"Wiki language saved: en-GB\nRun kioku generate --rewrite to rewrite all non-source pages. Until then, only new and updated pages use the new language."))
	checkScreenText(t, ctx, input, "en-GB")
	submit("en-GB", "status", screenText(lang, "変更はありません", "No changes"))
	if wiki, updated, view := state("en-GB"); wiki != beforeWiki || updated != beforeTime || view != beforeView {
		t.Fatal("saving the language changed published Wiki or View content")
	}
}

func checkRawWikiBrowser(t *testing.T, ctx context.Context, e *e2e, lang string) {
	t.Helper()
	for _, source := range []struct{ file, heading string }{
		{"wiki/source-screen.md", "入力資料"},
		{"wiki/log.md", "Publication log"},
	} {
		path := screenNamespace + "?file=" + source.file
		recordScreenshotResponse(t, ctx, 200, chromedp.Navigate(e.url+path))
		checkScreenText(t, ctx, "document.documentElement.lang", lang)
		checkScreenText(t, ctx, `document.querySelector('.wiki-body h1').textContent.trim()`, source.heading)
		checkScreenUnknownLanguage(t, ctx, ".wiki-body")
		fixtureCheck(t, chromedp.Do(ctx, chromedp.Click(chromedp.CSS("details:has(.wiki-source) > summary"))))
		checkScreenUnknownLanguage(t, ctx, ".wiki-source")
	}
	const link = "a[href^='/settings/language']"
	target := screenEval[string](t, ctx, "location.pathname + location.search")
	recordScreenshotResponse(t, ctx, 200, chromedp.Click(chromedp.CSS(link+"[hreflang]")))
	checkScreenText(t, ctx, "document.documentElement.lang", screenText(lang, "en", "ja"))
	checkScreenText(t, ctx, "location.pathname + location.search", target)
	recordScreenshotResponse(t, ctx, 200, chromedp.Click(chromedp.CSS(link+":not([hreflang])")))
	checkScreenText(t, ctx, "document.documentElement.lang", lang)
	checkScreenText(t, ctx, "location.pathname + location.search", target)
}
