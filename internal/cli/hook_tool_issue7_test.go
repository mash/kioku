package cli

import (
	"strings"
	"testing"
)

// Payload shape captured from Claude Code's toolUseResult for an Artifact publish (issue #7).
func TestIssue7PublishObjectResponse(t *testing.T) {
	const url = "https://claude.ai/artifact/4vXhKx4MbK7jH7fvEyr4qR"
	event := `{"hook_event_name":"PostToolUse","session_id":"s","cwd":"/x","tool_name":"Artifact",` +
		`"tool_input":{"file_path":"/tmp/issue7-probe.html","icon":"code"},` +
		`"tool_response":{"url":"` + url + `","path":"/tmp/issue7-probe.html","artifact_id":"1fc4c09f-7980-40c9-8d9e-f03241aa00ec","title":"Hook Probe Page","updated":false,"owned":true,"icon":"code","audience":"owner","seq":1,"version":"1796043368-3c6c","contract":"0.0.0","liveSubscription":"durable_arming"}}`
	var in hookToolEvent
	if err := decodeHookEvent(strings.NewReader(event), &in); err != nil {
		t.Fatal(err)
	}
	if got := toolHookSource(t.Context(), in); got != url {
		t.Fatalf("toolHookSource = %q, want %q (response=%s)", got, url, in.Response)
	}
}
