package cli

import (
	"github.com/mash/kioku/internal/model"
)

func (a *App) join(args []string) error {
	if a.projectNamespace != "" {
		return messageError("project.join_with_namespace", nil)
	}
	f := a.flags("project join", a.Err)
	a.localizedDescriptionFlag(f)
	if err := parseFlags(f, args); err != nil {
		return err
	}
	args = f.Args()
	if len(args) != 1 {
		return usageError("kioku project join [--description TEXT] <invite-url>")
	}
	unlock, err := a.localLock()
	if err != nil {
		return err
	}
	defer unlock()
	current, err := a.readProjectConfig()
	if err != nil {
		return err
	}
	if current.Server != "" {
		return messageError("project.already_configured", nil)
	}
	if err := a.preflightProjectStorage(); err != nil {
		return err
	}
	var p model.Project
	if _, err := a.request("POST", "/api/join", map[string]string{"token": args[0]}, &p); err != nil {
		return err
	}
	return a.selectProject(p)
}
