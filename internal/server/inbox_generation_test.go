package server

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/blob"
	"github.com/mash/kioku/internal/store"
)

type unavailableWikiRead struct{ blob.Store }

func (b unavailableWikiRead) Get(context.Context, blob.Key) ([]byte, error) {
	return nil, errors.New("storage unavailable")
}

// E1: missing immutable bodies are failures, including incomplete publication.
func TestGenerationWikiRejectsMissingImmutableFiles(t *testing.T) {
	t.Parallel()
	f, _, p, _ := managedFixture(t)
	rev := wikiTree{Files: map[string]store.WikiFileRow{"wiki/source-missing.md": {ProjectID: p.ID, Path: "wiki/source-missing.md", Hash: strings.Repeat("a", 64)}}}
	if _, err := f.s.generationWiki(t.Context(), rev); err == nil {
		t.Fatal("missing body ignored")
	}
	f.s.Blobs = unavailableWikiRead{f.s.Blobs}
	f.s.storage.objects = f.s.Blobs
	if _, err := f.s.generationWiki(t.Context(), rev); err == nil {
		t.Fatal("storage failure ignored")
	}
}

func generationTick(t *testing.T, f *fixture, now time.Time) {
	t.Helper()
	if err := f.s.scheduleGenerations(now); err != nil {
		t.Fatal(err)
	}
}

func TestIdleTickUsesSQLAndPreservesDeadlines(t *testing.T) {
	t.Parallel()
	f, _, p, _ := managedFixture(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	for _, tc := range []struct {
		name     string
		deadline time.Time
		deleting bool
	}{
		{"no deadline", time.Time{}, false},
		{"future deadline", now.Add(time.Hour), false},
		{"deleting", now.Add(-time.Hour), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := f.stateStore.Write(context.Background(), func(st *store.Queries) error {
				p := fixtureProjectsGet(t, st, p.ID)
				p.NextGenerateAt = tc.deadline
				p.Deleting = tc.deleting
				fixtureProjectsPut(t, st, p.ID, p)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				generationTick(t, f, now)
			}
			if len(f.s.wake) != 0 {
				t.Fatal("idle tick woke worker")
			}
			if got := fixtureProjectsGet(t, f, p.ID).NextGenerateAt; !got.Equal(tc.deadline) {
				t.Fatal("idle tick changed deadline")
			}
		})
	}
}
