package server

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/internal/transcript"
	"github.com/mash/kioku/internal/wiki"
)

func postDelta(t *testing.T, f *fixture, token, pid, sid, base, last, body string) int {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	d := transcript.Delta{Base: base, Last: last, Events: []transcript.Event{{ID: last, Kind: "user", Text: body}}}
	if err := json.NewEncoder(gz).Encode(d); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "POST", f.url+f.publicPath("/api/projects/"+pid+"/sessions/"+sid+"/append"), &b)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Kioku-Client-Version", "dev")
	req.Header.Set("Content-Encoding", "gzip")
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 300 {
		var c transcript.Cursor
		if err = json.NewDecoder(resp.Body).Decode(&c); err != nil || c.Last != last {
			t.Fatal(c, err)
		}
	}
	return resp.StatusCode
}

func TestSessionReceipt(t *testing.T) {
	f, token, p, _ := managedFixture(t)
	now := time.Unix(1800000000, 0)
	f.s.storage.now = func() time.Time { return now }
	due := now.Add(time.Hour)
	if code := postDelta(t, f, token, p.ID, "chat", "", "one", "first"); code != 202 {
		t.Fatal(code)
	}
	now = now.Add(30 * time.Minute)
	if code := postDelta(t, f, token, p.ID, "chat", "one", "two", "second"); code != 202 {
		t.Fatal(code)
	}
	now = now.Add(15 * time.Minute)
	if code := postDelta(t, f, token, p.ID, "chat", "one", "two", "second"); code != 200 {
		t.Fatal(code)
	}
	if code := postDelta(t, f, token, p.ID, "chat", "one", "other", "stale"); code != 409 {
		t.Fatal(code)
	}
	var c transcript.Cursor
	if code := f.request("GET", "/api/projects/"+p.ID+"/sessions/chat/cursor", token, nil, &c); code != 200 || c.Last != "two" {
		t.Fatal(code, c)
	}
	fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
		proj, e := q.Project(p.ID)
		if e != nil {
			return e
		}
		rows, e := q.ProjectInbox(p.ID)
		if len(rows) != 2 || proj.NextGenerateAt == nil || *proj.NextGenerateAt != due.UnixMilli() {
			t.Fatal(rows, proj.NextGenerateAt, due)
		}
		return e
	}))
	for _, step := range []struct {
		at   time.Time
		want int
	}{{due.Add(-time.Millisecond), 0}, {due, 1}, {due.Add(time.Hour), 1}} {
		generationTick(t, f, step.at)
		fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
			if got := len(fixtureJobsList(t, q, p.ID)); got != step.want {
				t.Fatal(step, got)
			}
			return nil
		}))
	}
}

func TestSessionUpdateDeadline(t *testing.T) {
	f, token, p, _ := managedFixture(t)
	publishWebWiki(t, f.stateStore, f.s.Blobs, p.ID, map[string]string{"wiki/index.md": "# Index"})
	now := time.Now().Truncate(time.Millisecond)
	f.s.storage.now = func() time.Time { return now }
	due := now.Add(12 * time.Hour)
	for _, sid := range []string{"first", "second", "overdue"} {
		if code := postDelta(t, f, token, p.ID, sid, "", "one", "text"); code != 202 {
			t.Fatal(code)
		}
		if got := fixtureProjectsGet(t, f, p.ID).NextGenerateAt; !got.Equal(due) {
			t.Fatalf("%s: deadline %v, want %v", sid, got, due)
		}
		now = now.Add(7 * time.Hour)
	}
	generationTick(t, f, now)
	if got := fixtureProjectsGet(t, f, p.ID).NextGenerateAt; !got.IsZero() {
		t.Fatalf("queued generation retained deadline %v", got)
	}
}

func TestSessionBinding(t *testing.T) {
	f, owner, p := orgProject(t)
	member := f.login("member@example.com")
	joinConsentProject(t, f, p.ID, owner, member)
	other := consentProject(t, f, owner, "acme/other")
	_, read := testAgent(t, f, owner, p.ID, "read")
	if c := postDelta(t, f, owner, p.ID, "fixed", "", "1", "first"); c != 202 {
		t.Fatal(c)
	}
	for _, tc := range []struct{ user, pid string }{{member, p.ID}, {owner, other.ID}, {read, p.ID}} {
		if c := f.request("GET", "/api/projects/"+tc.pid+"/sessions/fixed/cursor", tc.user, nil, nil); c != 403 {
			t.Fatalf("cursor status %d", c)
		}
		if c := postDelta(t, f, tc.user, tc.pid, "fixed", "1", "2", "second"); c != 403 {
			t.Fatalf("append status %d", c)
		}
	}
	if c := postDelta(t, f, owner, p.ID, "fixed", "1", "2", "second"); c != 202 {
		t.Fatal(c)
	}
}

func TestSessionExtractionThenAnalysis(t *testing.T) {
	f, token, p, ma := managedFixture(t)
	ctx := t.Context()
	if code := postDelta(t, f, token, p.ID, "chat", "", "one", "release in April"); code != 202 {
		t.Fatal(code)
	}
	if code := postDelta(t, f, token, p.ID, "chat", "one", "two", "change to May"); code != 202 {
		t.Fatal(code)
	}
	j := managedJob(t, f, token, p.ID, false)
	if err := f.s.runQueuedJobs(ctx); err != nil {
		t.Fatal(err)
	}
	var child store.JobRow
	fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error { var err error; child, err = q.GenerationChild(j.ID); return err }))
	if child.Kind != "extract" || child.Data.Run == nil || child.Data.Run.InputFileID == nil {
		t.Fatalf("expected extraction, got %+v", child)
	}
	input := readInput(t, ma.Input(*child.Data.Run.InputFileID))
	if !strings.Contains(input["session.jsonl"], "release in April") || !strings.Contains(input["session.jsonl"], "change to May") || input["WIKI.md"] != "" {
		t.Fatal(input)
	}
	if got := fixtureProjectsGet(t, f, p.ID).NextGenerateAt; !got.IsZero() {
		t.Fatalf("manual generation retained deadline %v", got)
	}
	now := time.Now().Truncate(time.Millisecond)
	f.s.storage.now = func() time.Time { return now }
	if code := postDelta(t, f, token, p.ID, "chat", "two", "three", "late change"); code != 202 {
		t.Fatal(code)
	}
	path := wiki.Origin{Session: "chat"}.Path()
	page := "---\nsession_id: chat\n---\n- Owner moved release to May."
	ma.SetOutput(*child.SessionID, outputArchive(t, map[string]string{path: page}))
	ma.SetStatus(*child.SessionID, "idle", "end_turn", 1)
	if err := f.s.reconcileAgentJob(ctx, child); err != nil {
		t.Fatal(err)
	}
	extract, err := f.s.loadJob(ctx, child.ID)
	if err != nil || extract.Status != "completed" {
		t.Fatal(err, extract.Status, store.ValueString(extract.Data.Error))
	}
	if err = f.s.runQueuedJobs(ctx); err != nil {
		t.Fatal(err)
	}
	parent, err := f.s.loadJob(ctx, j.ID)
	if err != nil || parent.Data.Run == nil || parent.Data.Run.InputFileID == nil {
		t.Fatal(err, parent)
	}
	input = readInput(t, ma.Input(*parent.Data.Run.InputFileID))
	if input[path] != page || input["changed-sources.txt"] != path+"\n" || input["session.jsonl"] != "" || input["WIKI.md"] == "" {
		t.Fatal(input)
	}
	ma.SetOutput(*parent.SessionID, outputArchive(t, map[string]string{"wiki/index.md": "# Index", "wiki/overview.md": "May", "wiki/log.md": "change", "wiki/analysis-launch.md": "[Decision](" + strings.TrimPrefix(path, "wiki/") + ")"}))
	ma.SetStatus(*parent.SessionID, "idle", "end_turn", 1)
	if err = f.s.reconcileAgentJob(ctx, parent); err != nil {
		t.Fatal(err)
	}
	fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
		proj, e := q.Project(p.ID)
		if e != nil {
			return e
		}
		if want := now.Add(12 * time.Hour); proj.NextGenerateAt == nil || *proj.NextGenerateAt != want.UnixMilli() {
			t.Fatalf("input received during initial generation should be due at %v, got %v", want, proj.NextGenerateAt)
		}
		if proj.Data.SourceRevision != 1 || proj.Data.AnalyzedRevision != 1 {
			t.Fatal(proj)
		}
		rows, e := q.ProjectInbox(p.ID)
		if e != nil || len(rows) != 1 || rows[0].RunID != nil {
			t.Fatal(e, rows)
		}
		_, e = q.WikiFile(p.ID, path)
		return e
	}))
}

func TestSessionCutover(t *testing.T) {
	f, token, p, _ := managedFixture(t)
	const url = "https://example.com/a?lang=ja"
	body := "---\nsource_url: " + url + "\nupdated_at: 2026-01-01T00:00:00Z\n---\n原資料"
	publishWebWiki(t, f.stateStore, f.s.Blobs, p.ID, map[string]string{"wiki/source-old.md": body, "wiki/index.md": "[source](source-old.md#heading)", "wiki/concept-old.md": "[source](./source-old.md)"})
	want := wiki.Origin{URL: url}.Path()
	for range 2 {
		fixtureCheck(t, f.s.PrepareSessionWiki(t.Context()))
		pages := f.readWiki("/api/projects/"+p.ID, token)
		if len(pages) != 3 || pages[want] != body || pages["wiki/index.md"] != "[source]("+strings.TrimPrefix(want, "wiki/")+"#heading)" || !strings.Contains(pages["wiki/concept-old.md"], strings.TrimPrefix(want, "wiki/")) {
			t.Fatal(pages)
		}
		fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
			proj, e := q.Project(p.ID)
			if e != nil {
				return e
			}
			if proj.Data.SourceRevision != 1 || proj.Data.AnalyzedRevision != 0 || proj.NextGenerateAt == nil {
				t.Fatal(proj)
			}
			return nil
		}))
	}
	if code := postDelta(t, f, token, p.ID, "new", "", "one", "undrained"); code != 202 {
		t.Fatal(code)
	}
	if err := f.s.PrepareSessionWiki(t.Context()); err == nil {
		t.Fatal("cutover ignored pending inputs")
	}
}

func TestSessionExtractionRetryLimit(t *testing.T) {
	f, token, p, ma := managedFixture(t)
	if code := postDelta(t, f, token, p.ID, "retry", "", "first", "text"); code != 202 {
		t.Fatal(code)
	}
	for n := 1; n <= 3; n++ {
		parent := managedJob(t, f, token, p.ID, false)
		ctx := t.Context()
		fixtureCheck(t, f.s.runQueuedJobs(ctx))
		var child store.JobRow
		fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error { var err error; child, err = q.GenerationChild(parent.ID); return err }))
		ma.SetStatus(*child.SessionID, "idle", "retries_exhausted", 1)
		fixtureCheck(t, f.s.reconcileAgentJob(ctx, child))
		fixtureCheck(t, f.s.runQueuedJobs(ctx))
		j, err := f.s.loadJob(ctx, parent.ID)
		if err != nil || j.Data.ExtractionFailures != 1 || j.Data.Run != nil {
			t.Fatal(j, err)
		}
		fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
			rows, e := q.ProjectInbox(p.ID)
			if e != nil {
				return e
			}
			if len(rows) != 1 || rows[0].Data.Failures != n || rows[0].RunID != nil {
				t.Fatal(n, rows)
			}
			_, _, last, e := q.TranscriptCursor("retry")
			if last != "first" {
				t.Fatal(last)
			}
			return e
		}))
	}
	body := browserPage(t, f, "/"+p.Namespace+"/jobs", token).Body.String()
	checkPageText(t, body, []string{"生成失敗回数 3", "隔離済み", "予定なし"}, nil)

	// A later automatic batch must not bypass quarantine for this session.
	if code := postDelta(t, f, token, p.ID, "retry", "first", "later", "next"); code != 202 {
		t.Fatal(code)
	}
	ctx := t.Context()
	generationTick(t, f, time.Now().Add(13*time.Hour))
	fixtureCheck(t, f.s.runQueuedJobs(ctx))
	fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
		rows, err := q.ProjectInbox(p.ID)
		if len(rows) != 2 || rows[0].RunID != nil || rows[1].RunID != nil {
			t.Fatal(rows)
		}
		return err
	}))
	parent := managedJob(t, f, token, p.ID, false)
	child := nextExtraction(t, f, parent.ID)
	input := readInput(t, ma.Input(*child.Data.Run.InputFileID))["session.jsonl"]
	if !strings.Contains(input, "first") || !strings.Contains(input, "later") {
		t.Fatal(input)
	}
	ma.SetOutput(*child.SessionID, outputArchive(t, map[string]string{"wiki/session.md": "Reprocessed."}))
	ma.SetStatus(*child.SessionID, "idle", "end_turn", 1)
	fixtureCheck(t, f.s.reconcileAgentJob(ctx, child))
	fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
		rows, err := q.ProjectInbox(p.ID)
		if len(rows) != 0 {
			t.Fatal(rows)
		}
		return err
	}))
}

func nextExtraction(t *testing.T, f *fixture, parent string) store.JobRow {
	t.Helper()
	ctx := t.Context()
	fixtureCheck(t, f.s.runQueuedJobs(ctx))
	var child store.JobRow
	fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
		var err error
		child, err = q.GenerationChild(parent)
		return err
	}))
	if child.Kind != "extract" || child.SessionID == nil {
		t.Fatal(child)
	}
	return child
}

func TestSessionExtractionCorrection(t *testing.T) {
	for _, succeed := range []bool{false, true} {
		f, token, p, ma := managedFixture(t)
		ctx := t.Context()
		if code := postDelta(t, f, token, p.ID, "chat", "", "1", "release"); code != 202 {
			t.Fatal(code)
		}
		parent := managedJob(t, f, token, p.ID, false)
		first := nextExtraction(t, f, parent.ID)
		bad := map[string]string{"wiki/private-name.yaml": "bad"}
		ma.SetOutput(*first.SessionID, outputArchive(t, bad))
		ma.SetStatus(*first.SessionID, "idle", "end_turn", 1)
		fixtureCheck(t, f.s.reconcileAgentJob(ctx, first))
		retry := nextExtraction(t, f, parent.ID)
		if retry.Data.ViewTask.Correction != "invalid wiki filename" || retry.ID == first.ID {
			t.Fatal(retry)
		}
		files := bad
		if succeed {
			files = map[string]string{"wiki/session.md": "- Approved [release](document-1.md).", "wiki/document-1.md": "---\nsource_url: https://example.com/doc\nfetched_at: 2026-01-01T00:00:00Z\n---\nRelease"}
		}
		ma.SetOutput(*retry.SessionID, outputArchive(t, files))
		ma.SetStatus(*retry.SessionID, "idle", "end_turn", 1)
		fixtureCheck(t, f.s.reconcileAgentJob(ctx, retry))
		fixtureCheck(t, f.s.runQueuedJobs(ctx))
		var j model.Job
		if code := f.request("GET", "/api/projects/"+p.ID+"/jobs/"+parent.ID, token, nil, &j); code != 200 {
			t.Fatal(code)
		}
		if !succeed {
			if j.ExtractionFailures != 1 || len(j.ExtractionErrors) != 1 || !j.ExtractionErrors[0].Retried || j.ExtractionErrors[0].Reason != "invalid wiki filename" || j.ExtractionErrors[0].Attempts != 1 {
				t.Fatal(j)
			}
			continue
		}
		pages := f.readWiki("/api/projects/"+p.ID, token)
		path := wiki.Origin{Session: "chat"}.Path()
		doc := wiki.Origin{URL: "https://example.com/doc"}.Path()
		if j.ExtractionFailures != 0 || !strings.Contains(pages[path], strings.TrimPrefix(doc, "wiki/")) || !strings.Contains(pages[doc], "Release") {
			t.Fatal(j, pages)
		}
	}

}

func TestSessionDocumentFreshness(t *testing.T) {
	f, token, p, ma := managedFixture(t)
	ctx := t.Context()
	const url = "https://example.com/doc?lang=ja"
	path := wiki.Origin{URL: url}.Path()
	var expected string
	for _, tc := range []struct {
		sid, updated, fetched, text string
		changed, failAnalysis       bool
	}{
		{"one", "01", "02", "April", true, true},
		{"two", "01", "04", "duplicate", false, false},
		{"three", "02", "03", "late", false, false},
		{"four", "04", "05", "partial May", true, false},
	} {
		if c := postDelta(t, f, token, p.ID, tc.sid, "", "1", tc.text); c != 202 {
			t.Fatal(c)
		}
		var j fixtureJob
		if tc.sid == "three" {
			generationTick(t, f, time.Now().Add(13*time.Hour))
			fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
				row, err := q.NextQueued(1)
				j.ID = row.ID
				return err
			}))
		} else {
			j = managedJob(t, f, token, p.ID, false)
		}
		fixtureCheck(t, f.s.runQueuedJobs(ctx))
		var child store.JobRow
		fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error { var err error; child, err = q.GenerationChild(j.ID); return err }))
		body := "---\nsource_url: " + url + "\nupdated_at: 2026-03-" + tc.updated + "T12:00:00Z\nfetched_at: 2026-03-" + tc.fetched + "T12:00:00Z\n---\n" + tc.text
		ma.SetOutput(*child.SessionID, outputArchive(t, map[string]string{path: body}))
		ma.SetStatus(*child.SessionID, "idle", "end_turn", 1)
		fixtureCheck(t, f.s.reconcileAgentJob(ctx, child))
		fixtureCheck(t, f.s.runQueuedJobs(ctx))
		if tc.changed {
			expected = body
		}
		pages := f.readWiki("/api/projects/"+p.ID, token)
		if pages[path] != expected {
			t.Fatal(tc, pages)
		}
		parent, err := f.s.loadJob(ctx, j.ID)
		fixtureCheck(t, err)
		if tc.sid == "three" {
			if parent.Data.Run != nil || parent.Status != "completed" {
				t.Fatal("unexpected analysis", parent.Status)
			}
			continue
		}
		if parent.SessionID == nil {
			t.Fatal("missing analysis", tc, parent.Status)
		}
		if tc.failAnalysis {
			ma.SetStatus(*parent.SessionID, "idle", "retries_exhausted", 1)
		} else {
			ma.SetOutput(*parent.SessionID, outputArchive(t, map[string]string{"wiki/index.md": "index", "wiki/overview.md": "overview", "wiki/log.md": "log"}))
			ma.SetStatus(*parent.SessionID, "idle", "end_turn", 1)
		}
		fixtureCheck(t, f.s.reconcileAgentJob(ctx, parent))
		fixtureCheck(t, f.s.runQueuedJobs(ctx))
		f.completeFixtureViews(storedJob(t, f, j.ID))
		current, err := f.s.loadJob(ctx, j.ID)
		fixtureCheck(t, err)
		if tc.failAnalysis && current.Status != "failed" || !tc.failAnalysis && current.Status != "completed" {
			t.Fatalf("analysis %s status=%s phase=%s error=%s", tc.sid, current.Status, store.ValueString(current.Phase), store.ValueString(current.Data.Error))
		}
	}
}

func TestSessionInputLifetime(t *testing.T) {
	for _, over := range []bool{false, true} {
		f, token, p, ma := managedFixture(t)
		ctx := t.Context()
		f.s.Config.MaxWikiBytes = 4096
		if status := postDelta(t, f, token, p.ID, "first", "", "one", "temporary text"); status != 202 {
			t.Fatal(status)
		}
		parent := managedJob(t, f, token, p.ID, false)
		fixtureCheck(t, f.s.runQueuedJobs(ctx))
		var child store.JobRow
		fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
			var err error
			child, err = q.GenerationChild(parent.ID)
			return err
		}))
		if status := postDelta(t, f, token, p.ID, "later", "", "two", "late receipt"); status != 202 {
			t.Fatal(status)
		}
		pages := map[string]string{}
		if over {
			pages[wiki.Origin{Session: "first"}.Path()] = "---\nsession_id: first\n---\n" + strings.Repeat("x", 4500)
		}
		ma.SetOutput(*child.SessionID, outputArchive(t, pages))
		ma.SetStatus(*child.SessionID, "idle", "end_turn", 1)
		fixtureCheck(t, f.s.reconcileAgentJob(ctx, child))
		count := 1
		if over {
			count = 0
		}
		fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
			items, err := q.ProjectInbox(p.ID)
			if err != nil {
				return err
			}
			if len(items) != count || count == 1 && items[0].Data.SessionID != "later" {
				t.Fatal(over, items)
			}
			_, _, cursor, err := q.TranscriptCursor("later")
			if cursor != "two" {
				t.Fatal("cursor rolled back")
			}
			return err
		}))
		_, err := f.s.storage.collectGarbage(ctx, p.ID)
		fixtureCheck(t, err)
		keys, err := f.s.Blobs.List(ctx, "projects/"+p.ID+"/.kioku/inbox/")
		fixtureCheck(t, err)
		if len(keys) != count {
			t.Fatal(keys)
		}
		if over && postDelta(t, f, token, p.ID, "later", "two", "three", "blocked") != 413 {
			t.Fatal("intake still enabled")
		}
	}
}
