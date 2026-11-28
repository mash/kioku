package server

import (
	"strings"
	"testing"
)

func TestHomeProjectOnboardingUsesCurrentCLI(t *testing.T) {
	t.Parallel()
	var page strings.Builder
	if err := homeTemplate.ExecuteTemplate(&page, "body", map[string]any{"LoggedIn": true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.String(), "kioku project create &lt;name&gt;") {
		t.Fatal("new users have no create instruction")
	}
	for _, removed := range []string{"kioku init", "kioku use", "kioku hook"} {
		if strings.Contains(page.String(), removed) {
			t.Fatalf("onboarding recommends removed command: %s", removed)
		}
	}
}
