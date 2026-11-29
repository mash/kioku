package cli

import (
	"fmt"
	"net/http"
)

func (a *App) setProjectLanguage(args []string) error {
	const command = "kioku project set --wiki-language TAG"
	f := newFlagSet("project set", a.Err)
	f.Usage = func() { _, _ = fmt.Fprintln(a.Err, usageError(command)) }
	tag := f.String("wiki-language", "", "Wiki language as a BCP 47 tag")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || f.NFlag() == 0 {
		return usageError(command)
	}
	path, err := a.projectPath()
	if err != nil {
		return err
	}
	if err := a.loadCredentials(); err != nil {
		return err
	}
	if a.Config.Token != "" {
		a.kind = credentialHuman
	}
	var result struct{}
	status, err := a.request(http.MethodPatch, path, map[string]string{"wiki_language": *tag}, &result)
	if err != nil {
		return fmt.Errorf("could not update Wiki language: %w. Check the setting in the Web UI or with GET /api/projects.", err) //nolint:staticcheck // Preserve the existing CLI wording.
	}
	if status == http.StatusNoContent {
		_, err := fmt.Fprintln(a.Out, "No changes.")
		return err
	}
	_, err = fmt.Fprintln(a.Out, "Run kioku generate --rewrite to rewrite all non-source pages. Until then, only new and updated pages use the new language.")
	return err
}
