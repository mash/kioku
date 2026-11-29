package store

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/blob"
	"github.com/mash/kioku/internal/l10n"
	"github.com/mash/kioku/internal/model"
)

func TestStartupBackfillsProjectsAndFencesOnlyLegacyUnfinishedGenerations(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	objects := &startupObjects{migrationObjects: migrationObjects{values: map[blob.Key][]byte{}}}
	key, err := auth.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	loader := func(bool) (*auth.Cipher, error) { return key, nil }
	reopen := func() *Database {
		t.Helper()
		db, _, err := OpenStorage(ctx, dir, objects, loader)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	closeDB := func(db *Database) {
		t.Helper()
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	oldRefs := func(id, hash string) ViewRow {
		return ViewRow{ProjectID: "old", ID: id, Slug: id, BundleHash: NullableString(string(model.HashContent([]byte(hash)))),
			Data: ViewData{Title: &id, Prompt: NullableString("write a View"), Status: NullableString("completed"), JobID: NullableString("last-" + id), WikiSnapshotID: NullableString("last-wiki"), GeneratedAt: new(int64(11))}}
	}
	activeView, publishedView, waitingView := oldRefs("active", "prior-view"), oldRefs("published", "published-view"), oldRefs("waiting", "waiting-view")
	activeView.Data.Status = NullableString("running")
	run := &RunData{PreparedAt: 1, Deadline: 2000}
	job := func(id, kind, project, status, wiki string) JobRow {
		return JobRow{ID: id, Kind: kind, ProjectID: project, Status: status, Data: JobData{WikiStatus: NullableString(wiki), Views: []ViewResultData{}}}
	}
	pre := job("pre", "generate", "old", "running", "running")
	pre.Phase, pre.SessionID, pre.OutputHash, pre.Data.Run = NullableString("output_received"), NullableString("old-session"), NullableString(string(model.HashContent([]byte("unpublished")))), run
	queued := job("queued", "generate", "old", "queued", "pending")
	post := job("post", "generate", "old", "running", "completed")
	post.Data.Unchanged = true
	post.Data.Revision = NullableString("last-wiki")
	unavailable := job("unavailable", "generate", "empty", "running", "unavailable")
	unavailable.GenerationSnapshot = new("")
	unavailable.Data.ViewGeneration = &GenerationData{}
	attach := func(parent *JobRow, view string) {
		parent.GenerationSnapshot = NullableString("last-wiki")
		parent.Data.ViewGeneration = &GenerationData{Remaining: 100}
		parent.Data.Views = []ViewResultData{{ViewID: view, Slug: view, Status: "running"}, {ViewID: "waiting", Slug: "waiting", Status: "pending"}}
	}
	attach(&post, "active")
	postDone := job("post-done", "generate", "old", "running", "completed")
	attach(&postDone, "published")
	child := job("child", "view", "old", "running", "")
	child.ParentID, child.Data.ViewTask, child.Data.Run, child.Phase = &post.ID, &ViewTaskData{ViewID: "active"}, run, NullableString("preparing")
	childDone := job("child-done", "view", "old", "completed", "")
	childDone.ParentID, childDone.Data.ViewTask = &postDone.ID, &ViewTaskData{ViewID: "published"}
	tagged := job("tagged", "generate", "keep", "queued", "pending")
	tagged.Data.WikiLanguage = "en-GB"
	done := job("done", "generate", "old", "completed", "completed")
	deleting := job("delete", "delete", "old", "queued", "")
	deleting.Created = 99
	db := reopen()
	err = db.Write(ctx, func(q *Queries) error {
		for _, p := range []ProjectRow{
			{ID: "old", OrgID: "org", Slug: "old", WikiRevision: NullableString("last-wiki"), NextGenerateAt: new(int64(88)), Data: ProjectData{Name: "old", WikiUpdatedAt: new(int64(33))}},
			{ID: "keep", OrgID: "org", Slug: "keep", Data: ProjectData{Name: "keep", WikiLanguage: "en-GB"}},
			{ID: "empty", OrgID: "org", Slug: "empty", Data: ProjectData{Name: "empty"}},
		} {
			if err := q.PutProject(p); err != nil {
				return err
			}
		}
		if _, err := q.exec("UPDATE projects SET data=json_remove(data,'$.wiki_language') WHERE id<>'keep'"); err != nil {
			return err
		}
		for _, v := range []ViewRow{activeView, publishedView, waitingView} {
			if err := q.PutView(v); err != nil {
				return err
			}
		}
		if err := q.PutWikiFile(WikiFileRow{ProjectID: "old", Path: "wiki/index.md", Hash: string(model.HashContent([]byte("prior-body")))}); err != nil {
			return err
		}
		for _, j := range []JobRow{pre, queued, post, postDone, unavailable, child, childDone, tagged, done, deleting} {
			if err := q.PutJob(j); err != nil {
				return err
			}
		}
		for _, item := range []InboxRow{
			{ID: "old-put", ProjectID: "old", SourceURL: "https://example.com/removed", RunID: &pre.ID},
			{ID: "new-remove", ProjectID: "old", SourceURL: "https://example.com/removed", Remove: true},
			{ID: "old-remove", ProjectID: "old", SourceURL: "https://example.com/put", Remove: true, RunID: &pre.ID},
			{ID: "new-put", ProjectID: "old", SourceURL: "https://example.com/put"},
			{ID: "released", ProjectID: "old", SourceURL: "https://example.com/released", RunID: &pre.ID},
		} {
			if err := q.PutInbox(item); err != nil {
				return err
			}
		}
		_, err := q.exec("CREATE TEMP TRIGGER interrupt_language_migration BEFORE UPDATE ON jobs WHEN new.id='queued' BEGIN SELECT RAISE(ABORT,'interrupted'); END")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateWikiLanguage(ctx, db); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("expected interrupted migration, got %v", err)
	}
	err = db.Write(ctx, func(q *Queries) error {
		var missing bool
		if err := q.row("SELECT json_type(data,'$.wiki_language') IS NULL FROM projects WHERE id='old'").Scan(&missing); err != nil {
			return err
		}
		got, err := q.Job("pre")
		if err != nil {
			return err
		}
		if !missing || got.Status != "running" {
			t.Fatal("migration was not atomic")
		}
		_, err = q.exec("DROP TRIGGER interrupt_language_migration")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	closeDB(db)

	for range 2 {
		db = reopen()
		err = db.Read(ctx, func(q *Queries) error {
			for id, want := range map[string]string{"old": "ja", "keep": "en-GB", "empty": "ja"} {
				p, err := q.Project(id)
				if err != nil {
					return err
				}
				if p.Data.WikiLanguage != want {
					t.Errorf("%s language = %q, want %q", id, p.Data.WikiLanguage, want)
				}
				if id == "old" && (ValueString(p.WikiRevision) != "last-wiki" || !reflect.DeepEqual(p.NextGenerateAt, new(int64(88))) || !reflect.DeepEqual(p.Data.WikiUpdatedAt, new(int64(33)))) {
					t.Fatal(p)
				}
				if id == "empty" && (p.NextGenerateAt != nil || p.WikiRevision != nil) {
					t.Fatal(p)
				}
			}
			for _, want := range []JobRow{tagged, done, deleting} {
				got, err := q.Job(want.ID)
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("unexpected change to %s: %+v", want.ID, got)
				}
			}
			for _, initial := range []JobRow{pre, queued, post, postDone, unavailable, child, childDone} {
				got, err := q.Job(initial.ID)
				if err != nil {
					return err
				}
				state, wiki, reason := "failed", ValueString(initial.Data.WikiStatus), l10n.GenerationLocaleMissing
				switch initial.ID {
				case pre.ID, queued.ID:
					wiki = "failed"
				case childDone.ID:
					state, reason = "completed", ""
				}
				if got.Status != state || ValueString(got.Data.WikiStatus) != wiki || ValueString(got.Data.Error) != reason ||
					got.GenerationSnapshot != nil || got.Data.ViewGeneration != nil || got.ParentID != nil || got.Data.ViewTask != nil ||
					!reflect.DeepEqual(got.Data.Run, initial.Data.Run) || !reflect.DeepEqual(got.Phase, initial.Phase) ||
					!reflect.DeepEqual(got.SessionID, initial.SessionID) || !reflect.DeepEqual(got.OutputHash, initial.OutputHash) ||
					!reflect.DeepEqual(got.Data.Revision, initial.Data.Revision) || got.Data.Unchanged != initial.Data.Unchanged {
					t.Fatalf("wrong migration for %s: %+v", initial.ID, got)
				}
				if initial.ID == post.ID || initial.ID == postDone.ID {
					first := "failed"
					if initial.ID == postDone.ID {
						first = "completed"
					}
					if len(got.Data.Views) != 2 || got.Data.Views[0].Status != first || got.Data.Views[1].Status != "skipped" {
						t.Fatal(got.Data.Views)
					}
				}
			}
			update := activeView
			update.Data.Status, update.Data.Error = NullableString("failed"), NullableString(l10n.GenerationLocaleMissing)
			for _, want := range []ViewRow{update, publishedView, waitingView} {
				got, err := q.View("old", want.ID)
				if err != nil {
					return err
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("wrong View: %+v, want %+v", got, want)
				}
			}
			f, err := q.WikiFile("old", "wiki/index.md")
			if err != nil {
				return err
			}
			if f.Hash != string(model.HashContent([]byte("prior-body"))) {
				t.Fatal(f)
			}
			items, err := q.AvailableInbox("old", false)
			if err != nil {
				return err
			}
			if len(items) != 3 || items[0].ID != "new-put" || items[0].Remove || items[1].ID != "new-remove" || !items[1].Remove || items[2].ID != "released" {
				t.Fatal(items)
			}
			reconcile, err := q.ReconcileJobs()
			if err != nil {
				return err
			}
			if len(reconcile) != 2 || reconcile[0].ID != child.ID || reconcile[1].ID != pre.ID {
				t.Fatal(reconcile)
			}
			next, err := q.NextQueued(4)
			if err != nil {
				return err
			}
			if next.ID != tagged.ID {
				t.Fatal(next)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		closeDB(db)
	}
	if objects.puts != 0 || objects.deletes != 0 {
		t.Fatal("migration touched object storage")
	}
}
