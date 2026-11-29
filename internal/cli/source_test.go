package cli

import (
	"strings"
	"testing"
)

func TestRemovedSourceCommandsPointToPutAndWebViewer(t *testing.T) {
	for _, command := range []string{"add", "refresh", "list", "get"} {
		t.Run(command, func(t *testing.T) {
			// With no project or client, rejection must precede any API access.
			a := &App{cliLocale: cliLocale{language: "en"}}
			err := a.dispatch([]string{"source", command, "unused"})
			if err == nil || !strings.Contains(a.errorText(err), "unknown command") {
				t.Fatal("missing replacement guidance", err)
			}
			if strings.Contains(a.text("help", nil), "source "+command) {
				t.Fatal("removed command is advertised in help")
			}
		})
	}
}
