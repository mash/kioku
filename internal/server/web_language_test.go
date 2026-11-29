package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/l10n"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
	"golang.org/x/net/html"
)

func localizedRequest(f *fixture, method, path, session, cookie, body string, ranges ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, f.url+path, strings.NewReader(body))
	for _, value := range ranges {
		r.Header.Add("Accept-Language", value)
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: "kioku_lang", Value: cookie})
	}
	if session != "" {
		r.AddCookie(&http.Cookie{Name: "kioku_session", Value: session})
		r.Header.Set("Origin", f.url)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	return w
}

func assertLocalizedHTML(t *testing.T, w *httptest.ResponseRecorder, status int, lang string) {
	t.Helper()
	if w.Code != status || !strings.Contains(w.Body.String(), `<html lang="`+lang+`">`) ||
		w.Result().Header.Get("Vary") != "Accept-Language, Cookie" || w.Result().Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("wanted localized HTML (%d, %s), got %d %v", status, lang, w.Code, w.Result().Header)
	}
}

func TestWebLanguageUsesCookieThenWeightedSupportedRanges(t *testing.T) {
	f := setupWithWorker(t, false)
	for _, tc := range []struct {
		cookie, want string
		ranges       []string
	}{
		{"en", "en", []string{"ja-JP,en;q=1"}},
		{"", "ja", []string{"ja-JP,en;q=1"}},
		{"xx", "ja", []string{"ja-JP", "en"}},
		{"", "en", []string{"en", "ja-JP"}},
		{"", "ja", []string{"fr-CA, en;q=0.1", "ja;q=0.8"}},
		{"", "en", []string{"ja;q=0,*;q=1,ja;q=1.01,fr"}},
		{"", "en", nil},
	} {
		w := localizedRequest(f, "GET", "/", "", tc.cookie, "", tc.ranges...)
		assertLocalizedHTML(t, w, 200, tc.want)
	}
}

func TestReturnPathChecksLocalPathAndClassifiesDecodedPath(t *testing.T) {
	for _, tc := range []struct{ input, want, classified string }{
		{"/", "/", "/"}, {"/acme/docs", "/acme/docs", "/acme/docs"},
		{"/acme/docs/jobs?cursor=A%2Bb&x=%25&&x=2", "/acme/docs/jobs?cursor=A%2Bb&x=%25&&x=2", "/acme/docs/jobs"},
		{"/acme/docs/views/map?", "/acme/docs/views/map?", "/acme/docs/views/map"},
		{"/unknown/%E6%97%A5", "/unknown/%E6%97%A5", "/unknown/日"},
		{"/%61pi/unknown", "/", "/api/unknown"}, {"/auth/signup", "/", "/auth/signup"},
		{"/settings/language", "/", "/settings/language"},
		{"", "/", ""}, {"https://example.com/", "/", ""}, {"//example.com", "/", ""},
		{"/%2fexample.com", "/", ""}, {"/%5cother.example", "/", ""}, {"/\\other.example", "/", ""},
		{"/acme//docs", "/", ""}, {"/acme%2fdocs", "/", ""},
		{"/foo/../auth/signup", "/", ""}, {"/foo/%2e%2e/auth/signup", "/", ""},
		{"/here#anchor", "/", ""}, {"/here#", "/", ""},
		{"/here?q=%0a", "/", ""}, {"/here?q=%5Cother", "/", ""},
		{"/here?q=%", "/", ""}, {"/here?value=\x7f", "/", ""},
		{"/here?q=two words", "/", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var classified string
			got := returnPath(tc.input, func(path string) bool {
				classified = path
				switch path {
				case "/", "/acme/docs", "/acme/docs/jobs", "/acme/docs/views/map", "/unknown/日":
					return true
				default:
					return false
				}
			})
			if got != tc.want || classified != tc.classified {
				t.Fatalf("returnPath = %q, classified %q; want %q, %q", got, classified, tc.want, tc.classified)
			}
		})
	}
}

func TestLanguageSwitchKeepsOnlyAllowedLocalReturnAndCookieEffects(t *testing.T) {
	f := setupWithWorker(t, false)
	const prefix = "/settings/language?"
	switchTo := func(method, lang, target string) *httptest.ResponseRecorder {
		return localizedRequest(f, method, prefix+url.Values{"lang": {lang}, "return": {target}}.Encode(), "", "ja", "", "ja")
	}
	for _, path := range []string{"/", "/acme/platform?x=a%2Bb", "/acme/docs/views/a?x=2&y=3", "/acme/docs/jobs", "/unknown/web/path?other=%E6%97%A5"} {
		w := switchTo("GET", "en", path)
		if w.Code != 303 || w.Header().Get("Location") != path {
			t.Errorf("%s: %d %v", path, w.Code, w.Header())
		}
	}
	for _, path := range []string{"", "https://other.example/", "//other.example/", "/\\other", "/%2fother", "/%0a", "/%5c", "/%2e%2e/a", "/a?q=%0a", "/asset%73/a",
		"/invite/x", "/auth/x", "/oauth/x", "/settings/language", "/api/x", "/mcp/x", "/.well-known/x", "/webhooks/x", "/assets/x", "/metrics/x", "/healthz/x"} {
		w := switchTo("GET", "en", path)
		if w.Code != 303 || w.Header().Get("Location") != "/" {
			t.Errorf("%q: %d %v", path, w.Code, w.Header())
		}
	}
	for _, base := range []string{"http://example.test", "https://example.test"} {
		f.s.Config.BaseURL = base
		r := switchTo("GET", "en", "/")
		cookies := r.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != "kioku_lang" || cookies[0].Value != "en" || cookies[0].Path != "/" || !cookies[0].HttpOnly ||
			cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].MaxAge != 31536000 || cookies[0].Secure != strings.HasPrefix(base, "https:") {
			t.Fatalf("%s: unexpected cookies %v", base, cookies)
		}
		w := switchTo("GET", "auto", "/")
		deleted := w.Result().Cookies()
		if w.Code != 303 || len(deleted) != 1 || deleted[0].Value != "" || deleted[0].MaxAge >= 0 ||
			!strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") || deleted[0].Path != cookies[0].Path ||
			deleted[0].Secure != cookies[0].Secure || deleted[0].HttpOnly != cookies[0].HttpOnly || deleted[0].SameSite != cookies[0].SameSite {
			t.Fatal(w.Code, w.Header())
		}
		assertLocalizedHTML(t, localizedRequest(f, "GET", "/", "", deleted[0].Value, "", "en"), 200, "en")
	}
	for _, lang := range []string{"", "JA", "fr"} {
		w := switchTo("GET", lang, "/")
		assertLocalizedHTML(t, w, 400, "ja")
		if w.Header().Get("Set-Cookie") != "" {
			t.Fatal(w.Header())
		}
	}
	for lang, status := range map[string]int{"auto": 303, "en": 303, "bad": 400} {
		w := switchTo("HEAD", lang, "/")
		if w.Code != status || w.Body.Len() != 0 || w.Header().Get("Set-Cookie") != "" {
			t.Fatal(lang, w.Code, w.Header())
		}
	}
}

func TestLanguageLinksAppearOnlyOnApprovedGetScreens(t *testing.T) {
	f, owner, _, p := webProjectFixture(t)
	base := "/" + p.Namespace
	for _, tc := range []struct {
		path   string
		status int
	}{
		{"/?q=one&x=a%2Bb", 200}, {base, 200}, {base + "/jobs", 200}, {base + "/views/wiki", 200},
		{base + "/views/missing", 404}, {base + "?file=wiki/absent.md", 404}, {"/unknown/a/b", 404},
		{"/invite/fixture", 200}, {"/assets/missing.css", 404}, {"/auth/unknown/deep", 404},
	} {
		enabled := !strings.HasPrefix(tc.path, "/invite/") && !strings.HasPrefix(tc.path, "/assets/") && !strings.HasPrefix(tc.path, "/auth/")
		for _, lang := range []string{"ja", "en"} {
			w := localizedRequest(f, "GET", tc.path, owner, "", "", lang)
			assertLocalizedHTML(t, w, tc.status, lang)
			link, auto, other := "English", "自動", "en"
			if lang == "en" {
				link, auto, other = "日本語", "Auto", "ja"
			}
			doc, err := html.Parse(strings.NewReader(w.Body.String()))
			fixtureCheck(t, err)
			found := map[string]string{}
			for n := range doc.Descendants() {
				if n.Data == "a" && n.FirstChild != nil {
					for _, a := range n.Attr {
						if a.Key == "href" && strings.HasPrefix(a.Val, "/settings/language?") {
							target, err := url.Parse(a.Val)
							fixtureCheck(t, err)
							if target.Query().Get("return") != tc.path {
								t.Errorf("%s: %s", tc.path, a.Val)
							}
							found[target.Query().Get("lang")] = n.FirstChild.Data
						}
					}
				}
			}
			if enabled && (len(found) != 2 || found[other] != link || found["auto"] != auto) || !enabled && len(found) != 0 {
				t.Errorf("%s %s: unexpected language links %v", tc.path, lang, found)
			}
			head := localizedRequest(f, "HEAD", tc.path, owner, "", "", lang)
			if head.Code != tc.status || head.Body.Len() != 0 {
				t.Errorf("HEAD %s: %d, %d bytes", tc.path, head.Code, head.Body.Len())
			}
		}
	}
}

func TestWikiLanguageFormKeepsOwnerInputAndSeparateViewSettings(t *testing.T) {
	f, owner, member, p := webProjectFixture(t)
	path := "/" + p.Namespace
	messagesJA := map[string]string{
		"owner permission required":                             "オーナー権限が必要です",
		"title and prompt must contain text":                    "タイトルとプロンプトを入力してください",
		"invalid view slug":                                     "View のスラッグが無効です",
		"view slug is already in use":                           "その View のスラッグはすでに使用されています",
		"provide title or prompt with text":                     "タイトルかプロンプトを入力してください",
		"view settings must contain text":                       "View の設定には空欄でないテキストが必要です",
		"the wiki view cannot be deleted":                       "Wiki View は削除できません",
		"view not found":                                        "View が見つかりません",
		"project deletion is in progress":                       "プロジェクトは削除処理中です",
		"login required":                                        "ログインしてください",
		"invalid JSON or request exceeds 16 MiB":                "JSON が不正か、リクエストが 16 MiB を超えています",
		"unexpected trailing JSON":                              "JSON の末尾に余分なデータがあります",
		"internal server error":                                 "サーバー内部エラー",
		"View settings changed while you were editing":          "編集中に View の設定が更新されました",
		"invalid wiki_language: expected a BCP 47 language tag": "wiki_language が不正です。BCP 47 言語タグを指定してください",
		"project owner permission required":                     "プロジェクトのオーナー権限が必要です",
		"project not found":                                     "プロジェクトが見つかりません",
	}
	messagesEN := make(map[string]string, len(messagesJA))
	for reason := range messagesJA {
		messagesEN[reason] = reason
	}
	messagesEN["project deletion is in progress"] = "project is being deleted"
	for _, lang := range []string{"en", "ja"} {
		w := localizedRequest(f, "GET", path, owner, "", "", lang)
		assertLocalizedHTML(t, w, 200, lang)
		body := w.Body.String()
		formErrors := regexp.MustCompile(`data-errors="([^"]+)"`).FindAllStringSubmatch(body, -1)
		if len(formErrors) != 2 {
			t.Fatalf("%s: expected both Wiki and View form error dictionaries, got %d", lang, len(formErrors))
		}
		want := messagesEN
		if lang == "ja" {
			want = messagesJA
		}
		for i, match := range formErrors {
			var messages map[string]string
			fixtureCheck(t, json.Unmarshal([]byte(html.UnescapeString(match[1])), &messages))
			if !reflect.DeepEqual(messages, want) {
				t.Errorf("%s form %d error dictionary = %v, want %v", lang, i+1, messages, want)
			}
		}
		for _, name := range []string{"view-settings.js", "wiki-language.js"} {
			script, err := webFiles.ReadFile("scripts/" + name)
			fixtureCheck(t, err)
			if !strings.Contains(body, "<script>"+string(script)+"</script>") ||
				!strings.Contains(w.Header().Get("Content-Security-Policy"), scriptHash(name)) {
				t.Errorf("rendered script and CSP disagree for %s", name)
			}
		}
		for _, want := range []string{`data-wiki-language`, `name="wiki_language"`, `value="en"`, `value="ja"`, `value="en-GB"`, `data-view-action="POST"`, "kioku generate --rewrite"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s owner page missing %s", lang, want)
			}
		}
		if got := localizedRequest(f, "GET", path, member, "", "", lang).Body.String(); strings.Contains(got, "data-wiki-language") {
			t.Error("Wiki language editable by a member")
		}
	}
	api := "/api/projects" + path
	languageRequest(f, "PATCH", api, "", owner, f.url, `{"wiki_language":"ja_JP"}`, 400, "invalid wiki_language: expected a BCP 47 language tag")
	w := languageRequest(f, "PATCH", api, "", owner, f.url, `{"wiki_language":"EN-gb"}`, 200, "")
	if !strings.Contains(w.Body.String(), `"wiki_language":"en-GB"`) {
		t.Fatal(w.Body)
	}
	languageRequest(f, "PATCH", api, "", owner, f.url, `{"wiki_language":"en-GB"}`, 204, "")
	if got := localizedRequest(f, "GET", path, owner, "", "", "en").Body.String(); !strings.Contains(got, `value="en-GB"`) {
		t.Error("normalized tag is not reflected in the form")
	}
}

func TestLocalizedViewPresetsUseEnglishRequestsWithoutChangingExistingViews(t *testing.T) {
	f, owner, _, p := webProjectFixture(t)
	path := "/" + p.Namespace
	const preset = "Using the Wiki, show project status, schedule, next milestone, recent decisions and evidence."
	for _, lang := range []string{"ja", "en"} {
		body := localizedRequest(f, "GET", path, owner, "", "", lang).Body.String()
		for _, phrase := range []string{preset, `data-preset-title="" data-preset-prompt=""`, "List the Wiki’s work items by status, with owners and evidence."} {
			if !strings.Contains(body, phrase) {
				t.Errorf("%s: missing %s", lang, phrase)
			}
		}
		for _, term := range map[string][]string{"en": {"Custom", "Project status", "Kanban"}, "ja": {"自由入力", "プロジェクトのステータス", "カンバン"}}[lang] {
			if !strings.Contains(body, ">"+term+"</button>") {
				t.Errorf("%s: missing preset label %s", lang, term)
			}
		}
	}
	var general struct{ Views []viewListItem }
	if status := f.request("GET", "/api/projects/owner/general/views", owner, nil, &general); status != 200 ||
		len(general.Views) != 1 || general.Views[0].Slug != "wiki" {
		t.Fatal("General must have only its Wiki View", status, general)
	}
	const old = "既存の依頼. Keep as written."
	api := "/api/projects" + path + "/views/project-map"
	var v viewDetail
	if status := f.request("GET", api, owner, nil, &v); status != 200 || v.Title != "Project map" || v.Prompt != preset {
		t.Fatal(status, v)
	}
	if status := f.request("PATCH", api, owner, map[string]string{"title": "Existing title", "prompt": old}, nil); status != 200 {
		t.Fatal(status)
	}
	for _, lang := range []string{"ja", "en"} {
		w := localizedRequest(f, "GET", path+"/views/project-map", owner, "", "", lang)
		assertLocalizedHTML(t, w, 200, lang)
		if !strings.Contains(w.Body.String(), "<h1>Existing title</h1>") || !strings.Contains(w.Body.String(), old) {
			t.Fatal("existing View changed")
		}
	}
}

func TestWebLabelsOnlyValidViewLangAndIsolatesRawContent(t *testing.T) {
	f, owner, _, p := webProjectFixture(t)
	base := "/" + p.Namespace
	for _, raw := range []string{"wiki/log.md", "wiki/source-a.md"} {
		publishWebWiki(t, f.stateStore, f.s.Blobs, p.ID, map[string]string{raw: "# Original\n\nSource text"})
		got := localizedRequest(f, "GET", base+"?file="+raw, owner, "", "", "ja").Body.String()
		if !strings.Contains(got, `class="wiki-body" lang=""`) || !strings.Contains(got, `class="wiki-source" lang=""`) {
			t.Errorf("%s: expected noninheriting language for original content", raw)
		}
	}
	v, err := f.s.viewBySlugLocked(t.Context(), p.ID, "project-map")
	fixtureCheck(t, err)
	for i, attr := range []string{`lang="ja"`, `lang="FR-ca"`, `lang="invalid_tag"`, ""} {
		data := outputArchive(t, map[string]string{"index.html": "<html " + attr + "><body><h1>Output</h1></body></html>"})
		bundle, err := readViewRunnerOutput(data)
		fixtureCheck(t, err)
		data, err = bundle.Archive()
		fixtureCheck(t, err)
		fixtureViewBundle(t, f, p.ID, v.ID, fmt.Sprintf("language-%d", i), "web-"+p.ID, data)
		w := localizedRequest(f, "GET", base+"/views/project-map", owner, "", "", "en")
		assertLocalizedHTML(t, w, 200, "en")
		got := w.Body.String()
		if (i < 2) != strings.Contains(got, "Output language") || !strings.Contains(got, `<iframe class="view-content" title="Project map" sandbox srcdoc=`) ||
			!regexp.MustCompile(`<textarea[^>]+lang=""`).MatchString(got) {
			t.Errorf("unexpected View markup for %q", attr)
		}
		if i == 1 && !strings.Contains(got, "Output language: fr-CA") {
			t.Error("valid BCP 47 tag was not normalized")
		}
	}
	w := localizedRequest(f, "GET", base+"/views/wiki", owner, "", "", "en")
	if got := w.Body.String(); strings.Contains(got, "Output language") || !regexp.MustCompile(`<textarea[^>]+lang=""`).MatchString(got) {
		t.Error("Wiki language must not be presented as an output language")
	}
}

func TestMachineErrorsStayEnglishAndHumanSurfacesPreserveRawDetails(t *testing.T) {
	f, owner, _, p := webProjectFixture(t)
	api := "/api/projects/" + p.Namespace
	languageRequest(f, "PATCH", api+"/views/wiki", owner, "", "", `{`, 400, "invalid JSON or request exceeds 16 MiB")
	languageRequest(f, "PATCH", api+"/views/wiki", owner, "", "", `{"title":"new"} {}`, 400, "unexpected trailing JSON")
	r := httptest.NewRequest("PATCH", f.url+api+"/views/wiki", strings.NewReader(`{"title":"new"}`))
	r.Header.Set("Authorization", "Bearer "+owner)
	r.Header.Set("Kioku-Client-Version", "dev")
	r.Header.Set("Kioku-View-Settings-Version", "stale")
	r.Header.Set("Accept-Language", "ja")
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	if w.Code != 409 || strings.TrimSpace(w.Body.String()) != `{"error":"View settings changed while you were editing"}` {
		t.Error(w.Code, w.Body.String())
	}
	restore := fixtureSQLFault(t, f, "views", "INSERT", "1=1")
	languageRequest(f, "POST", api+"/views", owner, "", "", `{"title":"New view","prompt":"Original request"}`, 500, "internal server error")
	restore()
	publishWebWiki(t, f.stateStore, f.s.Blobs, p.ID, map[string]string{"wiki/index.md": "# Original 資料"})
	v, err := f.s.viewBySlugLocked(t.Context(), p.ID, "project-map")
	fixtureCheck(t, err)
	child := fixtureViewJob(t, f, p.ID, v.ID, "l10n-parent", "web-"+p.ID)
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		row, err := q.Job(child)
		if err != nil {
			return err
		}
		row.Phase = store.NullableString(string(model.PhaseAgentRunning))
		return q.PutJob(row)
	}))
	jobBearer, err := f.s.Cipher.SealJobCredential(auth.JobCredential{JobID: child, Expires: time.Now().Add(time.Minute).UnixMilli()})
	fixtureCheck(t, err)
	for _, tc := range []struct {
		body    []byte
		problem string
	}{
		{outputArchive(t, map[string]string{"index.html": ""}), "index.html: required file is empty or missing"},
		{[]byte("not an archive"), "invalid View archive"},
		{outputArchive(t, map[string]string{"index.html": "<form>Output</form>"}), `index.html: disallowed HTML element or attribute (element "form")`},
		{outputArchive(t, map[string]string{"index.html": "<style>@import 'outside.css';</style>"}), `index.html: style element: disallowed CSS (rule "@import")`},
	} {
		out := languageRequest(f, "PUT", api+"/jobs/"+child+"/agent/output", jobBearer, "", "", string(tc.body), 400, "")
		var got map[string]any
		fixtureCheck(t, json.Unmarshal(out.Body.Bytes(), &got))
		if !reflect.DeepEqual(got, map[string]any{"error": "invalid output", "problems": []any{tc.problem}}) {
			t.Errorf("runner body = %s, want problem %q", out.Body, tc.problem)
		}
	}

	const original = "invalid output: provider error 7 (/raw/資料.md)"
	const required = "invalid output: index.html: required file is empty or missing"
	const unknown = "保存済みの詳細 /original/名前.md"
	const knownView = "known-diagnostic"
	if status := f.request("POST", api+"/views", owner, map[string]string{"slug": knownView, "title": "Known diagnostic", "prompt": "Show work"}, nil); status != 201 {
		t.Fatal(status)
	}
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		if err := q.PutJob(store.JobRow{ID: "l10n-test", ProjectID: p.ID, Kind: "generate", Status: "failed", Created: webFixtureTime.UnixMilli(), Data: store.JobData{
			Error: store.NullableString(original), WikiStatus: store.NullableString("failed"), Views: []store.ViewResultData{{ViewID: v.ID, Slug: v.Slug, Status: "skipped", Error: store.NullableString(l10n.ViewPreviousFailed)}},
		}}); err != nil {
			return err
		}
		if err := q.PutJob(store.JobRow{ID: "l10n-raw", ProjectID: p.ID, Kind: "generate", Status: "failed", Created: webFixtureTime.UnixMilli(), Data: store.JobData{
			Error: store.NullableString(unknown), WikiStatus: store.NullableString("failed"),
		}}); err != nil {
			return err
		}
		for slug, reason := range map[string]string{v.Slug: unknown, knownView: required} {
			row, err := q.ViewBySlug(p.ID, slug)
			if err != nil {
				return err
			}
			row.Data.Error = store.NullableString(reason)
			if err := q.PutView(row); err != nil {
				return err
			}
		}
		return nil
	}))
	var job model.Job
	if status := f.request("GET", api+"/jobs/l10n-test", owner, nil, &job); status != 200 || job.Error != original ||
		len(job.Views) != 1 || job.Views[0].Error != "a previous View failed" {
		t.Fatal(status, job)
	}
	for lang, reason := range map[string]string{"en": original, "ja": "無効な出力: provider error 7 (/raw/資料.md)"} {
		viewReason := required
		if lang == "ja" {
			viewReason = "無効な出力: index.html: 必須ファイルが空か、存在しません"
		}
		for path, want := range map[string][]string{
			"":                    {"<span>" + viewReason + "</span>", `<span lang="">` + unknown + "</span>"},
			"/jobs":               {"<td>" + reason + "</td>", `<td lang="">` + unknown + "</td>"},
			"/views/" + knownView: {"<span>" + viewReason + "</span>"},
			"/views/" + v.Slug:    {`<span lang="">` + unknown + "</span>"},
		} {
			w := localizedRequest(f, "GET", "/"+p.Namespace+path, owner, "", "", lang)
			assertLocalizedHTML(t, w, 200, lang)
			for _, fragment := range want {
				if !strings.Contains(w.Body.String(), fragment) {
					t.Errorf("%s %s error missing %q", lang, path, fragment)
				}
			}
		}
	}

	access := connectorAccessToken(t, f, owner, p.ID)
	mcp := func(token, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", f.url+"/mcp", strings.NewReader(body))
		r.Header.Set("Accept-Language", "ja")
		r.AddCookie(&http.Cookie{Name: "kioku_lang", Value: "ja"})
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.s.Handler().ServeHTTP(w, r)
		return w
	}
	denied := mcp("invalid", "{}")
	if denied.Code != 401 || strings.TrimSpace(denied.Body.String()) != `{"error":"connector login required"}` ||
		denied.Header().Get("WWW-Authenticate") != `Bearer resource_metadata="`+f.url+`/.well-known/oauth-protected-resource"` {
		t.Fatal(denied.Code, denied.Header(), denied.Body)
	}
	rpc := mcp(access, `{"jsonrpc":"2.0","id":1,"method":"unknown"}`)
	if rpc.Code != 200 || strings.TrimSpace(rpc.Body.String()) != `{"error":{"code":-32601,"message":"Method not found"},"id":1,"jsonrpc":"2.0"}` {
		t.Fatal(rpc.Code, rpc.Body)
	}
	list := mcp(access, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if list.Code != 200 || !strings.Contains(list.Body.String(), `"name":"wiki_read"`) ||
		!strings.Contains(list.Body.String(), `"description":"`) || strings.Contains(list.Body.String(), "原資料") {
		t.Fatal(list.Code, list.Body)
	}
	call := mcp(access, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"missing"}}`)
	if call.Code != 200 || !strings.Contains(call.Body.String(), `"text":"unknown tool or invalid arguments"`) ||
		!strings.Contains(call.Body.String(), `"isError":true`) {
		t.Fatal(call.Code, call.Body)
	}
	originalCall := mcp(access, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wiki_read","arguments":{"project":"`+p.Namespace+`"}}}`)
	if originalCall.Code != 200 || !strings.Contains(originalCall.Body.String(), "# Original 資料") {
		t.Fatal(originalCall.Code, originalCall.Body)
	}
}

func TestOAuthAndCLILoopbackPagesUseTheirOwnLanguageInputs(t *testing.T) {
	f, owner, _, _ := webProjectFixture(t)
	authorize := connectorAuthorizeParams(f, connectorClient(t, f), auth.Token())
	action := "/oauth/authorize?" + authorize.Encode()
	for _, lang := range []string{"ja", "en"} {
		page := localizedRequest(f, "GET", action, owner, "", "", lang)
		assertLocalizedHTML(t, page, 200, lang)
		checkPageText(t, page.Body.String(), []string{map[string]string{"en": "Authorize Kioku connector", "ja": "Kioku コネクターを許可"}[lang]}, []string{"/settings/language?"})
		formAction, values, projects := consentControls(t, page)
		if len(projects) == 0 {
			t.Fatal("consent fixture has no projects")
		}
		post := localizedRequest(f, "POST", formAction, owner, "", values.Encode(), lang)
		assertLocalizedHTML(t, post, 400, lang)
		values.Set("consent_user", "different-account")
		values.Set("namespace", projects[0])
		conflict := localizedRequest(f, "POST", formAction, owner, "", values.Encode(), lang)
		assertLocalizedHTML(t, conflict, 409, lang)
		checkPageText(t, post.Body.String(), []string{map[string]string{"en": "No project was selected.", "ja": "プロジェクトが選択されていません。"}[lang]}, []string{"/settings/language?"})
		checkPageText(t, conflict.Body.String(), []string{map[string]string{"en": "The signed-in account changed.", "ja": "ログイン中のアカウントが変わりました。"}[lang]}, []string{"/settings/language?"})

		e := newSignupE2E(t, "allowed.example", map[string]oauthTestLogin{
			"allowed": {subject: "allowed", hd: "allowed.example"},
			"denied":  {subject: "denied"},
		}, false)
		callback := func(code string) *httptest.ResponseRecorder {
			r := e.oauthCallbackRequest("/auth/google/start", code, "")
			r.Header.Set("Accept-Language", lang)
			return e.do(r)
		}
		signup := callback("allowed")
		assertLocalizedHTML(t, signup, 200, lang)
		checkPageText(t, signup.Body.String(), []string{map[string]string{"en": "Create an account", "ja": "アカウントを作成"}[lang]}, []string{"/settings/language?"})
		submit := signupFormRequest(t, e.url, signup.Result().Cookies(), signup.Body.String(), "Invalid")
		submit.Header.Set("Accept-Language", lang)
		badSignup := e.do(submit)
		assertLocalizedHTML(t, badSignup, 400, lang)
		checkPageText(t, badSignup.Body.String(), []string{map[string]string{"en": "Reserved words are not allowed.", "ja": "予約語は使えません。"}[lang]}, []string{"/settings/language?"})
		denied := callback("denied")
		assertLocalizedHTML(t, denied, 403, lang)
		checkPageText(t, denied.Body.String(), []string{map[string]string{"en": "Contact your administrator.", "ja": "管理者に問い合わせてください。"}[lang]}, []string{"/settings/language?"})

		req, err := http.NewRequestWithContext(t.Context(), "GET", e.url+"/auth/google/start?device=missing", nil)
		fixtureCheck(t, err)
		req.Header.Set("Accept-Language", lang)
		start := e.do(req)
		if start.Code != 410 || start.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
			strings.TrimSpace(start.Body.String()) != `{"error":"login request expired"}` {
			t.Errorf("%s: expired OAuth start = %d %s", lang, start.Code, start.Header().Get("Content-Type"))
		}

		device := e.startLoopback()
		req = e.oauthCallbackRequest(device.startURL, "allowed", "")
		_, err = e.signupSQL().ExecContext(t.Context(), "UPDATE sessions SET expires=0 WHERE id=?", auth.Hash(device.device))
		fixtureCheck(t, err)
		req.Header.Set("Accept-Language", lang)
		expired := e.do(req)
		assertLocalizedHTML(t, expired, 410, lang)
		checkPageText(t, expired.Body.String(), []string{map[string]string{"en": "CLI login expired", "ja": "CLI ログインの期限が切れました"}[lang]}, []string{"/settings/language?"})
	}
}
