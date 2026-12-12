package server

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/internal/wiki"
)

// publishWiki holds the generation gate before the project gate. No SQL
// transaction spans a content upload; every page remains readable on failure.
func (o *storageOperations) publishWiki(ctx context.Context, id string, files map[string]string) (string, error) {
	var initial store.JobRow
	if err := o.db.Read(ctx, func(q *store.Queries) error { var err error; initial, err = q.Job(id); return err }); err != nil {
		return "", err
	}
	unlockGeneration, err := o.lock(ctx, "generate:"+initial.ProjectID)
	if err != nil {
		return "", err
	}
	defer unlockGeneration()
	return o.publishWikiLocked(ctx, initial, files)
}
func (o *storageOperations) publishWikiLocked(ctx context.Context, initial store.JobRow, files map[string]string) (string, error) {
	id := initial.ID
	unlock, err := o.lock(ctx, initial.ProjectID)
	if err != nil {
		return "", err
	}
	defer unlock()
	names := make([]string, 0, len(files))
	for name := range files {
		if !wiki.ValidFile(name) {
			return "", errors.New("invalid generated filename")
		}
		names = append(names, name)
	}
	sort.Strings(names)
	rev := o.id()
	check := func(q *store.Queries) error {
		j, err := o.runningJob(q, id)
		if err != nil {
			return err
		}
		if j.ParentID != nil && j.Kind != "extract" || j.GenerationSnapshot != nil {
			return fail(409, "job no longer accepts Wiki publication")
		}
		return nil
	}
	if err = o.db.Read(ctx, check); err != nil {
		return "", err
	}
	rows := make([]store.WikiFileRow, 0, len(names))
	for _, name := range names {
		body := []byte(files[name])
		hash := string(model.HashContent(body))
		if err = o.objects.Put(ctx, model.WikiContentKey(initial.ProjectID, model.ContentHash(hash)), body); err != nil {
			return "", err
		}
		rows = append(rows, store.WikiFileRow{ProjectID: initial.ProjectID, Path: name, Hash: hash, Data: store.WikiFileData{Bytes: int64(len(body))}})
	}
	err = o.db.Write(ctx, func(q *store.Queries) error {
		if err := check(q); err != nil {
			return err
		}
		j, e := o.runningJob(q, id)
		if e != nil {
			return e
		}
		p, e := q.Project(j.ProjectID)
		if e != nil {
			return e
		}
		current, e := q.ProjectWiki(p.ID)
		if e != nil {
			return e
		}
		extract := j.Kind == "extract"
		if !extract {
			for _, f := range current {
				if wiki.IsSource(f.Path) {
					continue
				}
				if _, ok := files[f.Path]; !ok {
					if e = q.DeleteWikiFile(p.ID, f.Path); e != nil {
						return e
					}
				}
			}
			p.Data.AnalyzedRevision = j.Data.SourceRevision
		}
		prior := make(map[string]store.WikiFileRow, len(current))
		for _, f := range current {
			prior[f.Path] = f
		}
		changed := false
		for _, row := range rows {
			if wiki.IsSource(row.Path) != extract {
				return fail(400, "invalid publication stage")
			}
			if extract {
				origin, err := wiki.ReadOrigin(files[row.Path], j.Data.ViewTask.SessionID)
				if err != nil || origin.Path() != row.Path {
					return fail(400, "invalid source")
				}
				if old, ok := prior[row.Path]; ok {
					if old.Data.SourceID != origin.ID() {
						return fail(409, "source identity changed")
					}
					if origin.Session == "" {
						a, _ := time.Parse(time.RFC3339Nano, old.Data.Fetched)
						b, _ := time.Parse(time.RFC3339Nano, origin.Fetched)
						if !b.After(a) {
							continue
						}
						if old.Data.Updated == origin.Updated {
							old.Data.Fetched = origin.Fetched
							if e = q.PutWikiFile(old); e != nil {
								return e
							}
							continue
						}
					}
					if old.Hash == row.Hash {
						continue
					}
				}
				row.Data.SourceID = origin.ID()
				row.Data.Fetched = origin.Fetched
				row.Data.Updated = origin.Updated
				row.Data.SourceRevision = p.Data.SourceRevision + 1
			}
			if e = q.PutWikiFile(row); e != nil {
				return e
			}
			changed = true
		}
		if changed {
			if extract {
				p.Data.SourceRevision++
			}
			now := o.now().UnixMilli()
			p.WikiRevision = &rev
			p.Data.WikiUpdatedAt = &now
		} else {
			rev = store.ValueString(p.WikiRevision)
		}
		size, e := wikiCapacity(q, p)
		if e != nil {
			return e
		}
		if size > o.config.MaxWikiBytes {
			p.NextGenerateAt = nil
			items, e := q.ProjectInbox(p.ID)
			if e != nil {
				return e
			}
			for _, item := range items {
				if item.Data.SessionID != "" {
					if e = q.DeleteInbox(item.ID); e != nil {
						return e
					}
				}
			}
		} else if extract {
			items, e := q.RunInbox(p.ID, id)
			if e != nil {
				return e
			}
			for _, item := range items {
				if e = q.DeleteInbox(item.ID); e != nil {
					return e
				}
			}
		}
		if e = q.PutProject(p); e != nil {
			return e
		}
		j.Phase = store.NullableString("finalizing")
		j.Status = "completed"
		j.Data.Revision = p.WikiRevision
		j.Data.Unchanged = !changed
		if !extract {
			if e = beginSQLViews(q, &j, p, j.Data.Run.BudgetCents); e != nil {
				return e
			}
		}
		return q.PutJob(j)
	})
	return rev, err
}
func (o *storageOperations) publishView(ctx context.Context, id string, bundle *viewBundle) error {
	archive, err := bundle.Archive()
	if err != nil {
		return err
	}
	var initial store.JobRow
	if err = o.db.Read(ctx, func(q *store.Queries) error { var e error; initial, e = q.Job(id); return e }); err != nil {
		return err
	}
	unlock, err := o.lock(ctx, initial.ProjectID)
	if err != nil {
		return err
	}
	defer unlock()
	var j store.JobRow
	check := func(q *store.Queries) error {
		var e error
		j, e = o.runningJob(q, id)
		if e != nil {
			return e
		}
		if j.Data.ViewTask == nil {
			return fail(409, "not a View generation job")
		}
		return nil
	}
	if err = o.db.Read(ctx, check); err != nil {
		return err
	}
	hash := string(model.HashContent(archive))
	if err = o.objects.Put(ctx, model.ViewContentKey(j.ProjectID, j.Data.ViewTask.ViewID, model.ContentHash(hash)), archive); err != nil {
		return err
	}
	return o.db.Write(ctx, func(q *store.Queries) error {
		if e := check(q); e != nil {
			return e
		}
		p, e := q.Project(j.ProjectID)
		if e != nil {
			return e
		}
		v, e := q.View(p.ID, j.Data.ViewTask.ViewID)
		if e != nil {
			return e
		}
		now := o.now().UnixMilli()
		v.BundleHash = &hash
		v.Data.Status = store.NullableString("completed")
		v.Data.Error = nil
		v.Data.JobID = j.ParentID
		parent, e := q.Job(*j.ParentID)
		if e != nil {
			return e
		}
		v.Data.WikiSnapshotID = parent.GenerationSnapshot
		v.Data.GeneratedAt = &now
		if e = q.PutView(v); e != nil {
			return e
		}
		j.Status = "completed"
		j.Data.Error = nil
		return q.PutJob(j)
	})
}
