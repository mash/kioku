package server

import (
	"context"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

func checkPageText(t *testing.T, body string, required, forbidden []string) {
	t.Helper()
	last := 0
	for _, text := range required {
		if pos := strings.Index(body[last:], text); pos < 0 {
			_, main, _ := strings.Cut(body, "<main>")
			t.Errorf("missing or misordered %q in %s", text, main)
		} else {
			last += pos + len(text)
		}
	}
	for _, text := range forbidden {
		if strings.Contains(body, text) {
			t.Errorf("unexpected %q", text)
		}
	}
}

func TestProjectShowsWikiBeforeJobsLink(t *testing.T) {
	t.Parallel()
	f, owner, reader, p := webProjectFixture(t)
	publishWebWiki(t, f.stateStore, f.s.Blobs, p.ID, map[string]string{"wiki/index.md": "# Wiki heading\n\nContent"})
	path := "/" + p.Namespace
	for _, token := range []string{owner, reader} {
		out := browserPage(t, f, path, token)
		if out.Code != 200 {
			t.Fatal(out.Code)
		}
		body := out.Body.String()
		checkPageText(t, body, []string{"<title>Platform notes · kioku</title>", p.Namespace,
			"<h1>Wiki heading</h1>", "原文とファイル</summary>", ">Views</h2>", "</ul>", `href="` + path + `/jobs">生成ジョブ</a>`},
			[]string{"<h1>Platform notes", "budget_usd", "Shared project context", "ログイン済み", "Wiki updated", "Wiki ページ", "原文を表示"})
		if strings.Count(body, "<h1>") != 1 || !strings.Contains(body, "<details><summary>原文とファイル") ||
			strings.Contains(body, `aria-label="View を追加"`) != (token == owner) {
			t.Error("incorrect Wiki heading, details, or role-specific controls")
		}
	}
}

func TestProjectWikiFileSelection(t *testing.T) {
	t.Parallel()
	f, owner, _, p := webProjectFixture(t)
	files := map[string]string{"wiki/z.md": "", "wiki/a.md": "[Topic](b.md)", "wiki/b.md": "Article without a heading"}
	keys := publishWebWiki(t, f.stateStore, f.s.Blobs, p.ID, files)
	path := "/" + p.Namespace
	page := func(query string, status int) string {
		t.Helper()
		out := browserPage(t, f, path+query, owner)
		if out.Code != status {
			t.Fatalf("%s = %d, want %d", query, out.Code, status)
		}
		return out.Body.String()
	}
	checkPageText(t, page("", 200), []string{"原文とファイル", ">wiki/a.md<", ">wiki/b.md<", ">wiki/z.md<"}, []string{"<h1>", "<article", "<pre", "Wiki はまだありません。"})
	checkPageText(t, page("?file=wiki/z.md", 200), []string{"原文とファイル", `<pre class="wiki-source"></pre>`}, []string{"<h1>", "<article"})
	checkPageText(t, page("?file=wiki/a.md", 200), []string{`?file=wiki%2Fb.md"`, ">Topic</a>", "[Topic](b.md)", ">wiki/a.md<", ">wiki/b.md<"}, []string{"<h1>"})
	page("?file=wiki/absent.md", 404)
	page("?file=../invalid.md", 404)
	fixtureCheck(t, f.s.Blobs.Delete(t.Context(), keys["wiki/a.md"]))
	page("?file=wiki/a.md", 500)
}

func TestProjectShowsUnpublishedWiki(t *testing.T) {
	t.Parallel()
	f, _, reader, p := webProjectFixture(t)
	path := "/" + p.Namespace
	out := browserPage(t, f, path, reader)
	if out.Code != 200 {
		t.Fatal(out.Code)
	}
	checkPageText(t, out.Body.String(), []string{"Wiki はまだありません。", `href="` + path + `/views/wiki">Wiki</a>`, " · <small>未生成", `href="` + path + `/jobs">生成ジョブ</a>`},
		[]string{"Wiki generation pending", "原文とファイル", "<h1>", "budget_usd"})
}

func TestProjectViewRowOrder(t *testing.T) {
	t.Parallel()
	f, owner, reader, p := webProjectFixture(t)
	viewsURL := "/api/projects/" + p.Namespace + "/views"
	if code := f.request("PATCH", viewsURL+"/wiki", owner, map[string]string{"title": "Team Wiki"}, nil); code != 200 {
		t.Fatal(code)
	}
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		row, err := q.ViewBySlug(p.ID, "project-map")
		if err != nil {
			return err
		}
		date := webFixtureTime.UnixMilli()
		row.CreatedAt = new(p.Created.Add(time.Second).UnixMilli())
		row.Data.GeneratedAt = &date
		row.Data.Status = store.NullableString("failed")
		row.Data.Error = store.NullableString("budget exceeded")
		return q.PutView(row)
	}))
	for _, token := range []string{owner, reader} {
		path := "/" + p.Namespace
		body := browserPage(t, f, path, token).Body.String()
		checkPageText(t, body, []string{`href="` + path + `/views/wiki">Team Wiki</a> · <small>未生成</small></li>`,
			`href="` + path + `/views/project-map">Project map</a> · <small>生成失敗 · budget exceeded · 2026-11-28 09:22 UTC</small></li>`}, nil)
	}
}

func TestJobsShowsRecentGenerationHistory(t *testing.T) {
	t.Parallel()
	f, owner, reader, p := webProjectFixture(t)
	path := "/" + p.Namespace
	page := func(count int) string {
		t.Helper()
		out := browserPage(t, f, path+"/jobs", reader)
		body := out.Body.String()
		if out.Code != 200 || out.Header().Get("Referrer-Policy") != "same-origin" ||
			strings.Count(body, `href="/api/projects/`+p.Namespace+"/jobs/") != count {
			t.Fatalf("history = %d, want HTTP 200 with %d jobs: %s", out.Code, count, body)
		}
		return body
	}
	checkPageText(t, page(0), []string{`href="` + path + `">← Wiki</a>`, "<h1>生成ジョブ</h1>",
		`action="/api/projects/` + p.Namespace + `/generate"`, "セッション予算（USD）",
		fmt.Sprintf(`name="budget_usd" type="number" min="0.50" max="%.2f" step="0.01" value="0.50" required`, float64(f.s.Config.AgentMaxSessionCents)/100),
		"生成ジョブはまだありません"}, nil)

	add := func(id, status, kind, pid, errorText string, created int64, automatic bool) {
		t.Helper()
		fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
			job := store.JobRow{ID: id, ProjectID: pid, Kind: kind, Status: status, Created: created,
				Data: store.JobData{Error: store.NullableString(errorText), Automatic: automatic}}
			if status == "running" {
				job.Phase = store.NullableString(string(model.PhasePreparing))
				job.Data.Run = &store.RunData{}
			}
			return q.PutJob(job)
		}))
	}
	statuses := []string{"queued", "running", "completed", "failed", "skipped"}
	dates := webFixtureTime.UnixMilli()
	for i, status := range statuses {
		msg := ""
		if status == "failed" {
			msg = "project " + p.ID + " failed"
		}
		add(fmt.Sprintf("job-%d", i), status, "generate", p.ID, msg, dates, i%2 == 0)
	}
	add("view-child", "completed", "view", p.ID, "", dates+1000, false)
	add("unrelated", "completed", "generate", "other", "", dates+1000, false)
	// ID descending for ties. The Project ID stays intact in the ID/link
	// column but is replaced wherever it occurs in the error column.
	checkPageText(t, page(5), []string{">job-4</a>", ">skipped</td>", ">job-3</a>", ">failed</td>", "project [project] failed",
		">job-2</a>", ">completed</td>", ">job-1</a>", ">running</td>", ">job-0</a>", ">queued</td>", ">—</td>"},
		[]string{"view-child", "unrelated", p.ID})
	add(p.ID, "completed", "generate", p.ID, p.ID, dates+1, false)
	checkPageText(t, page(5), []string{">" + p.ID + "</a>", ">[project]</td>", ">job-4</a>", ">job-1</a>"}, []string{"job-0", "view-child", "unrelated"})
	if status := f.request("GET", "/api/projects/"+p.Namespace+"/jobs/"+p.ID, owner, nil, nil); status != 200 {
		t.Fatal("detail link before pruning", status)
	}
	now := webFixtureTime.Add(31 * 24 * time.Hour).UnixMilli()
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error { return q.CompactHistory(p.ID, &now) }))
	if status := f.request("GET", "/api/projects/"+p.Namespace+"/jobs/"+p.ID, owner, nil, nil); status != 404 {
		t.Fatal("detail link after pruning", status)
	}
}

type jobsHookCatalog struct {
	catalog
	readAfter   func(*http.Request, error) error
	writeBefore func(*http.Request) error
}

func (d *jobsHookCatalog) Read(ctx context.Context, fn func(*store.Queries) error) error {
	err := d.catalog.Read(ctx, fn)
	if req, ok := ctx.Value(mutationRequestKey{}).(*http.Request); ok && d.readAfter != nil {
		return d.readAfter(req, err)
	}
	return err
}

func (d *jobsHookCatalog) Write(ctx context.Context, fn func(*store.Queries) error) error {
	if req, ok := ctx.Value(mutationRequestKey{}).(*http.Request); ok && d.writeBefore != nil {
		if err := d.writeBefore(req); err != nil {
			return err
		}
	}
	return d.catalog.Write(ctx, fn)
}

func TestJobsAccessAndErrorResponses(t *testing.T) {
	t.Parallel()
	f, owner, reader, p := webProjectFixture(t)
	outsider := f.login("outsider@example.com")
	expired := f.login("expired@example.com")
	_, agent := testAgent(t, f, owner, p.ID, "read")
	job, err := f.s.Cipher.SealJobCredential(auth.JobCredential{JobID: "job", Expires: time.Now().Add(time.Hour).UnixMilli()})
	fixtureCheck(t, err)
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		session := fixtureSessionsGet(t, q, auth.Hash(expired))
		session.Expires = time.Now().Add(-time.Hour)
		fixtureSessionsPut(t, q, auth.Hash(expired), session)
		fixtureJobsPut(t, q, "job", fixtureJob{ID: "job", UserID: fixtureSessionsGet(t, q, auth.Hash(owner)).UserID, ProjectID: p.ID, Kind: "generate", Status: "running", Created: webFixtureTime, Run: &fixtureAgentRun{Phase: model.PhasePreparing, PreparedAt: webFixtureTime, Deadline: time.Now().Add(time.Hour), Attempt: fixtureAttempt{ID: "job"}}})
		return q.PutJob(store.JobRow{ID: "secret-job", ProjectID: p.ID, Kind: "generate", Status: "failed", Created: webFixtureTime.UnixMilli(), Data: store.JobData{Error: store.NullableString("secret failure")}})
	}))
	path := "/" + p.Namespace + "/jobs"
	for _, tc := range []struct {
		name, path, token, bearer string
		code                      int
	}{
		{"member", path, reader, "", 200},
		{"missing", "/acme/unknown/jobs", owner, "", 404},
		{"outsider", path, outsider, "", 404},
		{"expired", path, expired, "", 404},
		{"anonymous", path, "", "", 404},
		{"agent", path, "", agent, 403},
		{"job", path, "", job, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", tc.path, nil)
			if tc.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tc.bearer)
			}
			if tc.token != "" {
				req.AddCookie(&http.Cookie{Name: "kioku_session", Value: tc.token})
			}
			out := httptest.NewRecorder()
			f.s.Handler().ServeHTTP(out, req)
			media := "text/html; charset=utf-8"
			if tc.code == 403 {
				media = "application/json; charset=utf-8"
			}
			body := out.Body.String()
			if out.Code != tc.code || out.Header().Get("Content-Type") != media ||
				strings.Contains(body, "secret failure") != (tc.code == 200) {
				t.Fatalf("access = %d, %v, %s", out.Code, out.Header(), body)
			}
			if tc.code != 200 {
				checkPageText(t, body, nil, []string{"secret-job", "Platform notes", "budget_usd"})
			}
			if tc.name == "anonymous" {
				checkPageText(t, body, []string{`href="/?return=%2F">ログイン</a>`}, nil)
			}
		})
	}
	f.s.Store = &jobsHookCatalog{catalog: f.stateStore, readAfter: func(r *http.Request, err error) error {
		if err == nil && r.Pattern == "GET /{org}/{slug}/jobs" {
			return errors.New("test read error")
		}
		return err
	}}
	if out := browserPage(t, f, path, reader); out.Code != 500 || out.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatal(out.Code, out.Header(), out.Body)
	}
	f.s.Store = f.stateStore
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		row, err := q.Project(p.ID)
		if err != nil {
			return err
		}
		row.Deleting = true
		return q.PutProject(row)
	}))
	if out := browserPage(t, f, path, reader); out.Code != 409 || out.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatal(out.Code, out.Header(), out.Body)
	}
	if out := browserPage(t, f, path, outsider); out.Code != 404 {
		t.Fatal("deletion disclosed to nonmember", out.Code)
	}
}

func generationForm(t *testing.T, endpoint, token, origin, budget string) *http.Request {
	t.Helper()
	form := url.Values{"budget_usd": {budget}}
	req, err := http.NewRequestWithContext(t.Context(), "POST", endpoint, strings.NewReader(form.Encode()))
	fixtureCheck(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", origin)
	req.AddCookie(&http.Cookie{Name: "kioku_session", Value: token})
	return req
}

func serveWebRequest(f *fixture, req *http.Request) *httptest.ResponseRecorder {
	out := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(out, req)
	return out
}

func TestGenerationFormLinksBackToJobs(t *testing.T) {
	t.Parallel()
	f, owner, reader, p := webProjectFixture(t)
	path := "/" + p.Namespace
	api := "/api/projects" + path
	post := func(token, origin, budget string) *httptest.ResponseRecorder {
		return serveWebRequest(f, generationForm(t, f.url+api+"/generate", token, origin, budget))
	}
	count := func() (jobs, audit int) {
		t.Helper()
		db := fixtureSQLDatabase(t, f)
		fixtureCheck(t, db.QueryRow("SELECT count(*) FROM jobs WHERE project_id=?", p.ID).Scan(&jobs))
		fixtureCheck(t, db.QueryRow("SELECT count(*) FROM audit WHERE project_id=?", p.ID).Scan(&audit))
		return
	}
	_, beforeAudit := count()
	expired := f.login("expired@example.com")
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		s := fixtureSessionsGet(t, q, auth.Hash(expired))
		s.Expires = time.Now().Add(-time.Hour)
		fixtureSessionsPut(t, q, auth.Hash(expired), s)
		return nil
	}))
	for _, tc := range []struct {
		token, origin, budget string
		want                  int
	}{
		{expired, f.url, "0.50", 401},
		{owner, f.url, "0.49", 400},
		{owner, "https://other.example", "0.50", 403},
	} {
		if out := post(tc.token, tc.origin, tc.budget); out.Code != tc.want || out.Header().Get("Content-Type") != "application/json; charset=utf-8" {
			t.Fatal(out.Code, out.Header(), out.Body)
		}
	}
	restore := fixtureSQLFault(t, f, "audit", "INSERT", "1")
	if out := post(reader, f.url, "0.50"); out.Code != 500 || out.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatal(out.Code, out.Header(), out.Body)
	}
	if jobs, audit := count(); jobs != 0 || audit != beforeAudit {
		t.Fatal("rejected POST left rows", jobs, audit)
	}
	restore()

	f.s.Config.MaxQueued = 1
	out := post(reader, f.url, "0.50")
	if out.Code != 200 || out.Header().Get("Content-Type") != "text/html; charset=utf-8" || out.Header().Get("Referrer-Policy") == "same-origin" {
		t.Fatal(out.Code, out.Header())
	}
	history := browserPage(t, f, path+"/jobs", reader)
	if history.Code != 200 || history.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatal(history.Code, history.Header())
	}
	var jobID string
	fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
		jobs, err := q.RecentGenerationJobs(p.ID, 5)
		if err == nil && len(jobs) == 1 && jobs[0].Data.AgentBudgetCents == 50 {
			jobID = jobs[0].ID
		}
		return err
	}))
	if jobID == "" {
		t.Fatal("missing committed $0.50 job")
	}
	detail := `href="` + api + "/jobs/" + jobID + `"`
	checkPageText(t, out.Body.String(), []string{"生成ジョブを開始しました", "サーバーに設定された生成処理を使用します。", detail,
		"ジョブの状態を確認", `href="` + path + `/jobs">生成ジョブへ</a>`}, []string{"プロジェクト一覧へ"})
	checkPageText(t, history.Body.String(), []string{detail, ">queued</td>"}, nil)
	if again := post(reader, f.url, "0.50"); again.Code != 429 || again.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatal(again.Code, again.Header(), again.Body)
	}
	if jobs, audit := count(); jobs != 1 || audit != beforeAudit+1 {
		t.Fatal("queue rejection changed state", jobs, audit)
	}
}

func TestJobHistoryConcurrency(t *testing.T) {
	t.Parallel()
	for _, sequential := range []bool{false, true} {
		t.Run(fmt.Sprintf("read-after-commit-%t", sequential), func(t *testing.T) {
			f, owner, _, p := webProjectFixture(t)
			path := "/" + p.Namespace + "/jobs"
			arrived, resume := make(chan string, 2), make(chan struct{})
			gate, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			f.s.Store = &jobsHookCatalog{catalog: f.stateStore, readAfter: func(r *http.Request, err error) error {
				if name := r.URL.Query().Get("gate"); name != "" {
					arrived <- name
					select {
					case <-resume:
					case <-gate.Done():
						return gate.Err()
					}
				}
				return err
			}}
			read := func(name string) <-chan *httptest.ResponseRecorder {
				got := make(chan *httptest.ResponseRecorder, 1)
				r := httptest.NewRequest("GET", path+"?gate="+name, nil)
				r.AddCookie(&http.Cookie{Name: "kioku_session", Value: owner})
				go func() { got <- serveWebRequest(f, r) }()
				return got
			}
			ready := func() {
				t.Helper()
				select {
				case <-arrived:
				case <-gate.Done():
					t.Fatal(gate.Err())
				}
			}
			a := read("a")
			ready()
			if sequential {
				out := serveWebRequest(f, generationForm(t, f.url+"/api/projects/"+p.Namespace+"/generate", owner, f.url, "0.50"))
				if out.Code != 200 {
					t.Fatal(out.Code)
				}
				b := <-read("")
				close(resume)
				old := <-a
				if b.Code != 200 || old.Code != 200 || b.Body.String() == old.Body.String() || !strings.Contains(old.Body.String(), "生成ジョブはまだありません") ||
					!strings.Contains(b.Body.String(), ">queued</td>") {
					t.Fatal("GET did not reflect its own completed read")
				}
			} else {
				b := read("b")
				ready()
				close(resume)
				first, second := <-a, <-b
				if first.Code != 200 || second.Code != 200 || first.Body.String() != second.Body.String() {
					t.Fatal("parallel GETs rendered different history")
				}
			}
		})
	}
	for _, slots := range []int{0, 1, 2} {
		t.Run(fmt.Sprintf("write-slots-%d", slots), func(t *testing.T) {
			f, owner, _, p := webProjectFixture(t)
			f.s.Config.MaxQueued = slots
			start, resume := make(chan struct{}, 2), make(chan struct{})
			gate, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			f.s.Store = &jobsHookCatalog{catalog: f.stateStore, writeBefore: func(*http.Request) error {
				start <- struct{}{}
				select {
				case <-resume:
					return nil
				case <-gate.Done():
					return gate.Err()
				}
			}}
			results := make(chan int, 2)
			for range 2 {
				req := generationForm(t, f.url+"/api/projects/"+p.Namespace+"/generate", owner, f.url, "0.50")
				go func() { results <- serveWebRequest(f, req).Code }()
			}
			for range 2 {
				select {
				case <-start:
				case <-gate.Done():
					t.Fatal(gate.Err())
				}
			}
			close(resume)
			codes := []int{<-results, <-results}
			slices.Sort(codes)
			want := []int{429, 429}
			for i := 0; i < slots; i++ {
				want[i] = 200
			}
			if !slices.Equal(codes, want) {
				t.Fatalf("response codes %v, want %v", codes, want)
			}
			var jobs []store.JobRow
			fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
				var err error
				jobs, err = q.RecentGenerationJobs(p.ID, 5)
				return err
			}))
			if len(jobs) != slots || len(jobs) == 2 && jobs[0].ID == jobs[1].ID {
				t.Fatal("wrong committed jobs", jobs, slots)
			}
		})
	}
}

type cutGenerationResponse struct {
	http.ResponseWriter
}

func (w cutGenerationResponse) Write(b []byte) (int, error) {
	w.Header().Set("Content-Length", fmt.Sprint(len(b)))
	w.ResponseWriter.WriteHeader(http.StatusOK)
	_, err := w.ResponseWriter.Write(b[:len(b)/2])
	if err == nil {
		_ = http.NewResponseController(w.ResponseWriter).Flush()
	}
	panic(http.ErrAbortHandler)
}

func TestGenerationFormCommitSurvivesLostResponse(t *testing.T) {
	t.Parallel()
	f, owner, _, p := webProjectFixture(t)
	api := "/api/projects/" + p.Namespace + "/generate"

	// Template execution fails after rendering some HTML and committing the job.
	form := generationForm(t, f.url+api, owner, f.url, "0.50")
	form.Pattern = "POST /api/projects/{org}/{slug}/generate"
	form.SetPathValue("org", "acme")
	form.SetPathValue("slug", p.Slug)
	malformed := httptest.NewRecorder()
	brokenPage := template.Must(template.Must(pageShell.Clone()).Parse(`{{define "body"}}<p>Partial response</p>{{.Missing.Field}}{{end}}`))
	f.s.wrap(func(w http.ResponseWriter, r *http.Request, uid string) error {
		return f.s.generateWithTemplate(w, r, uid, brokenPage)
	}, true)(malformed, form)
	if malformed.Code != http.StatusInternalServerError || malformed.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
		strings.TrimSpace(malformed.Body.String()) != `{"error":"internal server error"}` {
		t.Fatal(malformed.Code, malformed.Header(), malformed.Body)
	}
	getJobs := func() []store.JobRow {
		t.Helper()
		var jobs []store.JobRow
		fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
			var err error
			jobs, err = q.RecentGenerationJobs(p.ID, 5)
			return err
		}))
		return jobs
	}
	if jobs := getJobs(); len(jobs) != 1 {
		t.Fatal("render failure lost the job", jobs)
	}

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.s.Handler().ServeHTTP(cutGenerationResponse{w}, r)
	}))
	defer ts.Close()
	res, err := ts.Client().Do(generationForm(t, ts.URL+api, owner, f.url, "0.50"))
	fixtureCheck(t, err)
	defer res.Body.Close()
	content, err := io.ReadAll(res.Body)
	if res.StatusCode != 200 || !errors.Is(err, io.ErrUnexpectedEOF) || len(content) == 0 {
		t.Fatalf("request was not interrupted mid-response: %d, %v, %d bytes", res.StatusCode, err, len(content))
	}
	lost := getJobs()
	if len(lost) != 2 {
		t.Fatal("interrupted response lost or duplicated the job", lost)
	}
	out := serveWebRequest(f, generationForm(t, f.url+api, owner, f.url, "0.50"))
	if out.Code != 200 {
		t.Fatal(out.Code)
	}
	after := getJobs()
	if len(after) != 3 || !slices.ContainsFunc(after, func(row store.JobRow) bool { return row.ID != lost[0].ID && row.ID != lost[1].ID }) {
		t.Fatal("manual resubmission did not create a distinct job", after)
	}
}
