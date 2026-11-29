package cli

import (
	"fmt"
	"strings"
)

func (a *App) open() error {
	p, err := a.projectPath()
	if err != nil {
		return err
	}
	target := a.Config.Server + strings.TrimPrefix(p, "/api")
	if a.Config.Namespace != "" {
		target = a.Config.Server + "/" + a.Config.Namespace
	}
	if _, err := browserOrigin(a.Config.Server, target); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(a.Out, target)
	if err := openBrowser(a.Config.Server, target); err != nil {
		_, _ = fmt.Fprintln(a.Err, a.text("open.browser_failed", messageArgs{"Detail": a.errorText(err)}))
	}
	return nil
}
