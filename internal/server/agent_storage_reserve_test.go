package server

import (
	"strings"
	"testing"
)

func TestManagedAcceptedLargeOutputCanPublish(t *testing.T) {
	t.Parallel()
	f, token, p, ma := managedFixture(t)
	f.s.Config.MaxWikiBytes = 1 << 20
	putFile(t, f, token, p.ID, "source.md", "Source body")
	j := startManaged(t, f, token, p.ID, false)
	pages := map[string]string{"wiki/index.md": "# Large wiki"}
	pages["wiki/analysis-large.md"] = strings.Repeat("a", (1<<20)+100)
	ma.SetOutput(j.Run.Ref.ID, outputArchive(t, pages))
	ma.SetStatus(j.Run.Ref.ID, "idle", "end_turn", 123)
	j = reconcileManaged(t, f, j)
	if j.Status != "completed" {
		t.Fatalf("accepted output could not publish: %s: %s", j.Status, j.Error)
	}
	if code := postDelta(t, f, token, p.ID, "big", "", "a", "text"); code != 413 {
		t.Fatal("quota", code)
	}
}
