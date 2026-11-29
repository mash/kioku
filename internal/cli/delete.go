package cli

import (
	"fmt"
)

func (a *App) deleteProject(args []string) error {
	p, err := a.projectPath()
	if err != nil {
		return err
	}
	var out any
	if len(args) != 1 || args[0] != "--yes" {
		return fmt.Errorf("usage: %s (permanently deletes project and cloud objects)", "kioku project delete --yes")
	}
	unlock, err := a.localLock()
	if err != nil {
		return err
	}
	defer unlock()
	_, err = a.request("DELETE", p, nil, &out)
	if err == nil {
		_, _ = fmt.Fprintln(a.Out, "The local copy was kept. Delete it manually if you no longer need it.")
	}

	if err != nil {
		return err
	}
	if err := a.removeProjectEntry(); err != nil {
		return err
	}
	return a.print(out)
}
