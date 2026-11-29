package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/l10n"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

func languageRequest(f *fixture, method, path, bearer, cookie, origin, body string, code int, message string) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, f.url+path, strings.NewReader(body))
	r.Header.Set("Kioku-Client-Version", "dev")
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: "kioku_session", Value: cookie})
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(w, r)
	if w.Code != code {
		f.t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body, code)
	}
	if message != "" {
		var got map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, map[string]string{"error": message}) {
			f.t.Fatalf("%s %s: got %s, want error %q", method, path, w.Body, message)
		}
	}
	return w
}

func TestProjectLanguageRequestsDistinguishMissingNullAndMalformedValues(t *testing.T) {
	f := setupWithWorker(t, false)
	owner, outsider := f.login("alice@example.com"), f.login("bob@example.com")
	const projects, target = "/api/projects", "/api/projects/alice/docs"
	call := func(method, path, token, body string, code int, message string) *httptest.ResponseRecorder {
		return languageRequest(f, method, path, token, "", "", body, code, message)
	}
	w := call("POST", projects, owner, `{"name":"alice/docs"}`, 201, "")
	var created map[string]any
	fixtureCheck(t, json.Unmarshal(w.Body.Bytes(), &created))
	if created["name"] != "docs" || created["slug"] != "docs" || created["namespace"] != "alice/docs" ||
		created["wiki_language"] != "en" || created["revision"] != "" ||
		created["wiki_updated_at"] != "0001-01-01T00:00:00Z" || len(created) != 8 {
		t.Fatal(created)
	}
	if _, err := time.Parse(time.RFC3339, fmt.Sprint(created["created"])); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ field, message string }{
		{`"wiki_language":null`, l10n.InvalidWikiLanguage},
		{`"wiki_language":""`, l10n.InvalidWikiLanguage},
		{`"wiki_language":" ja "`, l10n.InvalidWikiLanguage},
		{`"wiki_language":"ja_JP"`, l10n.InvalidWikiLanguage},
		{`"wiki_language":"en-Latn-USA"`, l10n.InvalidWikiLanguage},
		{`"wiki_language":true`, l10n.InvalidJSON},
		{`"wiki_language":[]`, l10n.InvalidJSON},
		{`"unknown":"ja"`, l10n.InvalidJSON},
	} {
		call("POST", projects, owner, `{"name":"invalid",`+tc.field+`}`, 400, tc.message)
		call("PATCH", target, owner, "{"+tc.field+"}", 400, tc.message)
	}
	call("PATCH", target, owner, "{}", 400, l10n.InvalidWikiLanguage)
	call("POST", projects, owner, `{"name":"docs"}`, 409, "project name is already in use in this organization")
	call("POST", projects, outsider, `{"name":"alice/other"}`, 404, "organization not found or owner permission required")
	call("POST", projects, owner, `{"name":"no-org/other"}`, 404, "organization not found or owner permission required")
	call("POST", projects, "", `{"name":"other"}`, 401, "login required")
	call("PATCH", target, "", `{"wiki_language":"ja"}`, 401, "login required")
	call("GET", projects, "", "", 401, "login required")

	w = call("POST", projects, owner, `{"name":"explicit","wiki_language":"sr-Latn-RS"}`, 201, "")
	var explicit map[string]any
	fixtureCheck(t, json.Unmarshal(w.Body.Bytes(), &explicit))
	if explicit["wiki_language"] != "sr-Latn-RS" {
		t.Fatal(explicit)
	}
	fixtureSQL(t, f, "DELETE FROM project_members WHERE user_id=(SELECT id FROM users WHERE email='bob@example.com')")
	w = call("GET", projects, outsider, "", 200, "")
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal(w.Body)
	}
	restore := fixtureSQLFault(t, f, "projects", "INSERT", "new.slug='write-failure'")
	call("POST", projects, owner, `{"name":"write-failure"}`, 500, l10n.InternalServerError)
	restore()
	restore = fixtureSQLFault(t, f, "audit", "INSERT", "1=1")
	call("PATCH", target, owner, `{"wiki_language":"ja"}`, 500, l10n.InternalServerError)
	restore()
	w = call("PATCH", target, owner, `{"wiki_language":"en"}`, 204, "")
	if w.Body.Len() != 0 {
		t.Fatal(w.Body)
	}
}

func TestProjectLanguageUpdateNormalizesAndDoesNotQueueOrPublish(t *testing.T) {
	f := setupWithWorker(t, false)
	token := f.login("owner@example.com")
	var p fixtureProject
	if status := f.request("POST", "/api/projects", token, map[string]string{"name": "docs"}, &p); status != 201 {
		t.Fatal(status)
	}
	path := "/api/projects/" + p.Namespace
	ctx := t.Context()
	fixtureCheck(t, f.stateStore.Write(ctx, func(q *store.Queries) error {
		row, err := q.Project(p.ID)
		if err != nil {
			return err
		}
		row.WikiRevision = store.NullableString("previous")
		row.Data.WikiUpdatedAt = new(int64(5))
		row.NextGenerateAt = new(int64(15))
		if err := q.PutProject(row); err != nil {
			return err
		}
		if err := q.PutView(store.ViewRow{ProjectID: p.ID, ID: "existing-view", Slug: "existing", BundleHash: store.NullableString(string(model.HashContent([]byte("old-view")))), Data: store.ViewData{Title: store.NullableString("View"), Prompt: store.NullableString("write a View"), Status: store.NullableString("completed")}}); err != nil {
			return err
		}
		if err := q.PutWikiFile(store.WikiFileRow{ProjectID: p.ID, Path: "wiki/index.md", Hash: string(model.HashContent([]byte("old-wiki")))}); err != nil {
			return err
		}
		return q.PutInbox(store.InboxRow{ProjectID: p.ID, ID: "inbox", SourceURL: "https://example.com/source"})
	}))
	check := func(wantTag string, wantAudits int) {
		t.Helper()
		fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
			row, err := q.Project(p.ID)
			if err != nil {
				return err
			}
			view, err := q.View(p.ID, "existing-view")
			if err != nil {
				return err
			}
			file, err := q.WikiFile(p.ID, "wiki/index.md")
			if err != nil {
				return err
			}
			inbox, err := q.ProjectInbox(p.ID)
			if err != nil {
				return err
			}
			jobs, err := q.ProjectJobs(p.ID)
			if err != nil {
				return err
			}
			audits, err := q.ProjectAudit(p.ID)
			if err != nil {
				return err
			}
			if row.Data.WikiLanguage != wantTag || store.ValueString(row.WikiRevision) != "previous" ||
				row.Data.WikiUpdatedAt == nil || *row.Data.WikiUpdatedAt != 5 ||
				row.NextGenerateAt == nil || *row.NextGenerateAt != 15 ||
				file.Hash != string(model.HashContent([]byte("old-wiki"))) || store.ValueString(view.BundleHash) != string(model.HashContent([]byte("old-view"))) ||
				len(inbox) != 1 || inbox[0].ID != "inbox" || len(jobs) != 0 || len(audits) != wantAudits {
				t.Fatalf("unexpected state: row=%+v inbox=%+v jobs=%v audits=%v", row, inbox, jobs, audits)
			}
			return nil
		}))
		if len(f.s.wake) != 0 {
			t.Fatal("PATCH woke the worker")
		}
	}
	w := languageRequest(f, "PATCH", path, token, "", "", `{"wiki_language":"EN-gb"}`, 200, "")
	var response model.Project
	fixtureCheck(t, json.Unmarshal(w.Body.Bytes(), &response))
	if response.WikiLanguage != "en-GB" || response.Revision != "previous" {
		t.Fatal(response)
	}
	check("en-GB", 1)
	w = languageRequest(f, "PATCH", path, "", token, f.url, `{"wiki_language":"en-GB"}`, 204, "")
	if w.Body.Len() != 0 {
		t.Fatal(w.Body)
	}
	check("en-GB", 1)
	first := languageRequest(f, "POST", path+"/generate", token, "", "", "", 202, "")
	var queued model.Job
	fixtureCheck(t, json.Unmarshal(first.Body.Bytes(), &queued))
	for _, key := range []string{`"wiki_language"`, `"rewrite"`} {
		if strings.Contains(first.Body.String(), key) {
			t.Fatalf("internal field %s in public Job JSON", key)
		}
	}
	languageRequest(f, "PATCH", path, token, "", "", `{"wiki_language":"ja"}`, 200, "")
	fixtureCheck(t, f.stateStore.Write(ctx, func(q *store.Queries) error {
		row, err := q.Project(p.ID)
		if err != nil {
			return err
		}
		old, err := q.Job(queued.ID)
		if err != nil {
			return err
		}
		if old.Data.WikiLanguage != "en-GB" || old.Data.Rewrite {
			t.Fatal(old.Data)
		}
		manual, err := f.s.queueGeneration(q, row, old.Data.UserID, "", 0, false, time.Now(), true)
		if err != nil {
			return err
		}
		auto, err := f.s.queueGeneration(q, row, old.Data.UserID, "", 0, true, time.Now(), false)
		if err != nil {
			return err
		}
		manual, err = q.Job(manual.ID)
		if err != nil {
			return err
		}
		auto, err = q.Job(auto.ID)
		if err != nil {
			return err
		}
		if manual.Data.WikiLanguage != "ja" || !manual.Data.Rewrite || auto.Data.WikiLanguage != "ja" || auto.Data.Rewrite {
			t.Fatalf("wrong saved generation options: manual=%+v auto=%+v", manual.Data, auto.Data)
		}
		return nil
	}))
	fixtureCheck(t, f.stateStore.Write(ctx, func(q *store.Queries) error {
		old, err := q.Job(queued.ID)
		if err != nil {
			return err
		}
		old.Status, old.Phase = "running", store.NullableString("output_received")
		old.Data.Run = &store.RunData{BudgetCents: 100}
		return q.PutJob(old)
	}))
	rev, err := f.s.storage.publishWiki(ctx, queued.ID, map[string]string{"wiki/index.md": "# Wiki\n"})
	fixtureCheck(t, err)
	fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
		row, err := q.Project(p.ID)
		if err == nil && (row.Data.WikiLanguage != "ja" || store.ValueString(row.WikiRevision) != rev) {
			t.Fatal(row)
		}
		return err
	}))
}

func TestProjectLanguagePatchUsesOwnerScopeAndSameOrigin(t *testing.T) {
	f := setupWithWorker(t, false)
	owner, memberToken, outsider := f.login("owner@example.com"), f.login("member@example.com"), f.login("outside@example.com")
	var p fixtureProject
	if status := f.request("POST", "/api/projects", owner, map[string]string{"name": "docs"}, &p); status != 201 {
		t.Fatal(status)
	}
	path := "/api/projects/" + p.Namespace
	agent := "kioku_agent.test.scope"
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		member, err := q.Session(auth.Hash(memberToken))
		if err != nil {
			return err
		}
		if err := q.PutProjectMember(p.ID, member.UserID, "member"); err != nil {
			return err
		}
		session, err := q.Session(auth.Hash(owner))
		if err != nil {
			return err
		}
		data, err := store.EncodeSessionData(store.AgentSessionData{SessionRoleData: store.SessionRoleData{AgentID: store.NullableString("test"), Role: store.NullableString("write")}})
		if err != nil {
			return err
		}
		session.ID, session.Kind, session.ProjectID, session.Data = auth.Hash(agent), "agent", &p.ID, data
		return q.InsertSession(session)
	}))
	const body = `{"wiki_language":"ja"}`
	const agentError = "agent credential does not permit this operation"
	languageRequest(f, "POST", "/api/projects", agent, "", "", `{"name":"denied"}`, 403, agentError)
	for _, target := range []string{path, "/api/projects/owner/general", "/api/projects/owner/absent"} {
		languageRequest(f, "PATCH", target, agent, "", "", body, 403, agentError)
	}
	languageRequest(f, "PATCH", path, memberToken, "", "", body, 403, l10n.ProjectOwnerRequired)
	languageRequest(f, "PATCH", path, outsider, "", "", body, 404, "project not found")
	languageRequest(f, "PATCH", path, "", owner, "", body, 403, "browser mutations require Origin")
	languageRequest(f, "PATCH", path, "", owner, "https://example.net", body, 403, "cross-origin request denied")
	w := languageRequest(f, "GET", "/api/projects", agent, "", "", "", 200, "")
	var listed []map[string]any
	fixtureCheck(t, json.Unmarshal(w.Body.Bytes(), &listed))
	if len(listed) != 1 || listed[0]["namespace"] != p.Namespace || listed[0]["wiki_language"] != "en" ||
		listed[0]["inbox_count"] != float64(0) || !reflect.DeepEqual(listed[0]["inbox"], []any{}) || len(listed[0]) != 10 {
		t.Fatal(listed)
	}
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		audits, err := q.ProjectAudit(p.ID)
		if err != nil {
			return err
		}
		if len(audits) != 0 {
			t.Fatal(audits)
		}
		row, err := q.Project(p.ID)
		if err != nil {
			return err
		}
		row.Deleting = true
		return q.PutProject(row)
	}))
	languageRequest(f, "PATCH", path, owner, "", "", body, 409, "project deletion is in progress")
	w = languageRequest(f, "GET", "/api/projects", memberToken, "", "", "", 200, "")
	listed = nil
	fixtureCheck(t, json.Unmarshal(w.Body.Bytes(), &listed))
	if len(listed) != 1 || listed[0]["general"] != true {
		t.Fatal(listed)
	}
}

func TestSignupStoresFullPreferredTagIndependentlyOfUILanguage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers []string
		want    string
	}{
		{"full", []string{"fr-CA,ja;q=0.8"}, "fr-CA"},
		{"wildcard", []string{"*,ja;q=0.8"}, "en"},
		{"C", []string{"C,ja;q=0.8"}, "en"},
		{"POSIX", []string{"POSIX,ja;q=0.8"}, "en"},
		{"invalid", []string{"fr_CA,ja;q=0.8"}, "en"},
		{"tie", []string{"fr-CA;q=0.8", "ja;q=0.8"}, "fr-CA"},
		{"excluded", []string{"ja;q=0"}, "en"},
		{"none", nil, "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSignupE2E(t, "", map[string]oauthTestLogin{"alice": {subject: "alice", email: "alice@example.com"}}, false)
			callback := e.oauthCallbackRequest("/auth/google/start", "alice", "")
			callback.AddCookie(&http.Cookie{Name: "kioku_lang", Value: "ja"})
			for _, h := range tc.headers {
				callback.Header.Add("Accept-Language", h)
			}
			page := e.do(callback)
			e.expect(page, 200, nil)
			if !strings.Contains(page.Body.String(), `lang="ja"`) {
				t.Fatal("signup page is not in Japanese")
			}
			r := signupFormRequest(t, e.url, page.Result().Cookies(), page.Body.String(), "alice")
			r.AddCookie(&http.Cookie{Name: "kioku_lang", Value: "ja"})
			for _, h := range tc.headers {
				r.Header.Add("Accept-Language", h)
			}
			w := e.do(r)
			e.expect(w, 303, nil)
			token := signupCookies(t, w, true)
			var listed []map[string]any
			e.expect(e.call("GET", "/api/projects", token, nil), 200, &listed)
			if len(listed) != 1 || listed[0]["general"] != true || listed[0]["wiki_language"] != tc.want {
				t.Fatal(listed)
			}
			var views map[string][]any
			e.expect(e.call("GET", "/api/projects/alice/general/views", token, nil), 200, &views)
			if len(views["views"]) != 1 {
				t.Fatalf("General has a regular View: %v", views)
			}
		})
	}
}

type projectLanguageWriteHook struct {
	catalog
	before func(context.Context) error
}

func (h projectLanguageWriteHook) Write(ctx context.Context, fn func(*store.Queries) error) error {
	if err := h.before(ctx); err != nil {
		return err
	}
	return h.catalog.Write(ctx, fn)
}

func TestProjectLanguagePatchUsesOwnerScopeAndSameOrigin_RechecksAfterResolution(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		code          int
		change        func(*store.Queries, store.ProjectRow, store.SessionRow) error
	}{
		{"revoked", "session changed; sign in again", 401, func(q *store.Queries, _ store.ProjectRow, s store.SessionRow) error {
			return q.DeleteSession(s.ID)
		}},
		{"demoted", l10n.ProjectOwnerRequired, 403, func(q *store.Queries, p store.ProjectRow, s store.SessionRow) error {
			return q.PutProjectMember(p.ID, s.UserID, "member")
		}},
		{"deleted", "project not found", 404, func(q *store.Queries, p store.ProjectRow, _ store.SessionRow) error {
			return q.DeleteProject(p.ID)
		}},
		{"marked deleting", "project deletion is in progress", 409, func(q *store.Queries, p store.ProjectRow, _ store.SessionRow) error {
			p.Deleting = true
			return q.PutProject(p)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupWithWorker(t, false)
			token := f.login("owner@example.com")
			var p fixtureProject
			if code := f.request("POST", "/api/projects", token, map[string]string{"name": "docs"}, &p); code != 201 {
				t.Fatal(code)
			}
			called := false
			f.s.Store = projectLanguageWriteHook{f.stateStore, func(ctx context.Context) error {
				called = true
				return f.stateStore.Write(ctx, func(q *store.Queries) error {
					row, err := q.Project(p.ID)
					if err != nil {
						return err
					}
					session, err := q.Session(auth.Hash(token))
					if err != nil {
						return err
					}
					return tc.change(q, row, session)
				})
			}}
			path := "/api/projects/" + p.Namespace
			languageRequest(f, "PATCH", path, token, "", "", `{"wiki_language":"ja"}`, tc.code, tc.message)
			if !called {
				t.Fatal("request did not reach the write boundary")
			}
			fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
				audits, err := q.ProjectAudit(p.ID)
				if len(audits) != 0 {
					t.Fatal(audits)
				}
				return err
			}))
		})
	}
}

func TestProjectLanguageUpdateNormalizesAndDoesNotQueueOrPublish_ConcurrentSaves(t *testing.T) {
	f := setupWithWorker(t, false)
	token := f.login("owner@example.com")
	var p fixtureProject
	if code := f.request("POST", "/api/projects", token, map[string]string{"name": "docs"}, &p); code != 201 {
		t.Fatal(code)
	}
	type delayWrite struct{}
	waiting, release := make(chan struct{}), make(chan struct{})
	f.s.Store = projectLanguageWriteHook{f.stateStore, func(ctx context.Context) error {
		if ctx.Value(delayWrite{}) != nil {
			close(waiting)
			<-release
		}
		return nil
	}}
	path := "/api/projects/" + p.Namespace
	r := httptest.NewRequestWithContext(context.WithValue(t.Context(), delayWrite{}, true), "PATCH", f.url+path, strings.NewReader(`{"wiki_language":"ja"}`))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Kioku-Client-Version", "dev")
	first := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.s.Handler().ServeHTTP(first, r)
	}()
	select {
	case <-waiting:
	case <-done:
		t.Fatalf("request never reached the write boundary: %d %s", first.Code, first.Body)
	}
	func() {
		defer close(release)
		languageRequest(f, "PATCH", path, token, "", "", `{"wiki_language":"fr-CA"}`, 200, "")
	}()
	<-done
	if first.Code != 200 {
		t.Fatalf("delayed request: %d %s", first.Code, first.Body)
	}
	languageRequest(f, "PATCH", path, token, "", "", `{"wiki_language":"ja"}`, 204, "")
}
