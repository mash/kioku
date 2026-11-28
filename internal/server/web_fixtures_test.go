package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/blob"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

var webFixtureTime = time.Date(2026, 11, 28, 9, 22, 0, 0, time.UTC)

func publishWebWiki(t *testing.T, db *store.Database, objects blob.Store, projectID string, files map[string]string) map[string]blob.Key {
	t.Helper()
	revision := fixtureRevision{
		ID: "web-" + projectID, ProjectID: projectID, Created: webFixtureTime,
		Files: make(map[string]blob.Key, len(files)), FileBytes: make(map[string]int64, len(files)),
	}
	for name, body := range files {
		key := model.WikiContentKey(projectID, model.HashContent([]byte(body)))
		if err := objects.Put(t.Context(), key, []byte(body)); err != nil {
			t.Fatal(err)
		}
		revision.Files[name] = key
		revision.FileBytes[name] = int64(len(body))
		revision.StoredBytes += int64(len(body))
	}
	if err := db.Write(t.Context(), func(q *store.Queries) error {
		project := fixtureProjectsGet(t, q, projectID)
		project.Revision = revision.ID
		project.WikiUpdatedAt = revision.Created
		fixtureProjectsPut(t, q, project.ID, project)
		fixtureRevisionsPut(t, q, revision.ID, revision)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return revision.Files
}

func webProjectFixture(t *testing.T) (f *fixture, owner, reader string, p fixtureProject) {
	t.Helper()
	f = setupWithWorker(t, false)
	owner = f.login("owner@example.com")
	reader = f.login("reader@example.com")
	createTestOrg(t, f, owner, "acme")
	if code := f.request(http.MethodPost, "/api/projects", owner, map[string]string{"name": "acme/platform"}, &p); code != http.StatusCreated {
		t.Fatal(code)
	}
	if err := f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		project := fixtureProjectsGet(t, q, p.ID)
		project.Name = "Platform notes"
		project.Members[fixtureSessionsGet(t, q, auth.Hash(reader)).UserID] = "member"
		fixtureProjectsPut(t, q, p.ID, project)
		p = project
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return
}

func TestWebWikiBehaviorBaseline(t *testing.T) {
	t.Parallel()
	f, owner, reader, p := webProjectFixture(t)
	path := "/" + p.Namespace
	if out := browserPage(t, f, path, owner); out.Code != http.StatusOK {
		t.Fatal(out.Code, out.Body)
	}
	keys := publishWebWiki(t, f.stateStore, f.s.Blobs, p.ID, map[string]string{
		"wiki/index.md":    "# Wiki heading\n\n[Overview](overview.md)",
		"wiki/overview.md": "# Overview heading",
		"wiki/empty.md":    "",
	})
	for _, token := range []string{owner, reader} {
		out := browserPage(t, f, path, token)
		body := out.Body.String()
		if out.Code != http.StatusOK || out.Header().Get("Referrer-Policy") != "same-origin" {
			t.Fatal(out.Code, out.Header())
		}
		for _, want := range []string{"<title>Platform notes · kioku</title>", "<h1>Wiki heading</h1>", "Overview</a>", path + "/views/wiki"} {
			if !strings.Contains(body, want) {
				t.Errorf("project missing %q", want)
			}
		}
		if strings.Contains(body, `aria-label="View を追加"`) != (token == owner) {
			t.Error("view creation does not match project role")
		}
	}
	for _, tc := range []struct {
		file, heading string
		status        int
	}{
		{"wiki/overview.md", "<h1>Overview heading</h1>", http.StatusOK},
		{"wiki/empty.md", "", http.StatusOK},
		{"wiki/missing.md", "", http.StatusNotFound},
		{"../index.md", "", http.StatusNotFound},
	} {
		t.Run(tc.file, func(t *testing.T) {
			out := browserPage(t, f, path+"?file="+tc.file, reader)
			if out.Code != tc.status || !strings.Contains(out.Body.String(), tc.heading) {
				t.Fatal(out.Code, out.Body)
			}
		})
	}
	if err := f.s.Blobs.Delete(t.Context(), keys["wiki/index.md"]); err != nil {
		t.Fatal(err)
	}
	if out := browserPage(t, f, path, owner); out.Code != http.StatusInternalServerError {
		t.Fatal(out.Code, out.Body)
	}
}
