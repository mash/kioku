package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestIsMCPWriteTool(t *testing.T) {
	for name, want := range map[string]bool{
		"mcp__claude_ai_Notion__notion-create-pages": true,
		"mcp__Notion__notion-update-page":            true,
		"mcp__Google_Drive__create_file":             true,
		"mcp__Google_Drive__uploadFile":              true,
		"mcp__Figma__add_code_connect_map":           true,
		"mcp__Notion__notion-fetch":                  false,
		"mcp__Google_Drive__trash_file":              false,
		"mcp__Notion__notion-delete-pages":           false,
		"mcp__Slack__slack_send_message":             false,
		"mcp__plugin_kioku_kioku__source_put":        false,
		"Artifact":                                   false,
		"Write":                                      false,
	} {
		if got := isMCPWriteTool(name); got != want {
			t.Errorf("%s: %v want %v", name, got, want)
		}
	}
}

func TestCreatedFields(t *testing.T) {
	for _, tc := range []struct {
		response string
		want     map[string]string
	}{
		// Built-in tool object: only identifiers and HTTPS URLs are kept.
		{`{"url":"https://claude.ai/artifact/a","path":"/tmp/x.html","artifact_id":"u1","title":"T","version":"1-a","seq":1}`,
			map[string]string{"url": "https://claude.ai/artifact/a", "artifact_id": "u1"}},
		// MCP content blocks with JSON text; shallower fields win.
		{`[{"type":"text","text":"{\"id\":\"top\",\"parent\":{\"id\":\"deep\",\"page_id\":\"p\"},\"webViewLink\":\"https://docs.google.com/d/1\"}"}]`,
			map[string]string{"id": "top", "page_id": "p", "webViewLink": "https://docs.google.com/d/1"}},
		// A URL inside plain text is used only when no url field exists.
		{`[{"type":"text","text":"Saved to https://example.com/doc/1."}]`, map[string]string{"url": "https://example.com/doc/1"}},
		{`{"url":"http://example.com","link":"javascript:x","fileId":7}`, map[string]string{"fileId": "7"}},
		{`{"ok":true,"message":"done"}`, map[string]string{}},
		{`not json`, nil},
	} {
		got := createdFields(json.RawMessage(tc.response))
		if len(got) != len(tc.want) {
			t.Errorf("%s: %v want %v", tc.response, got, tc.want)
			continue
		}
		for k, v := range tc.want {
			if got[k] != v {
				t.Errorf("%s: %v want %v", tc.response, got, tc.want)
			}
		}
	}
}

func TestCreatedSourceLimits(t *testing.T) {
	big := `{`
	for i := range 20 {
		big += `"f` + strings.Repeat("x", i) + `_id":"` + strings.Repeat("v", 400) + `",`
	}
	big += `"url":"https://example.com/a"}`
	src := createdSource("mcp__s__create_doc", json.RawMessage(big))
	if src == "" || len(src) > maxCaptureSourceBytes {
		t.Fatal(len(src), src)
	}
	if _, err := parseCaptureSource(src); err != nil {
		t.Fatal(err)
	}
}

func TestParseCreatedSource(t *testing.T) {
	good := createdSource("mcp__Notion__notion-create-pages", json.RawMessage(`{"id":"p","url":"https://www.notion.so/p"}`))
	if _, err := parseCaptureSource(good); err != nil {
		t.Fatal(good, err)
	}
	for _, bad := range []string{
		`created:{"response":{"id":"p"},"tool":"mcp__Notion__notion-fetch"}`,
		`created:{"response":{"id":"p"},"tool":"Write"}`,
		`created:{"response":{},"tool":"Artifact"}`,
		`created:{"response":{"title":"x"},"tool":"Artifact"}`,
		`created:{"response":{"url":"http://claude.ai/artifact/a"},"tool":"Artifact"}`,
		`created:{"tool":"Artifact","response":{"url":"https://claude.ai/artifact/a"}}`,
		`created: {"response":{"url":"https://claude.ai/artifact/a"},"tool":"Artifact"}`,
	} {
		if _, err := parseCaptureSource(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
	if _, err := parseQueueRow("2026-11-30\t"+good+"\t0\tqueued\t", true); err != nil {
		t.Fatal(err)
	}
	if captureNeedsFetch(good) || captureSourceTool(good) != "mcp__Notion__notion-create-pages" {
		t.Fatal(captureNeedsFetch(good), captureSourceTool(good))
	}
}

func TestCaptureGuardReadsCreatedSources(t *testing.T) {
	const artifact = "https://claude.ai/artifact/a"
	tmp := t.TempDir()
	rows := []queueRow{
		{Source: createdSource("Artifact", json.RawMessage(`{"url":"`+artifact+`","artifact_id":"u"}`))},
		{Source: createdSource("mcp__Notion__notion-create-pages", json.RawMessage(`{"id":"p"}`))},
	}
	allow := func(name, input string) bool {
		return allowCaptureTool(hookToolEvent{Name: name, Input: json.RawMessage(input)}, tmp, rows)
	}
	if !allow("Artifact", `{"action":"read","url":"`+artifact+`"}`) {
		t.Error("Artifact read of a created URL denied")
	}
	if allow("Artifact", `{"action":"read","url":"https://claude.ai/artifact/other"}`) {
		t.Error("Artifact read of another URL allowed")
	}
	if allow("Artifact", `{"action":"publish","url":"`+artifact+`"}`) {
		t.Error("Artifact publish allowed")
	}
	if !allow("mcp__Notion__notion-fetch", `{"id":"p"}`) {
		t.Error("same-server read denied")
	}
	if allow("mcp__Notion__notion-create-pages", `{"pages":[]}`) || allow("mcp__Slack__slack_read_thread", `{}`) {
		t.Error("write or other-server tool allowed")
	}
	tools := captureAllowedTools("/bin/kioku", "/bin/kioku -C /tmp -n org/p", tmp, rows)
	if !slices.Contains(tools, "mcp__Notion__*") {
		t.Error(tools)
	}
}
