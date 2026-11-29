package cli

import (
	"cmp"

	"github.com/mash/kioku/internal/l10n"
	"github.com/mash/kioku/internal/model"
)

func (a *App) createProject(args []string) error {
	f := a.flags("project create", a.Err)
	a.localizedDescriptionFlag(f)
	if err := parseFlags(f, args); err != nil {
		return err
	}
	if f.NArg() != 0 || a.projectNamespace == "" {
		return usageError("kioku -n ORG/PROJECT project create [--description TEXT]")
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
	tag := cmp.Or(a.wikiTag, l10n.English)
	var p model.Project
	if _, err := a.request("POST", "/api/projects", map[string]string{"name": a.projectNamespace, "wiki_language": tag}, &p); err != nil {
		return err
	}
	return a.selectProject(p)
}
