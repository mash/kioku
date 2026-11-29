package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/runner"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/prompts"
)

func postLocalizedGeneration(t *testing.T, f *fixture, token string, p fixtureProject, body any) model.Job {
	t.Helper()
	var j model.Job
	if code := f.request("POST", "/api/projects/"+p.Namespace+"/generate", token, body, &j); code != http.StatusAccepted || j.Status != "queued" || j.Kind != "generate" {
		t.Fatalf("queue: %d %+v", code, j)
	}
	return j
}

func setGenerationLanguage(t *testing.T, f *fixture, token string, p fixtureProject, tag string) {
	t.Helper()
	if code := f.request("PATCH", "/api/projects/"+p.Namespace, token, map[string]string{"wiki_language": tag}, nil); code != http.StatusOK {
		t.Fatalf("set language: %d", code)
	}
}

func generationRow(t *testing.T, f *fixture, id string) store.JobRow {
	t.Helper()
	j, err := f.s.loadJob(t.Context(), id)
	fixtureCheck(t, err)
	return j
}

func startLocalizedGeneration(t *testing.T, f *fixture, id string) {
	t.Helper()
	fixtureCheck(t, f.s.startAgentJob(t.Context(), generationRow(t, f, id)))
}

type languageTestRun struct {
	spec   runner.RunSpec
	output []byte
	status runner.Status
}

type languageTestFiles struct {
	*testRunner
	runs map[string]*languageTestRun
}

func (*languageTestFiles) FilePaths() (string, string) {
	return "/files/input.tar.gz", "/files/output.tar.gz"
}

func (r *languageTestFiles) CollectOutput(_ context.Context, a runner.Attempt, _ runner.Status, _ int64) ([]byte, error) {
	return r.runs[a.Key.JobID].output, nil
}

func useLanguageTestRunner(f *fixture, files bool) map[string]*languageTestRun {
	runs := map[string]*languageTestRun{}
	r := &testRunner{
		start: func(_ context.Context, spec runner.RunSpec) (runner.RunRef, error) {
			ref := runner.RunRef{ID: spec.Key.JobID, UsesProviderFiles: files, UploadStarted: files}
			runs[spec.Key.JobID] = &languageTestRun{spec: spec, status: runner.Status{State: runner.StateRunning, Run: ref}}
			return ref, nil
		},
		inspect: func(_ context.Context, attempt runner.Attempt) (runner.Status, error) {
			return runs[attempt.Key.JobID].status, nil
		},
		stop: func(_ context.Context, attempt runner.Attempt) error {
			run := runs[attempt.Key.JobID]
			run.status.State = runner.StateStopped
			return nil
		},
		cleanup: func(context.Context, runner.Attempt) error { return nil },
	}
	if files {
		f.s.SetRunner(&languageTestFiles{r, runs})
	} else {
		f.s.SetRunner(r)
	}
	return runs
}

func localizedInput(t *testing.T, f *fixture, j store.JobRow, run *languageTestRun, tag string) map[string]string {
	t.Helper()
	if run == nil {
		t.Fatalf("no run for %s", j.ID)
	}
	archive := run.spec.InputArchive
	if run.spec.InputURL != "" {
		var err error
		archive, err = f.s.Blobs.Get(t.Context(), sqlJobKey(j, "input.tar.gz"))
		fixtureCheck(t, err)
	}
	input := readInput(t, archive)
	want := "job: " + j.ID + "\nnamespace: " + strings.TrimPrefix(f.publicPath("/api/projects/"+j.ProjectID), "/api/projects/") + "\nlanguage: " + tag + "\n"
	if run.spec.InputURL != "" {
		want += "input: " + run.spec.InputURL + "\noutput: " + run.spec.OutputURL + "\n"
	}
	if input["JOB.md"] != want {
		t.Fatalf("metadata = %q, want %q", input["JOB.md"], want)
	}
	return input
}

func completeLocalizedRun(t *testing.T, f *fixture, id string, run *languageTestRun, pages map[string]string, cost int64) {
	t.Helper()
	j := generationRow(t, f, id)
	run.output = outputArchive(t, pages)
	if !j.Data.Run.UsesProviderFiles {
		_, _, err := f.s.saveAgentOutput(t.Context(), j, run.output, nil)
		fixtureCheck(t, err)
	}
	run.status.State = runner.StateStopped
	run.status.Usage.CostCents = &cost
	fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), j))
}

func nextLocalizedView(t *testing.T, f *fixture, id string) string {
	t.Helper()
	fixtureCheck(t, f.s.storage.advanceViews(t.Context(), id))
	var child store.JobRow
	fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
		var err error
		child, err = q.GenerationChild(id)
		return err
	}))
	startLocalizedGeneration(t, f, child.ID)
	return child.ID
}

func orderLocalizedViews(t *testing.T, f *fixture, p fixtureProject, slugs ...string) {
	t.Helper()
	for i, slug := range slugs {
		view, err := f.s.viewBySlugLocked(t.Context(), p.ID, slug)
		fixtureCheck(t, err)
		fixtureViewCreated(t, f, p.ID, view.ID, time.Unix(int64(i+1), 0))
	}
}

func TestGenerateAcceptsOnlyBooleanRewriteAndKeepsWaitAndJSONContracts(t *testing.T) {
	t.Parallel()
	f, token, p := orgProject(t)
	path := "/api/projects/" + p.Namespace + "/generate"
	for _, tc := range []struct {
		body    string
		code    int
		rewrite bool
		message string
	}{
		{"", 202, false, ""},
		{`{}`, 202, false, ""},
		{`{"rewrite":false}`, 202, false, ""},
		{`{"rewrite":true,"budget_cents":50}`, 202, true, ""},
		{`{"rewrite":null}`, 400, false, "invalid generation request"},
		{`null`, 400, false, "invalid generation request"},
		{`{"rewrite":"true"}`, 400, false, "invalid generation request"},
		{`{"rewrite":1}`, 400, false, "invalid generation request"},
		{`{"unknown":true}`, 400, false, "invalid generation request"},
		{`{} {}`, 400, false, "unexpected trailing JSON"},
		{`{"budget_cents":49}`, 400, false, "budget is outside the allowed range"},
		{fmt.Sprintf(`{"budget_cents":%d}`, f.s.Config.AgentMaxSessionCents+1), 400, false, "budget is outside the allowed range"},
	} {
		var in any
		if tc.body != "" {
			if tc.message == "unexpected trailing JSON" {
				// Send raw JSON to exercise the second decode.
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.body))
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("Kioku-Client-Version", "dev")
				w := httptest.NewRecorder()
				f.s.Handler().ServeHTTP(w, req)
				if w.Code != tc.code || strings.TrimSpace(w.Body.String()) != `{"error":"unexpected trailing JSON"}` {
					t.Fatalf("trailing JSON: %d %s", w.Code, w.Body)
				}
				continue
			}
			in = json.RawMessage(tc.body)
		}
		before := len(fixtureJobsList(t, f, p.ID))
		var data map[string]any
		if got := f.request("POST", path, token, in, &data); got != tc.code {
			t.Fatalf("%q: %d, want %d: %+v", tc.body, got, tc.code, data)
		}
		after := len(fixtureJobsList(t, f, p.ID))
		if tc.code != 202 {
			if after != before || len(data) != 1 || data["error"] != tc.message {
				t.Fatalf("%q: created job or changed error: %+v", tc.body, data)
			}
			continue
		}
		id, _ := data["id"].(string)
		j := generationRow(t, f, id)
		if after != before+1 || j.Data.Rewrite != tc.rewrite || j.Data.WikiLanguage != "en" || data["kind"] != "generate" || data["status"] != "queued" {
			t.Fatalf("wrong saved job / response: %+v %+v", j.Data, data)
		}
		if _, ok := data["rewrite"]; ok {
			t.Fatal("rewrite leaked to Job JSON")
		}
		if _, ok := data["wiki_language"]; ok {
			t.Fatal("wiki_language leaked to Job JSON")
		}
	}
	f.s.Config.MaxQueued = 5
	postLocalizedGeneration(t, f, token, p, map[string]int64{"budget_cents": f.s.Config.AgentMaxSessionCents})
	var got map[string]string
	if code := f.request("POST", path, token, nil, &got); code != 429 || len(got) != 1 || got["error"] != "project generation queue is full" || len(fixtureJobsList(t, f, p.ID)) != 5 {
		t.Fatalf("queue limit: %d %+v", code, got)
	}
}

func TestEmptyDeltaWithoutPublishedWikiSkipsViews(t *testing.T) {
	t.Parallel()
	f, token, p := orgProject(t)
	runs := useLanguageTestRunner(f, false)
	j := postLocalizedGeneration(t, f, token, p, nil)
	startLocalizedGeneration(t, f, j.ID)
	fixtureCheck(t, f.s.runQueuedJobs(t.Context()))
	got := storedJob(t, f, j.ID)
	if len(runs) != 0 || !got.Unchanged || got.Revision != "" || got.Status != "completed" || got.WikiStatus != "unavailable" || len(got.Views) != 1 || got.Views[0].Status != "skipped" || got.Views[0].Error != "Wiki has not been generated" {
		t.Fatalf("runs=%d job=%+v", len(runs), got)
	}
}

func TestRewriteRunsOnEmptyInboxAndPublishesBeforeViewsForBothRunners(t *testing.T) {
	t.Parallel()
	for _, files := range []bool{false, true} {
		for _, scenario := range []string{"empty-first", "empty-existing", "put-remove"} {
			t.Run(fmt.Sprintf("files=%t/%s", files, scenario), func(t *testing.T) {
				f, token, p := orgProject(t)
				tag := "en-GB"
				setGenerationLanguage(t, f, token, p, tag)
				if scenario != "empty-first" {
					overridePrompts(t, f, "---\nmodel: custom-model\n---\nCustom system: {{.ReadJobInput}} / {{.SubmitJobOutput}}", "Read {{.InputURL}} and write {{.OutputURL}} for {{.JobID}} / {{.Namespace}}", "")
					if code := f.request("PATCH", "/api/projects/"+p.Namespace+"/views/wiki", token, map[string]string{"prompt": "英語ではなく日本語で書いてください。"}, nil); code != 200 {
						t.Fatal(code)
					}
				}
				runs := useLanguageTestRunner(f, files)
				pages := map[string]string{"wiki/index.md": "# Rewritten wiki", "wiki/log.md": "# New entry\n"}
				var oldRevision string
				var inboxCount int
				if scenario != "empty-first" {
					oldItem := putFile(t, f, token, p.ID, "legacy.md", "原資料")
					old := postLocalizedGeneration(t, f, token, p, nil)
					startLocalizedGeneration(t, f, old.ID)
					src := "---\nsource_url: " + oldItem.SourceURL + "\n---\n原資料"
					completeLocalizedRun(t, f, old.ID, runs[old.ID], map[string]string{"wiki/index.md": "# 以前", "wiki/log.md": "# 過去の記録\n", "wiki/source-legacy.md": src}, 50)
					child := nextLocalizedView(t, f, old.ID)
					completeLocalizedRun(t, f, child, runs[child], map[string]string{"index.html": "<h1>Old view</h1>"}, 50)
					fixtureCheck(t, f.s.storage.advanceViews(t.Context(), old.ID))
					oldRevision = storedJob(t, f, old.ID).Revision
					if scenario == "empty-existing" {
						pages["wiki/source-legacy.md"] = src
					} else {
						if code := f.request("POST", "/api/projects/"+p.Namespace+"/put", token, model.PutRequest{SourceURL: oldItem.SourceURL, Remove: true}, nil); code != 202 {
							t.Fatal(code)
						}
						item := putFile(t, f, token, p.ID, "new.md", "新しい原資料")
						pages["wiki/source-new.md"] = "---\nsource_url: " + item.SourceURL + "\n---\n新しい原資料"
						inboxCount = 2
					}
					pages["wiki/log.md"] += "# 過去の記録\n"
				}

				beforeRuns := len(runs)
				beforeHashes := f.s.Config.Prompts.Sources()
				j := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true})
				startLocalizedGeneration(t, f, j.ID)
				row := generationRow(t, f, j.ID)
				run := runs[j.ID]
				input := localizedInput(t, f, row, run, tag)
				if row.Data.WikiLanguage != tag || !row.Data.Rewrite || len(runs) != beforeRuns+1 || storedJob(t, f, j.ID).Revision != "" {
					t.Fatalf("started wrong work: %+v (runs=%d)", row, len(runs))
				}
				actualInbox := 0
				for name := range input {
					if strings.HasPrefix(name, "inbox/") {
						actualInbox++
					}
				}
				if actualInbox != inboxCount {
					t.Fatalf("got %d inbox entries, want %d", actualInbox, inboxCount)
				}
				wantPrompt := "For each source, rewrite the related concept, entity, analysis and overview pages. Group entries in wiki/index.md by page type.\n"
				if scenario != "empty-first" {
					wantPrompt = "英語ではなく日本語で書いてください。"
				}
				if input["WIKI.md"] != wantPrompt {
					t.Fatalf("unexpected WIKI.md: %q", input["WIKI.md"])
				}
				vars := prompts.JobVariables{JobID: j.ID, Namespace: p.Namespace, InputURL: run.spec.InputURL, OutputURL: run.spec.OutputURL}
				base, first := f.s.Config.Prompts.System(), f.s.Config.Prompts.User(vars)
				if files {
					vars.InputURL, vars.OutputURL = (&languageTestFiles{}).FilePaths()
					base, first = f.s.Config.Prompts.FileSystem(), f.s.Config.Prompts.FileUser(vars)
				}
				if !strings.HasPrefix(run.spec.System, base+"\n\n") || run.spec.FirstMessage != first || !slices.Equal(beforeHashes, f.s.Config.Prompts.Sources()) {
					t.Fatal("job instructions changed base, first message, or startup hashes")
				}
				for _, want := range []string{"en-GB (British English)", "even if WIKI.md requests another language", "Rewrite every non-source page", "paths, links, IDs, code and quotations", "Do not translate", "100 entries"} {
					if !strings.Contains(run.spec.System, want) {
						t.Errorf("system missing %q", want)
					}
				}
				completeLocalizedRun(t, f, j.ID, run, pages, 50)
				published := storedJob(t, f, j.ID)
				if published.Unchanged || published.Revision == "" || published.Revision == oldRevision || len(runs) != beforeRuns+1 {
					t.Fatalf("bad Wiki publication order: %+v (runs=%d)", published, len(runs))
				}
				child := nextLocalizedView(t, f, j.ID)
				childInput := localizedInput(t, f, generationRow(t, f, child), runs[child], tag)
				for path, want := range pages {
					if childInput[path] != want {
						t.Fatalf("View did not receive published %s: %q", path, childInput[path])
					}
				}
				if scenario == "put-remove" && childInput["wiki/source-legacy.md"] != "" {
					t.Fatal("View still receives deleted source")
				}
				completeLocalizedRun(t, f, child, runs[child], map[string]string{"index.html": "<h1>View</h1>"}, 50)
				fixtureCheck(t, f.s.storage.advanceViews(t.Context(), j.ID))
				if got := storedJob(t, f, j.ID); got.Status != "completed" || got.Views[0].Status != "completed" {
					t.Fatal(got)
				}
			})
		}
	}
}

func TestViewPassesLanguageOverrideInstructionsAndPublishesForBothRunners(t *testing.T) {
	t.Parallel()
	for _, files := range []bool{false, true} {
		t.Run(fmt.Sprintf("files=%t", files), func(t *testing.T) {
			f, token, p := orgProject(t)
			setGenerationLanguage(t, f, token, p, "en-GB")
			const request = "HTML・概要・データを日本語で書いてください。"
			createTestView(t, f, token, p, "localized", request)
			createTestView(t, f, token, p, "no-lang", "Show notes")
			orderLocalizedViews(t, f, p, "project-map", "localized", "no-lang")
			runs := useLanguageTestRunner(f, files)
			j := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true})
			startLocalizedGeneration(t, f, j.ID)
			completeLocalizedRun(t, f, j.ID, runs[j.ID], map[string]string{"wiki/index.md": "# Wiki"}, 50)
			setGenerationLanguage(t, f, token, p, "fr-CA")
			for _, childSpec := range []struct{ htmlLang, request string }{
				{` lang="not_a_tag"`, ""},
				{` lang="ja"`, request},
				{"", "Show notes"},
			} {
				child := nextLocalizedView(t, f, j.ID)
				row, run := generationRow(t, f, child), runs[child]
				input := localizedInput(t, f, row, run, "en-GB")
				if input["WIKI.md"] != "" || (childSpec.request != "" && input["VIEW.md"] != childSpec.request) {
					t.Fatalf("unexpected View instructions: %q", input["VIEW.md"])
				}
				const suffix = "\n\nDefault output language: en-GB (British English). Use the language in VIEW.md if it specifies one. Apply this to human-readable text in HTML, summary.md and data.json. Do not translate keys or IDs."
				if want := viewRunnerSystem + suffix; run.spec.System != want {
					t.Fatalf("View system = %q, want %q", run.spec.System, want)
				}
				in, out := run.spec.InputURL, run.spec.OutputURL
				if files {
					in, out = (&languageTestFiles{}).FilePaths()
				}
				if run.spec.FirstMessage != viewRunnerMessage(in, out, files) || strings.Contains(run.spec.FirstMessage, "en-GB") {
					t.Fatal("View first message changed")
				}
				completeLocalizedRun(t, f, child, run, map[string]string{"index.html": "<html" + childSpec.htmlLang + "><h1>本文</h1></html>"}, 50)
			}
			fixtureCheck(t, f.s.storage.advanceViews(t.Context(), j.ID))
			for _, view := range storedJob(t, f, j.ID).Views {
				if view.Status != "completed" {
					t.Fatal(view)
				}
			}
		})
	}
}

func TestEmptyDeltaKeepsWikiAndStillRunsViewsWithFrozenTag(t *testing.T) {
	t.Parallel()
	f, token, p := orgProject(t)
	setGenerationLanguage(t, f, token, p, "en-GB")
	runs := useLanguageTestRunner(f, false)
	j := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true})
	startLocalizedGeneration(t, f, j.ID)
	completeLocalizedRun(t, f, j.ID, runs[j.ID], map[string]string{"wiki/index.md": "# Initial publication"}, 50)
	initial := storedJob(t, f, j.ID).Revision
	child := nextLocalizedView(t, f, j.ID)
	completeLocalizedRun(t, f, child, runs[child], map[string]string{"index.html": "<h1>Original map</h1>"}, 50)
	fixtureCheck(t, f.s.storage.advanceViews(t.Context(), j.ID))
	createTestView(t, f, token, p, "second", "Show sources")
	orderLocalizedViews(t, f, p, "project-map", "second")
	delta := postLocalizedGeneration(t, f, token, p, nil)
	setGenerationLanguage(t, f, token, p, "ja")
	startLocalizedGeneration(t, f, delta.ID)
	got := storedJob(t, f, delta.ID)
	if runs[delta.ID] != nil || !got.Unchanged || got.WikiStatus != "completed" || got.Revision != initial || len(got.Views) != 2 {
		t.Fatalf("empty Delta: %+v", got)
	}
	for i, slug := range []string{"project-map", "second"} {
		child := nextLocalizedView(t, f, delta.ID)
		if got := storedJob(t, f, delta.ID); got.Views[i].Slug != slug || got.Views[i].Status != "running" {
			t.Fatal(got.Views)
		}
		input := localizedInput(t, f, generationRow(t, f, child), runs[child], "en-GB")
		if input["wiki/index.md"] != "# Initial publication" {
			t.Fatal(input)
		}
		completeLocalizedRun(t, f, child, runs[child], map[string]string{"index.html": "<h1>New view</h1>"}, 50)
	}
	fixtureCheck(t, f.s.storage.advanceViews(t.Context(), delta.ID))
	if got := storedJob(t, f, delta.ID); got.Status != "completed" || got.Revision != initial || !got.Unchanged {
		t.Fatal(got)
	}
}

func TestWriteAgentRewriteFailureKeepsInboxAndPublishedResults(t *testing.T) {
	t.Parallel()
	f, human, p := orgProject(t)
	runs := useLanguageTestRunner(f, true)
	prev := postLocalizedGeneration(t, f, human, p, map[string]bool{"rewrite": true})
	startLocalizedGeneration(t, f, prev.ID)
	completeLocalizedRun(t, f, prev.ID, runs[prev.ID], map[string]string{"wiki/index.md": "# Old publication"}, 50)
	child := nextLocalizedView(t, f, prev.ID)
	completeLocalizedRun(t, f, child, runs[child], map[string]string{"index.html": "<h1>Old view</h1>"}, 50)
	fixtureCheck(t, f.s.storage.advanceViews(t.Context(), prev.ID))
	old := storedJob(t, f, prev.ID).Revision
	_, token := testAgent(t, f, human, p.ID, "write")
	item := putFile(t, f, token, p.ID, "source.md", "Evidence")
	j := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true})
	startLocalizedGeneration(t, f, j.ID)
	if got := fixtureInboxGet(t, f, item.ID); got.RunID != j.ID {
		t.Fatal(got)
	}
	run := runs[j.ID]
	run.status.State, run.status.Failed, run.status.Reason = runner.StateStopped, true, "外部の理由 /tmp/provider.log"
	fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, j.ID)))
	fixtureCheck(t, f.s.runQueuedJobs(t.Context()))
	got := storedJob(t, f, j.ID)
	v, err := f.s.viewBySlugLocked(t.Context(), p.ID, "project-map")
	fixtureCheck(t, err)
	inboxRun := fixtureInboxGet(t, f, item.ID).RunID
	revision := fixtureProjectsGet(t, f, p.ID).Revision
	if got.Status != "failed" || got.WikiStatus != "failed" || got.Error != run.status.Reason || len(got.Views) != 0 || len(runs) != 3 || inboxRun != "" || revision != old || v.JobID != prev.ID || v.WikiSnapshotID != old {
		t.Fatalf("failure state: %+v, runs=%d, inbox run=%q, Wiki=%q want %q, View=%+v", got, len(runs), inboxRun, revision, old, v)
	}
}

func TestGenerationRetriesOnlyEligibleWorkAndStopsAtDeadline(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"corrected", "uncorrected", "late"} {
		t.Run(scenario, func(t *testing.T) {
			f, token, p := orgProject(t)
			runs := useLanguageTestRunner(f, false)
			j := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true})
			startLocalizedGeneration(t, f, j.ID)
			run := runs[j.ID]
			job := storedJob(t, f, j.ID)
			if code, _ := agentRequest(t, f, job, string(run.spec.Token), "PUT", "output", []byte("invalid archive")); code != 400 {
				t.Fatal(code)
			}
			fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, j.ID)))
			if got := storedJob(t, f, j.ID); got.Status != "running" || got.Revision != "" || len(runs) != 1 {
				t.Fatal(got)
			}
			valid := outputArchive(t, map[string]string{"wiki/index.md": "# Corrected"})
			if scenario == "corrected" {
				if code, raw := agentRequest(t, f, job, string(run.spec.Token), "PUT", "output", valid); code != 200 {
					t.Fatalf("%d %s", code, raw)
				}
			}
			if scenario == "late" || scenario == "corrected" {
				fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
					row, err := q.Job(j.ID)
					if err != nil {
						return err
					}
					row.Data.Run.Deadline = time.Now().Add(-time.Second).UnixMilli()
					return q.PutJob(row)
				}))
			}
			run.status.State = runner.StateStopped
			if scenario == "late" {
				if code, raw := agentRequest(t, f, job, string(run.spec.Token), "PUT", "output", valid); code != 200 {
					t.Fatalf("output from a still-running job with a valid credential: %d %s", code, raw)
				}
				run.status.State = runner.StateRunning
				if err := f.s.reconcileAgentJob(t.Context(), generationRow(t, f, j.ID)); !errors.Is(err, runner.ErrTemporary) {
					t.Fatalf("waiting for timed-out runner to stop: %v", err)
				}
			}
			fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, j.ID)))
			got := storedJob(t, f, j.ID)
			if scenario == "corrected" {
				if got.WikiStatus != "completed" || got.Revision == "" {
					t.Fatal(got)
				}
			} else if got.Status != "failed" || got.Revision != "" {
				t.Fatal(got)
			}
			if scenario == "late" {
				if code, raw := agentRequest(t, f, job, string(run.spec.Token), "PUT", "output", valid); code != 403 || strings.TrimSpace(string(raw)) != `{"error":"invalid job credential"}` {
					t.Fatalf("late output after timeout: %d %s", code, raw)
				}
			}
			fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, j.ID)))
			if after := storedJob(t, f, j.ID); after.Status != got.Status || after.Revision != got.Revision {
				t.Fatal(after)
			}
		})
	}
}

func TestQueuedGenerationsKeepTheirOwnTagsAcrossSettingsChanges(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"manual", "automatic", "deferred"} {
		t.Run(mode, func(t *testing.T) {
			f, token, p := orgProject(t)
			f.s.Config.AgentMaxSessions = 2
			setGenerationLanguage(t, f, token, p, "en-GB")
			runs := useLanguageTestRunner(f, false)
			var first string
			if mode == "automatic" {
				putFile(t, f, token, p.ID, "automatic.md", "Evidence")
				now := fixtureProjectsGet(t, f, p.ID).NextGenerateAt
				generationTick(t, f, now.Add(-time.Millisecond))
				if len(fixtureJobsList(t, f, p.ID)) != 0 {
					t.Fatal("automatic job queued ahead of schedule")
				}
				generationTick(t, f, now)
				for id := range fixtureJobsList(t, f, p.ID) {
					first = id
				}
				row := generationRow(t, f, first)
				if !row.Data.Automatic || row.Data.Rewrite {
					t.Fatal(row.Data)
				}
			} else {
				first = postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true}).ID
			}
			setGenerationLanguage(t, f, token, p, "ja")
			second := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true}).ID
			fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
				a, err := q.Job(first)
				if err != nil {
					return err
				}
				b, err := q.Job(second)
				if err != nil {
					return err
				}
				a.Created = b.Created - 1
				return q.PutJob(a)
			}))
			if generationRow(t, f, first).Data.WikiLanguage != "en-GB" || generationRow(t, f, second).Data.WikiLanguage != "ja" {
				t.Fatal("jobs did not freeze settings")
			}
			var other fixtureProject
			if code := f.request("POST", "/api/projects", token, map[string]string{"name": "acme/other"}, &other); code != 201 {
				t.Fatal(code)
			}
			otherJob := postLocalizedGeneration(t, f, token, other, map[string]bool{"rewrite": true})
			early, late, earlyLang, lateLang := first, second, "en-GB", "ja"
			var restore func()
			if mode == "deferred" {
				restore = fixtureSQLFault(t, f, "jobs", "UPDATE", "NEW.id='"+first+"' AND NEW.status='running'")
				early, late, earlyLang, lateLang = second, first, "ja", "en-GB"
			}
			if err := f.s.runQueuedJobs(t.Context()); (err != nil) != (restore != nil) {
				t.Fatalf("worker did not handle deferred job: %v", err)
			}
			if runs[late] != nil || runs[otherJob.ID] == nil || len(runs) != 2 || generationRow(t, f, late).Status != "queued" {
				t.Fatal("worker did not wait for same project and use free slot")
			}
			if restore != nil {
				restore()
			}
			for _, tc := range []struct{ id, tag string }{{early, earlyLang}, {late, lateLang}} {
				row, run := generationRow(t, f, tc.id), runs[tc.id]
				input := localizedInput(t, f, row, run, tc.tag)
				if !strings.Contains(run.spec.System, "Write the Wiki in "+tc.tag) {
					t.Fatal("system used a different tag")
				}
				out := map[string]string{"wiki/index.md": "# Generated"}
				for path, text := range input {
					if strings.HasPrefix(path, "wiki/source-") {
						out[path] = text
					}
				}
				for path, text := range input {
					if strings.HasPrefix(path, "inbox/") && mode == "automatic" {
						out["wiki/source-auto.md"] = text
					}
				}
				completeLocalizedRun(t, f, tc.id, run, out, 50)
				child := nextLocalizedView(t, f, tc.id)
				localizedInput(t, f, generationRow(t, f, child), runs[child], tc.tag)
				completeLocalizedRun(t, f, child, runs[child], map[string]string{"index.html": "<h1>View</h1>"}, 50)
				fixtureCheck(t, f.s.storage.advanceViews(t.Context(), tc.id))
				fixtureCheck(t, f.s.runQueuedJobs(t.Context()))
			}
		})
	}
}

func TestDeltaRunsWithFrozenTagWithoutRewritingUnchangedPages(t *testing.T) {
	t.Parallel()
	for _, automatic := range []bool{false, true} {
		t.Run(fmt.Sprintf("automatic=%t", automatic), func(t *testing.T) {
			f, token, p := orgProject(t)
			setGenerationLanguage(t, f, token, p, "ja")
			runs := useLanguageTestRunner(f, false)
			old := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true})
			startLocalizedGeneration(t, f, old.ID)
			const unchanged = "# 更新していない原稿"
			completeLocalizedRun(t, f, old.ID, runs[old.ID], map[string]string{"wiki/index.md": "# 目次", "wiki/concept-keep.md": unchanged}, 50)
			child := nextLocalizedView(t, f, old.ID)
			completeLocalizedRun(t, f, child, runs[child], map[string]string{"index.html": "<h1>View</h1>"}, 50)
			fixtureCheck(t, f.s.storage.advanceViews(t.Context(), old.ID))
			setGenerationLanguage(t, f, token, p, "en-GB")
			item := putFile(t, f, token, p.ID, "delta.md", "New evidence")
			var id string
			if automatic {
				generationTick(t, f, fixtureProjectsGet(t, f, p.ID).NextGenerateAt)
				for candidate := range fixtureJobsList(t, f, p.ID) {
					if candidate != old.ID && candidate != child {
						id = candidate
					}
				}
			} else {
				id = postLocalizedGeneration(t, f, token, p, nil).ID
			}
			startLocalizedGeneration(t, f, id)
			row, run := generationRow(t, f, id), runs[id]
			input := localizedInput(t, f, row, run, "en-GB")
			if row.Data.Rewrite || row.Data.Automatic != automatic || input["wiki/concept-keep.md"] != unchanged || !strings.Contains(run.spec.System, "Write the Wiki in en-GB (British English)") || strings.Contains(run.spec.System, "Rewrite every non-source page") {
				t.Fatal("Delta got the wrong input or instructions")
			}
			result := map[string]string{"wiki/index.md": "# Updated index", "wiki/concept-keep.md": unchanged, "wiki/source-delta.md": input["inbox/"+item.ID+".md"]}
			completeLocalizedRun(t, f, id, run, result, 50)
			child = nextLocalizedView(t, f, id)
			for name, want := range result {
				if got := localizedInput(t, f, generationRow(t, f, child), runs[child], "en-GB")[name]; got != want {
					t.Fatalf("%s: %q", name, got)
				}
			}
		})
	}
}

func TestPartialViewFailureKeepsPublishedWikiAndOnlyEligibleOldResults(t *testing.T) {
	t.Parallel()
	for _, remove := range []bool{false, true} {
		t.Run(fmt.Sprintf("remove=%t", remove), func(t *testing.T) {
			f, token, p := orgProject(t)
			runs := useLanguageTestRunner(f, false)
			createTestView(t, f, token, p, "second", "Second")
			createTestView(t, f, token, p, "third", "Third")
			slugs := []string{"project-map", "second", "third"}
			orderLocalizedViews(t, f, p, slugs...)
			item := putFile(t, f, token, p.ID, "seed.md", "Evidence")
			old := postLocalizedGeneration(t, f, token, p, nil)
			startLocalizedGeneration(t, f, old.ID)
			source := "---\nsource_url: " + item.SourceURL + "\n---\nEvidence"
			completeLocalizedRun(t, f, old.ID, runs[old.ID], map[string]string{"wiki/index.md": "# Original", "wiki/source-seed.md": source}, 50)
			for range slugs {
				id := nextLocalizedView(t, f, old.ID)
				completeLocalizedRun(t, f, id, runs[id], map[string]string{"index.html": "<h1>Old view</h1>"}, 50)
			}
			fixtureCheck(t, f.s.storage.advanceViews(t.Context(), old.ID))
			result := map[string]string{"wiki/index.md": "# New"}
			if remove {
				if code := f.request("POST", "/api/projects/"+p.Namespace+"/put", token, model.PutRequest{SourceURL: item.SourceURL, Remove: true}, nil); code != 202 {
					t.Fatal(code)
				}
			} else {
				result["wiki/source-seed.md"] = source
			}
			j := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true})
			startLocalizedGeneration(t, f, j.ID)
			completeLocalizedRun(t, f, j.ID, runs[j.ID], result, 50)
			for _, slug := range slugs {
				v, err := f.s.viewBySlugLocked(t.Context(), p.ID, slug)
				fixtureCheck(t, err)
				if remove && v.JobID != "" || !remove && v.JobID != old.ID {
					t.Fatalf("%s unexpected previous result: %+v", slug, v)
				}
			}
			first := nextLocalizedView(t, f, j.ID)
			completeLocalizedRun(t, f, first, runs[first], map[string]string{"index.html": "<h1>New view</h1>"}, 50)
			second := nextLocalizedView(t, f, j.ID)
			run := runs[second]
			run.status.State, run.status.Failed = runner.StateStopped, true
			fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, second)))
			fixtureCheck(t, f.s.storage.advanceViews(t.Context(), j.ID))
			got := storedJob(t, f, j.ID)
			if got.Status != "completed" || got.Revision == "" || got.Views[0].Status != "completed" || got.Views[1].Status != "failed" || got.Views[2].Status != "skipped" || got.Views[2].Error != "a previous View failed" {
				t.Fatal(got)
			}
			for _, slug := range slugs {
				v, err := f.s.viewBySlugLocked(t.Context(), p.ID, slug)
				fixtureCheck(t, err)
				want := old.ID
				if slug == "project-map" {
					want = j.ID
				} else if remove {
					want = ""
				}
				if v.JobID != want {
					t.Fatalf("%s result = %q, want %q", slug, v.JobID, want)
				}
			}
			retry := postLocalizedGeneration(t, f, token, p, nil)
			startLocalizedGeneration(t, f, retry.ID)
			for range slugs {
				child := nextLocalizedView(t, f, retry.ID)
				completeLocalizedRun(t, f, child, runs[child], map[string]string{"index.html": "<h1>Next run</h1>"}, 50)
			}
			fixtureCheck(t, f.s.storage.advanceViews(t.Context(), retry.ID))
			for _, v := range storedJob(t, f, retry.ID).Views {
				if v.Status != "completed" {
					t.Fatal(v)
				}
			}
		})
	}
}

func TestDuplicateAndReorderedRunEventsDoNotRepublishOrChargeTwice(t *testing.T) {
	t.Parallel()
	f, token, p := orgProject(t)
	createTestView(t, f, token, p, "second", "Second")
	setGenerationLanguage(t, f, token, p, "en-GB")
	runs := useLanguageTestRunner(f, false)
	j := postLocalizedGeneration(t, f, token, p, map[string]int{"budget_cents": 150})
	// Start a real Wiki attempt rather than having an empty Delta.
	item := putFile(t, f, token, p.ID, "source.md", "Evidence")
	startLocalizedGeneration(t, f, j.ID)
	wikiJob := storedJob(t, f, j.ID)
	archive := outputArchive(t, map[string]string{"wiki/index.md": "# Wiki", "wiki/source-a.md": "---\nsource_url: " + item.SourceURL + "\n---\nEvidence"})
	for range 2 {
		if code, body := agentRequest(t, f, wikiJob, string(runs[j.ID].spec.Token), "PUT", "output", archive); code != 200 {
			t.Fatalf("%d %s", code, body)
		}
	}
	cost := int64(50)
	runs[j.ID].status.State = runner.StateStopped
	runs[j.ID].status.Usage.CostCents = &cost
	fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, j.ID)))
	rev := storedJob(t, f, j.ID).Revision
	first := nextLocalizedView(t, f, j.ID)
	completeLocalizedRun(t, f, first, runs[first], map[string]string{"index.html": "<h1>First</h1>"}, 50)
	setGenerationLanguage(t, f, token, p, "ja")
	later := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true})
	second := nextLocalizedView(t, f, j.ID)
	for _, id := range []string{first, j.ID, first} {
		fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, id)))
		fixtureCheck(t, f.s.storage.advanceViews(t.Context(), j.ID))
	}
	if got := storedJob(t, f, j.ID); got.Revision != rev || got.ViewGeneration.Remaining != 50 || got.ViewGeneration.ChildID != second {
		t.Fatal(got)
	}
	localizedInput(t, f, generationRow(t, f, second), runs[second], "en-GB")
	completeLocalizedRun(t, f, second, runs[second], map[string]string{"index.html": "<h1>Second</h1>"}, 50)
	fixtureCheck(t, f.s.storage.advanceViews(t.Context(), j.ID))
	startLocalizedGeneration(t, f, later.ID)
	localizedInput(t, f, generationRow(t, f, later.ID), runs[later.ID], "ja")
	for _, id := range []string{j.ID, second, first} {
		fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, id)))
	}
	if got := storedJob(t, f, j.ID); got.Revision != rev || got.Status != "completed" {
		t.Fatal(got)
	}
	fixtureCheck(t, f.stateStore.Read(t.Context(), func(q *store.Queries) error {
		for _, id := range []string{j.ID, first, second} {
			u, err := jobUsage(q, id)
			if err != nil || u.CostCents == nil || *u.CostCents != 50 {
				t.Fatalf("%s: %+v %v", id, u, err)
			}
		}
		return nil
	}))
}

func TestViewsHonorRemainingBudgetDeletionAndRevokedAuthorization(t *testing.T) {
	t.Parallel()
	for _, remaining := range []int64{49, 50} {
		t.Run(fmt.Sprint(remaining), func(t *testing.T) {
			f, human, p := orgProject(t)
			agent, token := testAgent(t, f, human, p.ID, "write")
			runs := useLanguageTestRunner(f, false)
			createTestView(t, f, human, p, "second", "Second")
			orderLocalizedViews(t, f, p, "project-map", "second")
			j := postLocalizedGeneration(t, f, token, p, map[string]any{"budget_cents": remaining + 100, "rewrite": true})
			startLocalizedGeneration(t, f, j.ID)
			completeLocalizedRun(t, f, j.ID, runs[j.ID], map[string]string{"wiki/index.md": "# Wiki"}, 100)
			wiki := storedJob(t, f, j.ID).Revision
			if code := f.request("DELETE", "/api/projects/"+p.Namespace+"/views/project-map", human, nil, nil); code != 204 {
				t.Fatal(code)
			}
			fixtureCheck(t, f.s.runQueuedJobs(t.Context()))
			got := storedJob(t, f, j.ID)
			if len(got.Views) != 2 || got.Views[0].Status != "skipped" || got.Views[0].Error != "View was deleted" {
				t.Fatal(got)
			}
			if remaining == 49 {
				if got.Status != "completed" || got.Views[1].Error != "not enough remaining generation budget" || len(runs) != 1 {
					t.Fatal(got)
				}
				return
			}
			id := got.ViewGeneration.ChildID
			if runs[id] == nil || runs[id].spec.BudgetCents != 50 {
				t.Fatal("eligible View did not start")
			}
			if code := f.request("DELETE", "/api/projects/"+p.Namespace+"/agents/"+agent, human, nil, nil); code != 200 {
				t.Fatal(code)
			}
			valid := outputArchive(t, map[string]string{"index.html": "<h1>Do not publish</h1>"})
			if code, _ := agentRequest(t, f, storedJob(t, f, id), string(runs[id].spec.Token), "PUT", "output", valid); code != 403 {
				t.Fatalf("revoked output = %d", code)
			}
			runs[id].status.State = runner.StateStopped
			fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, id)))
			fixtureCheck(t, f.s.storage.advanceViews(t.Context(), j.ID))
			got = storedJob(t, f, j.ID)
			v, err := f.s.viewBySlugLocked(t.Context(), p.ID, "second")
			fixtureCheck(t, err)
			if got.Status != "failed" || got.WikiStatus != "completed" || got.Error != "generation authorization was revoked" || got.Revision != wiki || v.JobID != "" {
				t.Fatalf("unexpected revocation result: %+v %+v", got, v)
			}
		})
	}
}

func TestMachineErrorsStayEnglishAndHumanSurfacesPreserveRawDetails_Generation(t *testing.T) {
	t.Parallel()
	const detail = "assets/old-style.css: 外部の理由"
	f, token, p := orgProject(t)
	createTestView(t, f, token, p, "second", "Second")
	runs := useLanguageTestRunner(f, false)
	j := postLocalizedGeneration(t, f, token, p, map[string]bool{"rewrite": true})
	startLocalizedGeneration(t, f, j.ID)
	completeLocalizedRun(t, f, j.ID, runs[j.ID], map[string]string{"wiki/index.md": "# Wiki"}, 50)
	child := nextLocalizedView(t, f, j.ID)
	fixtureCheck(t, f.stateStore.Write(t.Context(), func(q *store.Queries) error {
		row, err := q.Job(child)
		if err != nil {
			return err
		}
		row.Data.Run.OutputRejection = store.NullableString(detail)
		return q.PutJob(row)
	}))
	runs[child].status.State, runs[child].status.Failed = runner.StateStopped, true
	fixtureCheck(t, f.s.reconcileAgentJob(t.Context(), generationRow(t, f, child)))
	fixtureCheck(t, f.s.storage.advanceViews(t.Context(), j.ID))
	var got model.Job
	if code := f.request("GET", "/api/projects/"+p.Namespace+"/jobs/"+j.ID, token, nil, &got); code != 200 || len(got.Views) != 2 || got.Error != "" ||
		got.Views[0].Error != "generation stopped after a View execution error · invalid output: "+detail || got.Views[1].Error != "a previous View failed" {
		t.Fatalf("wrong stored diagnostics: %d %+v", code, got)
	}
	w := localizedRequest(f, "GET", "/"+p.Namespace+"/views/"+got.Views[0].Slug, token, "", "", "ja")
	assertLocalizedHTML(t, w, http.StatusOK, "ja")
	want := "<span>View の実行エラーにより生成を停止しました · 無効な出力: " + detail + "</span>"
	if !strings.Contains(w.Body.String(), want) {
		t.Errorf("Japanese View page missing %q", want)
	}
}
