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
		return messageError("usage.delete_project", messageArgs{"Command": "kioku project delete --yes"})
	}
	unlock, err := a.localLock()
	if err != nil {
		return err
	}
	defer unlock()
	_, err = a.request("DELETE", p, nil, &out)
	if err == nil {
		_, _ = fmt.Fprintln(a.Out, a.text("delete.project_copy_retained", nil))
	}

	if err != nil {
		return err
	}
	if err := a.removeProjectEntry(); err != nil {
		return err
	}
	return a.print(out)
}
