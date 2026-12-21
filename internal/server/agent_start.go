package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mash/kioku/internal/agentgen"
	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/l10n"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/runner"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/internal/transcript"
	"github.com/mash/kioku/internal/wiki"
	"github.com/mash/kioku/prompts"
)

var errAgentBudgetTooSmall = errors.New("managed agent budget is below 50 cents")

func (s *Server) loadJob(ctx context.Context, id string) (store.JobRow, error) {
	var j store.JobRow
	err := s.Store.Read(ctx, func(q *store.Queries) error { var err error; j, err = q.Job(id); return err })
	return j, err
}
func (s *Server) startAgentJob(ctx context.Context, job store.JobRow, deferred ...string) error {
	unlock, err := s.storage.lock(ctx, "generate:"+job.ProjectID)
	if err != nil {
		return err
	}
	defer unlock()
	r := s.runner
	if r == nil {
		return s.failUnstartedJob(ctx, job.ID, runner.ErrNotConfigured)
	}
	files, offline := r.(runner.FileRunner)
	var archive []byte
	var spec agentgen.InputSpec
	job, err = s.storage.prepareInput(ctx, job.ID, offline, func(ctx context.Context, in storageInput) ([]byte, error) {
		spec = agentgen.InputSpec{JobID: in.Job.ID, Language: in.Language}
		if err := s.Store.Read(ctx, func(q *store.Queries) error {
			org, err := q.Organization(in.Project.OrgID)
			if err != nil {
				return err
			}
			spec.Namespace = org.Slug + "/" + in.Project.Slug
			if in.Job.Kind == "extract" {
				return nil
			}
			if in.View != nil {
				prompt := store.ValueString(in.View.Data.Prompt)
				spec.ViewPrompt = &prompt
			} else {
				v, err := q.ViewBySlug(in.Project.ID, wikiViewSlug)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				prompt := store.ValueString(v.Data.Prompt)
				if prompt == "" {
					prompt = s.defaultWikiPrompt()
				}
				spec.WikiPrompt = &prompt
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if !offline {
			base := s.Config.BaseURL + "/api/projects/" + spec.Namespace + "/jobs/" + in.Job.ID + "/agent/"
			spec.InputURL, spec.OutputURL = base+"input", base+"output"
		}
		var changed strings.Builder
		var sessionPath string
		if in.Job.Kind == "extract" {
			sid := in.Job.Data.ViewTask.SessionID
			sessionPath = wiki.Origin{Session: sid}.Path()
			var b strings.Builder
			enc := json.NewEncoder(&b)
			for i, item := range in.Inbox {
				if item.Data.SessionID != sid {
					return nil, errors.New("mismatched session")
				}
				raw, err := s.Blobs.Get(ctx, sqlInboxKey(item))
				if err != nil {
					return nil, err
				}
				if len(raw)+b.Len() > transcript.MaxExpanded {
					return nil, agentgen.ErrInputTooLarge
				}
				var d transcript.Delta
				if json.Unmarshal(raw, &d) != nil || !d.Valid() {
					return nil, errors.New("invalid session data")
				}
				if i == 0 {
					if err = enc.Encode(map[string]any{"session_id": sid, "source_path": sessionPath, "context": d.Context, "submitter": item.Data.Submitter}); err != nil {
						return nil, err
					}
				}
				for _, event := range d.Events {
					if err = enc.Encode(event); err != nil {
						return nil, err
					}
				}
			}
			spec.Session = b.String()
		}
		spec.Wiki = map[string]string{}
		for _, f := range in.Wiki {
			if sessionPath != "" && f.Path != sessionPath {
				continue
			}
			if wiki.IsSource(f.Path) && (in.Job.Data.Rewrite || f.Data.SourceRevision > in.Project.Data.AnalyzedRevision) {
				changed.WriteString(f.Path + "\n")
			}
			if !agentgen.AgentPage(f.Path) {
				continue
			}
			body, err := s.Blobs.Get(ctx, model.WikiContentKey(in.Project.ID, model.ContentHash(f.Hash)))
			if err != nil {
				return nil, err
			}
			if string(model.HashContent(body)) != f.Hash || int64(len(body)) != f.Data.Bytes {
				return nil, errors.New("wiki content integrity check failed")
			}
			spec.Wiki[f.Path] = string(body)
		}
		spec.Changed = changed.String()
		var buf bytes.Buffer
		if err := agentgen.BuildInput(spec, &buf); err != nil {
			return nil, err
		}
		archive = buf.Bytes()
		return archive, nil
	}, deferred...)
	if errors.Is(err, errPreparationRecorded) {
		return nil
	}
	if err != nil {
		return err
	}
	job, err = s.loadJob(ctx, job.ID)
	if err != nil {
		return err
	}
	if job.Data.Run == nil {
		s.notify()
		return nil
	}
	raw := ""
	if !offline {
		raw, err = s.Cipher.SealJobCredential(auth.JobCredential{JobID: job.ID, Expires: job.Data.Run.Deadline + 600000})
		if err != nil {
			return s.failAgentJobLocked(ctx, job, err.Error(), nil)
		}
	}
	runSpec := runner.RunSpec{Key: sqlAttempt(job).Key, InputURL: spec.InputURL, OutputURL: spec.OutputURL, Token: runner.Secret(raw), BudgetCents: job.Data.Run.BudgetCents, Deadline: storageDate(job.Data.Run.Deadline)}
	vars := prompts.JobVariables{JobID: spec.JobID, Namespace: spec.Namespace, InputURL: spec.InputURL, OutputURL: spec.OutputURL}
	if offline {
		vars.InputURL, vars.OutputURL = files.FilePaths()
		runSpec.InputArchive = archive
		runSpec.System = s.Config.Prompts.FileSystem()
		runSpec.FirstMessage = s.Config.Prompts.FileUser(vars)
		runSpec.SaveRef = func(ref runner.RunRef) error {
			return s.storage.saveRunRef(ctx, job.ID, ref)
		}
	} else {
		runSpec.System = s.Config.Prompts.System()
		runSpec.FirstMessage = s.Config.Prompts.User(vars)
	}
	language := l10n.EnglishLanguageLabel(spec.Language)
	if job.Kind == "extract" {
		runSpec.ModelID = s.Config.ExtractionModel
		runSpec.System = prompts.ExtractSystem + "\nWrite session facts in " + language + ". Preserve the original language of documents."
		runSpec.FirstMessage = stageRunnerMessage(vars.InputURL, vars.OutputURL, offline, "session.jsonl")
		if reason := job.Data.ViewTask.Correction; reason != "" {
			runSpec.FirstMessage += "\nYour previous archive failed validation: " + reason + ". Rebuild it from the same input. Correct this problem and check every file against the format rules before submitting."
		}
	} else if job.ParentID != nil {
		runSpec.System = viewRunnerSystem + prompts.ViewLanguage(language)
		runSpec.FirstMessage = viewRunnerMessage(vars.InputURL, vars.OutputURL, offline)
	} else {
		runSpec.System += prompts.WikiJobSuffix(language, job.Data.Rewrite)
	}
	if offline && utf8.RuneCountInString(runSpec.System) > runner.ManagedSystemPromptMaxRunes {
		return s.failAgentJobLocked(ctx, job, l10n.SystemPromptTooLong, &runner.Status{State: runner.StateStopped})
	}
	startCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	ref, err := r.Start(startCtx, runSpec)
	cancel()
	if errors.Is(err, runner.ErrTemporary) {
		return err
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current, e := s.loadJob(ctx, job.ID)
		if e != nil {
			return e
		}
		var status *runner.Status
		if current.Data.Run.UsesProviderFiles && !current.Data.Run.UploadStarted {
			status = &runner.Status{State: runner.StateStopped}
		}
		return s.failAgentJobLocked(ctx, current, err.Error(), status)
	}
	return s.storage.saveRunRef(ctx, job.ID, ref)
}
func inboxProjection(row store.InboxRow) model.InboxItem {
	return model.InboxItem{ID: row.ID, ProjectID: row.ProjectID, SourceURL: row.SourceURL, Remove: row.Remove, Submitter: row.Data.Submitter, Created: storageDate(row.Created), RunID: store.ValueString(row.RunID)}
}

func (s *Server) failUnstartedJob(ctx context.Context, id string, cause error) error {
	err := s.storage.failPreparation(ctx, id, cause)
	if errors.Is(err, errPreparationRecorded) {
		return nil
	}
	return err
}
