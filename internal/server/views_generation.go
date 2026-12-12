package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/mash/kioku/internal/buildinfo"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/internal/viewoutput"
	"github.com/mash/kioku/prompts"
)

var viewRunnerSystem = prompts.ViewSystem + "\n\n" + viewoutput.Rules()

func viewRunnerMessage(input, output string, offline bool) string {
	return stageRunnerMessage(input, output, offline, "VIEW.md and the Wiki")
}
func stageRunnerMessage(input, output string, offline bool, contents string) string {
	if offline {
		return fmt.Sprintf("Read %s from the mounted archive at %s. Create the output directory if needed and write the finished archive at %s before stopping.", contents, input, output)
	}
	return fmt.Sprintf("Use GET %s to download the job archive. Use PUT %s with Content-Type: application/gzip to submit the finished archive. Send Authorization: Bearer $KIOKU_JOB_TOKEN and Kioku-Client-Version: %s on both requests. Read %s from the input. On output validation HTTP 400, correct the reported issues and submit again. Finish after HTTP 200.", input, output, buildinfo.Version, contents)
}

func remainingViewBudget(budget int64, cost *int64) int64 {
	if cost == nil || *cost < 0 {
		return budget
	}
	return max(0, budget-*cost)
}

func (s *Server) advanceViewGenerations(ctx context.Context, deferred map[string]bool) error {
	var jobs []store.JobRow
	if err := s.Store.Read(ctx, func(q *store.Queries) error { var err error; jobs, err = q.GenerationJobs(); return err }); err != nil {
		return err
	}
	var errs []error
	for _, j := range jobs {
		if deferred[j.ID] {
			continue
		}
		if err := s.storage.advanceViews(ctx, j.ID); err != nil {
			errs = append(errs, err)
			deferred[j.ID] = true
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(errs...)
}
