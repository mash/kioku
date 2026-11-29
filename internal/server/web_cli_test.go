package server

import (
	"strings"
	"testing"
)

func TestHomeProjectOnboardingUsesCurrentCLI(t *testing.T) {
	t.Parallel()
	f := setupWithWorker(t, false)
	session := f.login("empty@example.com")
	fixtureSQL(t, f, "DELETE FROM project_members")
	page := browserPage(t, f, "/", session).Body
	if !strings.Contains(page.String(), "kioku project create &lt;name&gt;") {
		t.Fatal("new users have no create instruction")
	}
	for _, removed := range []string{"kioku init", "kioku use", "kioku hook"} {
		if strings.Contains(page.String(), removed) {
			t.Fatalf("onboarding recommends removed command: %s", removed)
		}
	}
}
