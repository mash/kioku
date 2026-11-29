package prompts

import "testing"

func TestRenderReplacesOnlyNamedPlaceholdersWithoutRescanning(t *testing.T) {
	const template = "{{p}} {{p_arg}} {{p}} {{unknown}} {{empty}} %s"
	vars := map[string]string{"p": "{{p_arg}}", "p_arg": "日本語 %d", "empty": ""}
	const want = "{{p_arg}} 日本語 %d {{p_arg}} {{unknown}}  %s"
	if got := Render(template, vars); got != want {
		t.Errorf("Render = %q, want %q", got, want)
	}
}
