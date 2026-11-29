package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/blob"
	"github.com/mash/kioku/internal/blob/local"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/runner"
	"github.com/mash/kioku/internal/store"
)

func TestStartupBackfillsProjectsAndFencesOnlyLegacyUnfinishedGenerations_LateOutputAndCleanup(t *testing.T) {
	for _, files := range []bool{false, true} {
		t.Run(fmt.Sprintf("provider-files=%t", files), func(t *testing.T) {
			f := setupWithWorker(t, false)
			ctx := t.Context()
			token := f.login("owner@example.com")
			var p fixtureProject
			if status := f.request("POST", "/api/projects", token, map[string]string{"name": "docs"}, &p); status != 201 {
				t.Fatal(status)
			}
			var job store.JobRow
			outputHash := string(model.HashContent([]byte("unpublished output")))
			now := time.Now()
			deadline := now.Add(time.Hour).UnixMilli()
			fixtureCheck(t, f.stateStore.Write(ctx, func(q *store.Queries) error {
				sess, err := q.Session(auth.Hash(token))
				if err != nil {
					return err
				}
				job = store.JobRow{
					ID: "legacy", Kind: "generate", ProjectID: p.ID, Status: "running", Created: now.UnixMilli(),
					SessionID: store.NullableString("legacy-session"), Phase: store.NullableString("output_received"), OutputHash: &outputHash,
					Data: store.JobData{UserID: sess.UserID, WikiStatus: store.NullableString("running"),
						Run: &store.RunData{PreparedAt: now.UnixMilli(), Deadline: deadline, UsesProviderFiles: files}},
				}
				return q.PutJob(job)
			}))
			objects := f.s.Blobs
			dir := filepath.Dir(objects.(local.Store).Dir)
			input, output := sqlJobKey(job, "input.tar.gz"), sqlJobKey(job, "output-"+outputHash+".tar.gz")
			for _, key := range []blob.Key{input, output} {
				fixtureCheck(t, objects.Put(ctx, key, []byte("unpublished output")))
			}
			key := f.s.Cipher
			credential, err := key.SealJobCredential(auth.JobCredential{JobID: job.ID, Expires: deadline})
			fixtureCheck(t, err)
			restart := func() {
				t.Helper()
				fixtureCheck(t, f.stateStore.Close())
				db, _, err := store.OpenStorage(ctx, dir, objects, func(bool) (*auth.Cipher, error) { return key, nil })
				fixtureCheck(t, err)
				t.Cleanup(func() { _ = db.Close() })
				f.s = New(f.s.Config, db, objects, key)
				f.stateStore = db
			}
			restart()
			languageRequest(f, "PUT", "/api/projects/"+p.Namespace+"/jobs/legacy/agent/output", credential, "", "", "late output", 403, "invalid job credential")
			if _, err := f.s.storage.saveOutput(ctx, job.ID, []byte("late file output"), nil); err != fail(409, "generation job was canceled") {
				t.Fatalf("terminal job storage accepted late output or returned the wrong error: %v", err)
			}
			status := runner.Status{State: runner.StateStopped, Run: sqlAttempt(job).Run, Usage: model.UsageMeasurements{CostCents: new(int64(51))}}
			r := &testRunner{
				inspect: func(context.Context, runner.Attempt) (runner.Status, error) { return status, nil },
				cleanup: func(context.Context, runner.Attempt) error { return errors.New("cleanup interrupted") },
			}
			f.s.SetRunner(r)
			current, err := f.s.loadJob(ctx, job.ID)
			fixtureCheck(t, err)
			if err := f.s.reconcileAgentJob(ctx, current); !errors.Is(err, runner.ErrTemporary) {
				t.Fatalf("expected temporary cleanup failure, got %v", err)
			}
			if n, err := f.s.storage.collectGarbage(ctx, p.ID); err != nil || n != 0 {
				t.Fatalf("GC before cleanup: %d, %v", n, err)
			}
			restart()
			r.cleanup = func(context.Context, runner.Attempt) error { return nil }
			status.Usage.CostCents = new(int64(99))
			f.s.SetRunner(r)
			fixtureCheck(t, f.s.reconcileAgentJobs(ctx))
			current, err = f.s.loadJob(ctx, job.ID)
			fixtureCheck(t, err)
			if current.Status != "failed" || !current.CleanupComplete || current.Data.Run.Usage == nil ||
				current.Data.Run.Usage.CostCents == nil || *current.Data.Run.Usage.CostCents != 51 {
				t.Fatal(current)
			}
			if n, err := f.s.storage.collectGarbage(ctx, p.ID); err != nil || n != 2 {
				t.Fatalf("GC after cleanup: %d, %v", n, err)
			}
			fixtureCheck(t, f.stateStore.Read(ctx, func(q *store.Queries) error {
				row, err := q.Project(p.ID)
				if err == nil && (row.WikiRevision != nil || row.NextGenerateAt != nil) {
					t.Fatalf("migration published or scheduled: %+v", row)
				}
				return err
			}))
		})
	}
}
