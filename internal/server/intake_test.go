package server

import (
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/blob"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

func putFile(t *testing.T, f *fixture, token, pid, name, body string) model.InboxItem {
	t.Helper()
	url := testSourceURL(name, body)
	id := strings.TrimSuffix(name, ".md")
	text := []byte(testSourceContent(url, body))
	hash := model.HashContent(text)
	unlock, err := f.s.storage.lock(t.Context(), pid)
	fixtureCheck(t, err)
	defer unlock()
	fixtureCheck(t, f.s.Blobs.Put(t.Context(), model.WikiContentKey(pid, hash), text))
	markAnalysisPending(t, f, pid)
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		p, e := q.Project(pid)
		if e != nil {
			return e
		}
		return q.PutWikiFile(store.WikiFileRow{ProjectID: pid, Path: sourcePage(id), Hash: string(hash), Data: store.WikiFileData{Bytes: int64(len(text)), SourceRevision: p.Data.SourceRevision, SourceID: url}})
	}))
	return model.InboxItem{ID: id, ProjectID: pid, SourceURL: url}
}
func markAnalysisPending(t *testing.T, f *fixture, pid string) {
	t.Helper()
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		p, e := q.Project(pid)
		if e != nil {
			return e
		}
		p.Data.SourceRevision++
		due := time.Now().Add(f.s.Config.GenerateDebounce).UnixMilli()
		p.NextGenerateAt = &due
		return q.PutProject(p)
	}))
}
func fixtureSourcePending(t *testing.T, f *fixture, pid, id string) bool {
	var pending bool
	fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
		p, e := q.Project(pid)
		if e != nil {
			return e
		}
		row, e := q.WikiFile(pid, sourcePage(id))
		pending = row.Data.SourceRevision > p.Data.AnalyzedRevision
		return e
	}))
	return pending
}
func fixtureSourceKey(t *testing.T, f *fixture, pid, id string) blob.Key {
	var row store.WikiFileRow
	fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error { var e error; row, e = q.WikiFile(pid, sourcePage(id)); return e }))
	return wikiKey(row)
}
