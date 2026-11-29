package cli

import (
	"fmt"
	"net/http"
)

func (a *App) setProjectLanguage(args []string) error {
	const command = "kioku project set --wiki-language TAG"
	f := a.flags("project set", a.Err)
	f.Usage = func() { _, _ = fmt.Fprintln(a.Err, a.text("usage", messageArgs{"Command": command})) }
	tag := f.String("wiki-language", "", a.text("flag.wiki_language", nil))
	if err := parseFlags(f, args); err != nil {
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
	var result struct {
		WikiLanguage string `json:"wiki_language"`
	}
	status, err := a.request(http.MethodPatch, path, map[string]string{"wiki_language": *tag}, &result)
	if err != nil {
		return &cliMessageError{key: "project.set_failed", cause: err}
	}
	if status == http.StatusNoContent {
		_, err := fmt.Fprintln(a.Out, a.text("project.no_changes", nil))
		return err
	}
	_, err = fmt.Fprintln(a.Out, a.text("project.language_saved", messageArgs{"Tag": result.WikiLanguage}))
	return err
}
