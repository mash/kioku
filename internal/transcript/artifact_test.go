package transcript

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestArtifactPublish(t *testing.T) {
	const url = "https://claude.ai/artifact/plan"
	const metadata = `{"url":"https://claude.ai/artifact/plan","path":"/hidden","artifact_id":"hidden","title":"hidden","updated":false}`
	const line = `"Published Plan at https://claude.ai/code/artifact/plan (Version 1, version id v1)"`
	for _, tc := range []struct{ name, input, meta, body, want string }{
		{"structured", `{"action":"publish"}`, metadata, `"Published"`, url},
		{"object content", `{"action":"publish"}`, "null", metadata, url},
		{"implicit", `{"file_path":"plan.html"}`, metadata, `[]`, url},
		{"text", `{"action":"publish"}`, "null", line, "https://claude.ai/code/artifact/plan"},
		{"text metadata", `{"action":"publish"}`, line, `""`, "https://claude.ai/code/artifact/plan"},
		{"read", `{"action":"read"}`, metadata, `"read body"`, ""},
		{"error", `{"action":"publish"}`, metadata, `"Error: failed"`, ""},
		{"failed", `{"action":"publish"}`, `{"success":false,"url":"https://claude.ai/artifact/plan"}`, line, ""},
		{"conflicting", `{"action":"publish"}`, metadata, line, ""},
		{"host", `{"action":"publish"}`, `{"url":"https://claude.ai.example.org/artifact/plan"}`, `""`, ""},
		{"secret", `{"action":"publish"}`, `{"url":"https://claude.ai/artifact/plan?token=hidden"}`, `""`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture(t, `{"type":"assistant","uuid":"a","message":{"content":[{"type":"tool_use","id":"p","name":"Artifact","input":`+tc.input+`}]} }
{"type":"user","uuid":"b","toolUseResult":`+tc.meta+`,"message":{"content":[{"type":"tool_result","tool_use_id":"p","content":`+tc.body+`}]}}
`)
			f.Cursor = "a"
			d, err := f.Read(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(d)
			if strings.Contains(string(b), "hidden") {
				t.Fatal(string(b))
			}
			if tc.want != "" && (!d.Valid() || len(d.Events) != 1 || d.Events[0].SourceURL != tc.want || d.Events[0].Text != tc.want || d.Events[0].Call != "p") {
				t.Fatal(d)
			}
			if tc.want == "" && strings.Contains(string(b), "source_url") {
				t.Fatal(d)
			}
			if tc.name == "read" && (len(d.Events) != 1 || d.Events[0].Text != "read body") {
				t.Fatal(d)
			}
		})
	}
}

func TestArtifactPublishRequiresMatchingSuccessfulCall(t *testing.T) {
	f := fixture(t, `{"type":"assistant","uuid":"a","message":{"content":[{"type":"tool_use","id":"p","name":"Artifact","input":{"action":"publish"}},{"type":"tool_use","id":"q","name":"Other","input":{"action":"publish"}}]}}
{"type":"user","uuid":"b","toolUseResult":{"url":"https://claude.ai/artifact/wrong"},"message":{"content":[{"type":"tool_result","tool_use_id":"p","content":"done"},{"type":"tool_result","tool_use_id":"q","content":"other"}]}}
{"type":"user","uuid":"c","toolUseResult":{"url":"https://claude.ai/artifact/wrong"},"message":{"content":[{"type":"tool_result","tool_use_id":"q","content":"other"}]}}
{"type":"user","uuid":"d","toolUseResult":{"url":"https://claude.ai/artifact/wrong"},"message":{"content":[{"type":"tool_result","tool_use_id":"p","is_error":true,"content":"failed"}]}}
`)
	d, err := f.Read(t.Context())
	b, _ := json.Marshal(d)
	if err != nil || !d.Valid() || strings.Contains(string(b), "wrong") {
		t.Fatal(d, err)
	}
}
