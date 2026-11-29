package cli

import (
	"errors"

	"github.com/mash/kioku/internal/model"
)

func (a *App) createProject(args []string) error {
	f := newFlagSet("project create", a.Err)
	a.descriptionFlag(f)
	var wikiLanguage *string
	f.Func("wiki-language", "Wiki language as a BCP 47 tag (defaults to en when omitted)", func(tag string) error {
		wikiLanguage = &tag
		return nil
	})
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || a.projectNamespace == "" {
		return usageError("kioku -n ORG/PROJECT project create [--description TEXT] [--wiki-language TAG]")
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
		return errors.New("working directory is already configured")
	}
	if err := a.preflightProjectStorage(); err != nil {
		return err
	}
	input := map[string]string{"name": a.projectNamespace}
	if wikiLanguage != nil {
		input["wiki_language"] = *wikiLanguage
	}
	var p model.Project
	if _, err := a.request("POST", "/api/projects", input, &p); err != nil {
		return err
	}
	return a.selectProject(p)
}
