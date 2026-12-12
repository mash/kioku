package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/l10n"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

func (s *Server) generate(w http.ResponseWriter, r *http.Request, uid string) error {
	req := &struct {
		BudgetCents int64           `json:"budget_cents,omitempty"`
		Rewrite     json.RawMessage `json:"rewrite,omitempty"`
	}{}
	rewrite := false
	// A missing body retains the default budget.
	if r.Body != nil && r.Body != http.NoBody {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<20)
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if err := d.Decode(&req); err != nil && err != io.EOF {
			return fail(400, l10n.InvalidGeneration)
		}
		if req == nil {
			return fail(400, l10n.InvalidGeneration)
		}
		switch string(req.Rewrite) {
		case "true":
			rewrite = true
		case "", "false":
		default:
			return fail(400, l10n.InvalidGeneration)
		}
		if err := d.Decode(new(any)); err != io.EOF {
			return fail(400, l10n.TrailingJSON)
		}
	}
	_, principal, err := s.session(r)
	if err != nil {
		return err
	}
	var job model.Job
	err = s.mutation(r, uid, func(q *store.Queries) error {
		p, err := sqlMember(q, r.PathValue("project"), uid)
		if err != nil {
			return err
		}
		if req.BudgetCents != 0 && (req.BudgetCents < 50 || req.BudgetCents > s.Config.AgentMaxSessionCents) {
			return fail(400, l10n.InvalidBudget)
		}
		row, err := s.queueGeneration(q, p, uid, principal.AgentID, req.BudgetCents, false, time.Now(), rewrite)
		if err != nil {
			return err
		}
		job = jobValue(row)
		return nil
	})
	if err != nil {
		return err
	}
	s.notify()
	jsonOut(w, http.StatusAccepted, job)
	return nil
}

func (s *Server) queueGeneration(q *store.Queries, p store.ProjectRow, uid, agentID string, budget int64, automatic bool, now time.Time, rewrite bool) (store.JobRow, error) {
	if budget == 0 {
		budget = s.Config.AgentMaxSessionCents
	}
	job := store.JobRow{ID: auth.Token()[:20], Kind: "generate", ProjectID: p.ID, Status: "queued", Created: now.UnixMilli(), Data: store.JobData{UserID: uid, AgentID: store.NullableString(agentID), AgentBudgetCents: budget, Automatic: automatic, WikiLanguage: p.Data.WikiLanguage, Rewrite: rewrite, WikiStatus: store.NullableString("pending"), Views: []store.ViewResultData{}}}
	_, pending, err := q.ProjectCounts(p.ID)
	if err != nil {
		return job, err
	}
	if pending >= s.Config.MaxQueued {
		return job, fail(429, l10n.GenerationQueueFull)
	}
	return job, q.PutJob(job)
}
func (s *Server) scheduleGenerations(now time.Time) error {
	var projects []store.ProjectRow
	if err := s.Store.Read(context.Background(), func(q *store.Queries) error {
		var err error
		projects, err = q.DueProjects(now.UnixMilli())
		return err
	}); err != nil {
		return err
	}
	queued := false
	var errs []error
	for _, candidate := range projects {
		added := false
		err := s.Store.Write(context.Background(), func(q *store.Queries) error {
			p, err := q.Project(candidate.ID)
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if p.Deleting || p.NextGenerateAt == nil || *p.NextGenerateAt > now.UnixMilli() {
				return nil
			}
			pending, err := q.HasPendingGeneration(p.ID)
			if err != nil {
				return err
			}
			if pending {
				return nil
			}
			size, err := wikiCapacity(q, p)
			if err != nil {
				return err
			}
			available, err := q.HasAvailableInbox(p.ID, size > s.Config.MaxWikiBytes)
			if err != nil {
				return err
			}
			members, err := q.ProjectMembers(p.ID)
			if err != nil {
				return err
			}
			owner := ""
			for uid, role := range members {
				if role == "owner" {
					owner = uid
					break
				}
			}
			p.NextGenerateAt = nil
			if err = q.PutProject(p); err != nil {
				return err
			}
			if (!available && p.Data.SourceRevision == p.Data.AnalyzedRevision) || owner == "" {
				return nil
			}
			if _, err = q.User(owner); errors.Is(err, sql.ErrNoRows) {
				return nil
			} else if err != nil {
				return err
			}
			if _, err = s.queueGeneration(q, p, owner, "", 0, true, now, false); err != nil {
				return err
			}
			added = true
			return nil
		})
		if err != nil {
			errs = append(errs, err)
		} else if added {
			queued = true
		}
	}
	if queued {
		s.notify()
	}
	return errors.Join(errs...)
}
