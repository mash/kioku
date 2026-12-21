package cli

import (
	"errors"
	"fmt"
	"time"

	"github.com/mash/kioku/internal/model"
)

func (a *App) jobWait(path string) error { return a.jobStatus(path, true) }

func (a *App) waitGeneration(j model.Job, retryCommand string) error {
	p, err := a.projectPath()
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(a.Out, "job %s\n", j.ID)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		var extractionErr error
		if (j.Status == "completed" || j.Status == "failed") && j.ExtractionFailures > 0 {
			extractionErr = a.extractionFailure(j)
		}
		if j.Status == "completed" {
			if j.WikiStatus == "unavailable" {
				return errors.Join(extractionErr, a.print(j))
			}
			if j.Unchanged && j.ExtractionFailures == 0 {
				_, _ = fmt.Fprintln(a.Out, "No waiting inbox items; wiki is up to date.")
			}
			if j.Unchanged && j.Revision == "" {
				return errors.Join(extractionErr, a.print(j))
			}
			for _, view := range j.Views {
				line := fmt.Sprintf("View %s: %s", view.Slug, view.Status)
				if view.Error != "" {
					line += " (" + view.Error + ")"
				}
				_, _ = fmt.Fprintln(a.Out, line)
			}
			if extractionErr != nil {
				_, _ = fmt.Fprint(a.Out, "Local Wiki sync: ")
			}
			if err := a.pull(); err != nil {
				return errors.Join(extractionErr, fmt.Errorf("could not pull the published Wiki: %w; retry with kioku pull", err))
			}
			return extractionErr
		}
		if j.Status == "failed" {
			if j.WikiStatus == "completed" || j.WikiStatus == "unavailable" {
				return fmt.Errorf("job failed: %s", j.Error)
			}
			if retryCommand == "" {
				return fmt.Errorf("job failed: %s; rerun the original kioku generate command with --wait", j.Error)
			}
			return fmt.Errorf("job failed: %s; rerun with %s", j.Error, retryCommand)
		}
		select {
		case <-a.ctx.Done():
			return a.ctx.Err()
		case <-ticker.C:
			var next model.Job
			if _, err := a.request("GET", p+"/jobs/"+j.ID, nil, &next); err != nil {
				return err
			}
			j = next
		}
	}
}

func (a *App) extractionFailure(j model.Job) error {
	_, _ = fmt.Fprintf(a.Out, "Extraction failed for %d session(s). Their changes were not applied to the Wiki.\n", j.ExtractionFailures)
	for _, failure := range j.ExtractionErrors {
		_, _ = fmt.Fprintf(a.Out, "- %s (failed generations: %d", failure.Reason, failure.Attempts)
		if failure.Retried {
			_, _ = fmt.Fprint(a.Out, ", correction attempted")
		}
		if failure.Quarantined {
			_, _ = fmt.Fprint(a.Out, ", quarantined for manual retry")
		}
		_, _ = fmt.Fprintln(a.Out, ")")
	}
	next := "none scheduled"
	if !j.NextGenerateAt.IsZero() {
		next = j.NextGenerateAt.Format(time.RFC3339)
	}
	_, _ = fmt.Fprintln(a.Out, "Next automatic project generation:", next)
	return errors.New("incomplete extraction; retry with kioku generate --wait")
}
