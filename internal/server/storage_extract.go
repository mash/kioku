package server

import (
	"database/sql"
	"errors"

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
		if child.Status != "completed" {
			p.Data.ExtractionFailures++
			if err := releaseFailedSession(q, child); err != nil {
				return err
			}
		}
		child.ParentID = nil
		child.Data.ViewTask = nil
		if err := q.PutJob(child); err != nil {
			return err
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
		sid := pending[0].Data.SessionID
		childID := o.id()
		for _, item := range pending {
			if item.Data.SessionID != sid {
				continue
			}
			item.RunID = &childID
			if err = q.PutInbox(item); err != nil {
				return err
			}
		}
		j := store.JobRow{ID: childID, ProjectID: p.ProjectID, ParentID: &p.ID, Status: "queued", Kind: "extract", Created: o.now().UnixMilli(), Data: store.JobData{UserID: p.Data.UserID, AgentID: p.Data.AgentID, AgentBudgetCents: g.Remaining, WikiLanguage: p.Data.WikiLanguage, ViewTask: &store.ViewTaskData{SessionID: sid}}}
		if err = q.PutJob(j); err != nil {
			return err
		}
		return q.PutJob(*p)
	}
	p.GenerationSnapshot = nil
	p.Data.ViewGeneration = nil
	return q.PutJob(*p)
}

func releaseFailedSession(q *store.Queries, child store.JobRow) error {
	rows, err := q.RunInbox(child.ProjectID, child.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	// The newest delta sets the attempt count for the whole group. If another
	// arrived during processing it stays unassigned with zero failures.
	failures := rows[len(rows)-1].Data.Failures + 1
	for _, item := range rows {
		if failures >= 3 {
			err = q.DeleteInbox(item.ID)
		} else {
			item.RunID = nil
			item.Data.Failures = failures
			err = q.PutInbox(item)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
