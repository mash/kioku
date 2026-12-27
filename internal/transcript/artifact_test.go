package transcript

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestPublishedHTMLScope(t *testing.T) {
	f := File{Cwd: t.TempDir()}
	write := func(dir, name, body string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const body = "<h1>Test</h1>"
	const at = "2026-01-01T00:00:00Z"
	plan := write(f.Cwd, "plan.html", body)
	then := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(plan, then, then); err != nil {
		t.Fatal(err)
	}
	if got := f.publishedHTML("plan.html", plan, at); got != body {
		t.Fatal(got)
	}
	other := write(f.Cwd, "design.HTM", body)
	private := write(f.Cwd, "private.txt", body)
	outside := write(t.TempDir(), "plan.html", body)
	for _, path := range []string{other, outside, private} {
		if err := os.Chtimes(path, then, then); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.publishedHTML(other, other, at); got != body {
		t.Fatal(got)
	}
	for _, tc := range []struct{ input, reported, stamp string }{
		{plan, "", at}, {plan, other, at}, {outside, outside, at}, {private, private, at},
		{plan, plan, ""}, {plan, plan, "2024-01-01T00:00:00Z"},
	} {
		if got := f.publishedHTML(tc.input, tc.reported, tc.stamp); got != "" {
			t.Fatal(tc, got)
		}
	}
	dir := filepath.Join(f.Cwd, "child")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "plan.html")
	if err := os.Symlink(plan, link); err != nil {
		t.Fatal(err)
	}
	if got := f.publishedHTML(link, link, at); got != "" {
		t.Fatal(got)
	}
}
