package server

import (
	"bytes"
	"testing"

	"github.com/mash/kioku/internal/model"
)

func TestOutputEndpointReportsEachSourceRule(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"wiki/source-a.md", "wiki/source-session-abc.md", "wiki/intent-x.md", "wiki/entity-y.md", "wiki/topic-z.md", "wiki/concept-q.md"} {
		t.Run(path, func(t *testing.T) {
			f, raw, j, _, _ := jobTokenFixture(t)
			setManagedPhase(t, f, j, model.PhasePreparing, "running")
			pages := map[string]string{"wiki/index.md": "# Wiki", path: "---\nsource_url: https://example.com/a\n---\nBody"}
			code, body := agentRequest(t, f, j, raw, "PUT", "output", outputArchive(t, pages))
			if code != 400 || !bytes.Contains(body, []byte("only analysis pages")) {
				t.Fatal(code, string(body))
			}
			if got := storedJob(t, f, j.ID); got.Run.OutputHash != "" {
				t.Fatal("rejected output selected")
			}
		})
	}
}
