package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mash/kioku/internal/model"
)

func TestStatusReadsInboxFromProjectListing(t *testing.T) {
	for _, count := range []int{0, 2} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			requests := 0
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				if r.Method != "GET" || r.URL.Path != "/api/projects" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
					return
				}
				_ = json.NewEncoder(w).Encode([]model.ProjectEntry{
					{Project: model.Project{ID: "other"}, InboxCount: 1},
					{Project: model.Project{Namespace: "org/selected", Revision: "current", AnalysisPending: true, SourceRevision: 3}, InboxCount: count},
				})
			}))
			defer ts.Close()
			var out bytes.Buffer
			a := &App{Dir: t.TempDir(), Config: Config{Server: ts.URL, Namespace: "org/selected"}, Client: ts.Client(), Out: &out, Err: io.Discard, ctx: context.Background()}
			if err := os.MkdirAll(a.metadataDir(), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(a.metadataDir(), "manifest.json"), []byte("invalid old manifest"), 0400); err != nil {
				t.Fatal(err)
			}
			if err := a.status(); err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(out.Bytes(), &fields); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"local_revision", "local_sync_incomplete", "inbox", "generate_interval_seconds"} {
				if _, ok := fields[key]; ok {
					t.Fatalf("obsolete status field %s", key)
				}
			}
			var result struct {
				InboxCount int `json:"inbox_count"`

				Revision string `json:"remote_revision"`
			}
			if err := json.Unmarshal(out.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if requests != 1 || result.InboxCount != count || fields["analysis_pending"] != true || fields["source_revision"] != float64(3) || result.Revision != "current" {
				t.Fatal(requests, out.String())
			}
		})
	}
}
