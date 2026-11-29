package cli

import (
	"fmt"
	"time"

	"github.com/mash/kioku/internal/model"
)

func (a *App) jobWait(path string) error { return a.jobStatus(path, true) }

func (a *App) wait(j model.Job) error { return a.waitGeneration(j, false) }

func (a *App) waitGeneration(j model.Job, rewrite bool) error {
	p, err := a.projectPath()
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(a.Out, a.text("job.id", messageArgs{"ID": j.ID}))
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if j.Status == "completed" {
			if j.WikiStatus == "unavailable" {
				return a.print(j)
			}
			if j.Unchanged {
				_, _ = fmt.Fprintln(a.Out, a.text("job.up_to_date", nil))
			}
			if j.Unchanged && j.Revision == "" {
				return a.print(j)
			}
			for _, view := range j.Views {
				line := a.text("job.view", messageArgs{"Slug": view.Slug, "Status": a.viewStatus(view.Status)})
				if view.Error != "" {
					line += " (" + a.diagnostic(view.Error) + ")"
				}
				_, _ = fmt.Fprintln(a.Out, line)
			}
			if err := a.pull(); err != nil {
				return &cliMessageError{key: "job.pull_failed", cause: err}
			}
			return nil
		}
		if j.Status == "failed" {
			cause := &apiError{raw: j.Error}
			if j.WikiStatus == "completed" || j.WikiStatus == "unavailable" {
				return &cliMessageError{key: "job.failed", cause: cause}
			}
			command := "kioku generate --wait"
			if rewrite {
				command = "kioku generate --rewrite --wait"
			}
			return &cliMessageError{key: "job.failed_retry", args: messageArgs{"Command": command}, cause: cause}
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

func (a *App) viewStatus(status string) string {
	switch status {
	case "queued", "running", "completed", "failed", "skipped":
		return a.text("job.status."+status, nil)
	default:
		return status
	}
}
