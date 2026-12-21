package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/model"
)

func TestWritesReturnWithoutPollingAndOnlyGenerationWaits(t *testing.T) {
	polls, snapshots, writes := 0, 0, 0
	jobKind := "generate"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/projects":
			_ = json.NewEncoder(w).Encode([]model.ProjectEntry{})
		case strings.Contains(r.URL.Path, "/snapshot"):
			if r.URL.Query().Get("manifest") == "1" {
				snapshots++
				_ = json.NewEncoder(w).Encode(model.SyncManifest{Revision: "revision", Files: map[string]model.SyncFile{"wiki/index.md": {Hash: auth.Hash("# Completed"), Bytes: 11}}})
			} else {
				_ = json.NewEncoder(w).Encode(model.SnapshotFile{Body: "# Completed", Hash: auth.Hash("# Completed")})
			}
		case r.Method == "GET" && strings.Contains(r.URL.Path, "/jobs/"):
			polls++
			job := model.Job{ID: "job", Kind: jobKind, Status: "completed", WikiStatus: "completed", Revision: "revision"}
			if polls == 1 {
				job.Status = "running"
				job.Views = []model.ViewJobResult{{Slug: "project-map", Status: "running"}}
			} else {
				job.Views = []model.ViewJobResult{{Slug: "project-map", Status: "failed", Error: "index.html: invalid element"}}
			}
			_ = json.NewEncoder(w).Encode(job)
		default:
			writes++
			jobKind = "generate"

			w.WriteHeader(202)
			_ = json.NewEncoder(w).Encode(model.Job{ID: "job", Kind: jobKind, Status: "queued"})
		}
	}))
	defer server.Close()
	var out, stderr bytes.Buffer
	a := &App{Dir: t.TempDir(), AuthDir: filepath.Join(t.TempDir(), "kioku", "auth"), Config: Config{Server: server.URL, Namespace: "acme/platform"}, Client: server.Client(), Out: &out, Err: &stderr, ctx: context.Background()}
	if err := a.generate(nil); err != nil {
		t.Fatal(err)
	}
	var job model.Job
	if err := json.Unmarshal(out.Bytes(), &job); err != nil || job.ID != "job" || job.Status != "queued" || polls != 0 || snapshots != 0 || writes != 1 {
		t.Fatal(out.String(), err)
	}
	if err := a.generate([]string{"--wait"}); err != nil {
		t.Fatal(err)
	}
	if polls != 2 || snapshots != 1 {
		t.Fatal("generate --wait did not pull", polls, snapshots)
	}
	if !strings.Contains(out.String(), "View project-map: failed (index.html: invalid element)") {
		t.Fatal("missing final View error", out.String())
	}
	body, err := os.ReadFile(filepath.Join(a.localDir(), "wiki", "index.md"))
	if err != nil || string(body) != "# Completed" {
		t.Fatal("completed snapshot not pulled", err)
	}
	if err := a.job([]string{"wait", "job"}); err != nil {
		t.Fatal(err)
	}
	if polls != 3 || snapshots != 2 {
		t.Fatal("job wait did not pull completed job", polls, snapshots)
	}
	if err := a.job([]string{"retry", "--wait", "job"}); err == nil {
		t.Fatal("removed retry command was accepted")
	}
	if polls != 3 || snapshots != 2 || writes != 2 {
		t.Fatal("removed retry command made a request", polls, snapshots, writes)
	}
	if err := a.waitGeneration(model.Job{ID: "job", Kind: "generate", Status: "failed", Error: "generation failed"}, ""); err == nil ||
		!strings.Contains(err.Error(), "the original kioku generate command with --wait") {
		t.Fatal("missing regeneration advice", err)
	}
}

func TestWaitingForUnchangedEmptyProjectDoesNotPull(t *testing.T) {
	var out bytes.Buffer
	a := &App{Dir: t.TempDir(), AuthDir: filepath.Join(t.TempDir(), "kioku", "auth"), Config: Config{Namespace: "acme/platform"}, Out: &out, ctx: context.Background()}
	if err := a.waitGeneration(model.Job{ID: "job", Kind: "generate", Status: "completed", Unchanged: true}, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No waiting inbox items") {
		t.Fatal("missing unchanged result", out.String())
	}
	out.Reset()
	job := model.Job{ID: "job", Kind: "generate", Status: "completed", Unchanged: true, Revision: "partial", WikiStatus: "unavailable", Views: []model.ViewJobResult{{Slug: "project-map", Status: "skipped"}}}
	if err := a.waitGeneration(job, ""); err != nil {
		t.Fatal(err)
	}
	var result model.Job
	_, line, _ := strings.Cut(out.String(), "\n")
	if err := json.Unmarshal([]byte(line), &result); err != nil || result.WikiStatus != "unavailable" || len(result.Views) != 1 {
		t.Fatalf("unavailable Wiki wait should return its job: %s", out.String())
	}
}

func TestSessionJobWaitRecordsPull(t *testing.T) {
	sessionTestEnv(t)
	a, _, _, status := syncFixture(t)
	job := model.Job{ID: "job", Kind: "generate", Status: "completed", Revision: "revision"}
	if err := a.waitGeneration(job, ""); err != nil {
		t.Fatal(err)
	}
	if s := mustSession(t); s.LastPullResult != sessionPullSuccess || s.Path != a.Dir || s.Namespace != a.Config.Namespace {
		t.Fatal(s)
	}
	*status = 403
	if err := a.waitGeneration(job, ""); err == nil {
		t.Fatal("expected pull failure")
	}
	if s := mustSession(t); s.LastPullResult != sessionPullFailure {
		t.Fatal(s)
	}
}

func TestWaitExtractionFailure(t *testing.T) {
	sessionTestEnv(t)
	a, _, _, _ := syncFixture(t)
	for _, revision := range []string{"", "old"} {
		out := a.Out.(*bytes.Buffer)
		out.Reset()
		j := model.Job{ID: "job", Status: "completed", Unchanged: true, Revision: revision, ExtractionFailures: 1, ExtractionErrors: []model.ExtractionFailure{{Reason: "invalid source_url", Attempts: 3, Quarantined: true}}}
		if err := a.waitGeneration(j, ""); err == nil || !strings.Contains(err.Error(), "generate --wait") {
			t.Fatal(err)
		}
		for _, want := range []string{"not applied", "invalid source_url", "quarantined", "none scheduled"} {
			if !strings.Contains(out.String(), want) {
				t.Fatal(out)
			}
		}
		if strings.Contains(out.String(), "Local Wiki sync:") != (revision != "") {
			t.Fatal(out)
		}
	}
}
