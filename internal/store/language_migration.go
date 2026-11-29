package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"

	"github.com/mash/kioku/internal/l10n"
)

func migrateWikiLanguage(ctx context.Context, db *Database) error {
	var projects, parents, children int64
	if err := db.Write(ctx, func(q *Queries) error {
		result, err := q.exec("UPDATE projects SET data=json_set(data,'$.wiki_language',?) WHERE json_type(data,'$.wiki_language') IS NULL", l10n.Japanese)
		if err != nil {
			return err
		}
		projects, err = result.RowsAffected()
		if err != nil {
			return err
		}
		jobs, err := q.listJob(`WHERE kind='generate' AND parent_id IS NULL AND status IN ('queued','running')
			AND COALESCE(json_extract(data,'$.wiki_language'),'')='' ORDER BY created,id`)
		if err != nil {
			return err
		}
		for _, parent := range jobs {
			fenced, err := q.fenceLegacyGeneration(parent)
			if err != nil {
				return err
			}
			parents++
			children += fenced
		}
		return nil
	}); err != nil {
		return fmt.Errorf("migrate Wiki languages: %w", err)
	}
	if projects != 0 || parents != 0 {
		slog.Info("migrated Wiki languages", "projects_backfilled", projects, "generations_stopped", parents, "view_jobs_stopped", children)
	}
	return nil
}

func (q *Queries) fenceLegacyGeneration(parent JobRow) (int64, error) {
	reason := NullableString(l10n.GenerationLocaleMissing)
	children, err := q.listJob("WHERE parent_id=? ORDER BY created,id", parent.ID)
	if err != nil {
		return 0, err
	}
	var stopped int64
	for _, child := range children {
		if child.Status == "queued" || child.Status == "running" {
			child.Status = "failed"
			child.Data.WikiStatus = nil
			child.Data.Error = reason
			stopped++
		}
		if task := child.Data.ViewTask; task != nil {
			for i := range parent.Data.Views {
				result := &parent.Data.Views[i]
				if result.ViewID == task.ViewID {
					result.Status, result.Error = child.Status, child.Data.Error
					break
				}
			}
			if child.Status != "completed" {
				view, err := q.View(parent.ProjectID, task.ViewID)
				if err == nil {
					view.Data.Status, view.Data.Error = NullableString(child.Status), child.Data.Error
					err = q.PutView(view)
				} else if errors.Is(err, sql.ErrNoRows) {
					err = nil
				}
				if err != nil {
					return 0, err
				}
			}
		}
		child.ParentID, child.Data.ViewTask = nil, nil
		if err := q.PutJob(child); err != nil {
			return 0, err
		}
	}
	for i := range parent.Data.Views {
		result := &parent.Data.Views[i]
		switch result.Status {
		case "pending":
			result.Status, result.Error = "skipped", reason
		case "running":
			result.Status, result.Error = "failed", reason
		}
	}
	parent.Status, parent.Data.Error = "failed", reason
	switch ValueString(parent.Data.WikiStatus) {
	case "completed", "unavailable":
	default:
		parent.Data.WikiStatus = NullableString("failed")
	}
	parent.GenerationSnapshot, parent.Data.ViewGeneration = nil, nil
	if err := q.ReleaseInbox(parent.ProjectID, parent.ID); err != nil {
		return 0, err
	}
	return stopped, q.PutJob(parent)
}
