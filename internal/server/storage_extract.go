package server

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

// Only deltas pinned to this generation can be moved to a child. Committing
// consumption and the next assignment together makes recovery idempotent.
func (o *storageOperations) advanceExtractions(q *store.Queries, p *store.JobRow) error {
	g := p.Data.ViewGeneration
	child, err := q.GenerationChild(p.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		if child.Status == "running" || child.Status == "queued" || child.Data.Run != nil && !child.CleanupComplete {
			return nil
		}
		if run := child.Data.Run; run != nil && run.Usage != nil {
			g.Remaining = remainingViewBudget(g.Remaining, run.Usage.CostCents)
		}
		task := child.Data.ViewTask
		child.ParentID = nil
		child.Data.ViewTask = nil
		if err := q.PutJob(child); err != nil {
			return err
		}
		if child.Status != "completed" {
			rows, err := q.RunInbox(child.ProjectID, child.ID)
			if err != nil {
				return err
			}
			reason := store.ValueString(child.Data.Error)
			detail := model.ExtractionFailure{Reason: extractionReason(reason), Retried: task.Correction != ""}
			if len(rows) > 0 && !detail.Retried && g.Remaining >= 50 && child.Data.Run != nil &&
				child.Data.Run.UsesProviderFiles && strings.HasPrefix(reason, "invalid output: ") {
				return o.queueExtraction(q, p, rows, detail.Reason)
			}
			// A correction belongs to the same generation attempt. Only the
			// pinned rows are released, never deltas received during the run.
			if len(rows) > 0 {
				for _, row := range rows {
					detail.Attempts = max(detail.Attempts, row.Data.Failures+1)
				}
				detail.Quarantined = detail.Attempts >= extractionLimit
				for _, item := range rows {
					item.RunID = nil
					item.Data.Failures = detail.Attempts
					if err = q.PutInbox(item); err != nil {
						return err
					}
				}
			}
			p.Data.ExtractionFailures++
			p.Data.ExtractionErrors = append(p.Data.ExtractionErrors, detail)
		}
	}
	pending, err := q.RunInbox(p.ProjectID, p.ID)
	if err != nil {
		return err
	}
	if g.Remaining < 50 {
		if err = q.ReleaseInbox(p.ProjectID, p.ID); err != nil {
			return err
		}
		p.Status = "failed"
		p.Data.Error = store.NullableString(errAgentBudgetTooSmall.Error())
		p.Data.WikiStatus = store.NullableString("failed")
	} else if len(pending) == 0 {
		p.Status = "queued"
		p.Data.Extracted = true
		p.Data.AgentBudgetCents = g.Remaining
	} else {
		return o.queueExtraction(q, p, pending, "")
	}
	p.GenerationSnapshot = nil
	p.Data.ViewGeneration = nil
	return q.PutJob(*p)
}

func (o *storageOperations) queueExtraction(q *store.Queries, p *store.JobRow, pending []store.InboxRow, correction string) error {
	g := p.Data.ViewGeneration
	sid := pending[0].Data.SessionID
	childID := o.id()
	for _, item := range pending {
		if item.Data.SessionID != sid {
			continue
		}
		item.RunID = &childID
		if err := q.PutInbox(item); err != nil {
			return err
		}
	}
	j := store.JobRow{
		ID: childID, ProjectID: p.ProjectID, ParentID: &p.ID,
		Status: "queued", Kind: "extract", Created: o.now().UnixMilli(),
		Data: store.JobData{
			UserID: p.Data.UserID, AgentID: p.Data.AgentID, AgentBudgetCents: g.Remaining,
			WikiLanguage: p.Data.WikiLanguage,
			ViewTask:     &store.ViewTaskData{SessionID: sid, Correction: correction},
		},
	}
	if err := q.PutJob(j); err != nil {
		return err
	}
	return q.PutJob(*p)
}

const extractionLimit = 3

// Archive names, provider messages and paths may contain private text.
// Only fixed diagnostics can be shown to members or fed back to a runner.
func extractionReason(reason string) string {
	problem, invalid := strings.CutPrefix(reason, "invalid output: ")
	if !invalid {
		return "extraction runner failed"
	}
	switch problem {
	case "unexpected session", "invalid session header", "invalid source_url", "sensitive source_url",
		"source requires YAML and text", "wrong source filename", "expected RFC3339 fetched_at and updated_at",
		"duplicate source identity", "source identifier collision", "missing linked document",
		"expanded output exceeds twice the Wiki limit", "compressed output exceeds twice the Wiki limit":
		return problem
	}
	if strings.HasSuffix(problem, ": invalid wiki filename") {
		return "invalid wiki filename"
	}
	if strings.HasPrefix(problem, "broken wiki link: ") {
		return "broken wiki link"
	}
	return "invalid extraction archive"
}
