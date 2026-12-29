package transcript

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, data string) File {
	t.Helper()
	f := File{Session: "session-1", Path: filepath.Join(t.TempDir(), "session-1.jsonl")}
	if err := os.WriteFile(f.Path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return f
}
func TestClaudeDelta(t *testing.T) {
	f := fixture(t, `{"type":"user","uuid":"prior","message":{"content":"previous"}}
{"type":"assistant","uuid":"call","message":{"content":[{"type":"tool_use","id":"a","name":"mcp__notion__fetch","input":{"url":"https://example.com/n"}}]}}
{"type":"user","uuid":"read","toolUseResult":[{"type":"text","text":"hidden metadata"}],"message":{"content":[{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"release in April"},{"type":"image","data":"hidden"}]}]}}
{"type":"assistant","uuid":"private","message":{"content":[{"type":"tool_use","id":"b","name":"Read","input":{"file_path":"/tmp/.env"}}]}}
{"type":"user","uuid":"secret","message":{"content":[{"type":"tool_result","tool_use_id":"b","content":"hidden"}]}}
{"type":"user","uuid":"summary","isCompactSummary":true,"message":{"content":"context"}}
{"type":"assistant","uuid":"final","message":{"content":[{"type":"thinking","thinking":"hidden"},{"type":"text","text":"token=hidden done"}]}}
`+strings.Repeat("x", 280000))
	f.Cursor = "prior"
	d, err := f.Read(t.Context())
	if err != nil || !d.Valid() || len(d.Context) != 1 || len(d.Events) != 4 || d.Events[1].Text != "release in April" || d.Events[2].Kind != "summary" || d.Last != "final" {
		t.Fatal(d, err)
	}
	raw, _ := json.Marshal(d)
	if strings.Contains(string(raw), "hidden") {
		t.Fatal(string(raw))
	}
	f.Cursor = d.Last
	again, err := f.Read(t.Context())
	if err != nil || len(again.Events) != 0 {
		t.Fatal(again, err)
	}
	f.Cursor = "missing"
	f.Boundary = "call"
	d, err = f.Read(t.Context())
	if err != nil || len(d.Context) != 0 || len(d.Events) != 1 || d.Events[0].ID != "final" {
		t.Fatal(d, err)
	}
	f.Boundary = "missing-boundary"
	if _, err = f.Read(t.Context()); err == nil {
		t.Fatal("missing fork boundary accepted")
	}
}
func TestCodexTextOnly(t *testing.T) {
	f := fixture(t, `{"type":"response_item","payload":{"id":"a","type":"message","role":"developer","content":[{"type":"input_text","text":"hidden"}]}}
{"type":"response_item","payload":{"id":"b","type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}
{"type":"response_item","payload":{"id":"c","type":"function_call","call_id":"read","name":"fetch","arguments":"{}"}}
{"type":"response_item","payload":{"id":"d","type":"function_call_output","call_id":"read","output":"Notion text"}}
{"type":"response_item","payload":{"id":"e","type":"message","role":"assistant","content":[{"type":"output_text","text":"done"}]}}
`)
	d, err := f.Read(t.Context())
	if err != nil || !d.Valid() || len(d.Events) != 4 || d.Last != "e" || d.Events[2].Text != "Notion text" {
		t.Fatal(d, err)
	}
	f.Cursor = "c"
	d, err = f.Read(t.Context())
	if err != nil || len(d.Events) != 2 || d.Events[0].Text != "Notion text" {
		t.Fatal(d, err)
	}
}
func TestPersistedResultAndChild(t *testing.T) {
	f := fixture(t, "")
	for _, name := range []string{"tool-results", "subagents"} {
		if err := os.MkdirAll(filepath.Join(filepath.Dir(f.Path), f.Session, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(filepath.Dir(f.Path), f.Session)
	path := filepath.Join(dir, "tool-results", "a.txt")
	if err := os.WriteFile(path, []byte("full"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := f.external("<persisted-output>\nSaved to " + path + "\npreview"); got != "full" {
		t.Fatal(got)
	}
	if got := f.external("<persisted-output>\nSaved to /etc/hosts\n"); got != "" {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(dir, "subagents", "agent-b.jsonl"), []byte(`{"type":"assistant","uuid":"d","message":{"content":"child evidence"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.Path, []byte(`{"type":"user","uuid":"c","message":{"content":"parent"},"toolUseResult":{"status":"completed","agentId":"b"}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := f.Read(t.Context())
	if err != nil || !d.Valid() || len(d.Events) != 2 || d.Events[1].Agent != "b" || d.Last != "c" {
		t.Fatal(d, err)
	}
}

func TestSessionSecretFiltering(t *testing.T) {
	for _, s := range []string{
		"authorization: Bearer hiddenVALUE", "kioku_code.hiddenVALUE", "kioku_session=hiddenVALUE",
		`{"cmd":"'/bin/kioku' agent login hiddenVALUE"}`, `{"cmd":"cat \"/tmp/.env\" hiddenVALUE"}`,
		`{"cmd":"echo {\"password\":\"hiddenVALUE\"}"}`,
		"https://example.com/doc?X-Amz-Signature=hiddenVALUE", "kioku_agent.hiddenVALUE.token",
	} {
		if got := clean(s, ""); strings.Contains(got, "hiddenVALUE") {
			t.Errorf("failed to filter %q", s)
		}
	}
	const quoted = `{"cmd":"echo \"test\""}`
	if got := clean(quoted, ""); got != quoted {
		t.Fatal(got)
	}
}

func TestSessionLocalReadKey(t *testing.T) {
	f := fixture(t, "")
	f.Cwd = filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(filepath.Join(f.Cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	events := []Event{
		{Kind: "input", Tool: "Read", Call: "1", Text: `{"file_path":"docs/ref.md"}`},
		{Kind: "result", Call: "1", Text: "before"},
		{Kind: "input", Tool: "Read", Call: "2", Text: `{"file_path":"docs/ref.md"}`},
		{Kind: "result", Call: "2", Text: "after"},
		{Kind: "input", Tool: "Read", Call: "3", Text: `{"file_path":"/non-repo/file.md"}`},
		{Kind: "result", Call: "3", Text: "abc"},
	}
	f.localKeys(events)
	if !strings.HasPrefix(events[1].SourceURL, "kioku:local/") || events[1].SourceURL != events[3].SourceURL || !strings.HasPrefix(events[5].SourceURL, "kioku:local/ba7816bf8f01cfea") {
		t.Fatal(events)
	}
}

func TestSessionRejectsExternalLink(t *testing.T) {
	f := fixture(t, "hidden")
	dir := filepath.Join(filepath.Dir(f.Path), f.Session, "tool-results")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "out.txt")
	if err := os.Symlink(f.Path, path); err != nil {
		t.Fatal(err)
	}
	if f.external("<persisted-output>\nSaved to "+path+"\n") != "" {
		t.Fatal("symlink followed")
	}
}

func TestSessionRejectsMismatchedHistory(t *testing.T) {
	f := fixture(t, `{"type":"user","uuid":"a","sessionId":"elsewhere","message":{"content":"other"}}
`)
	if _, err := f.Read(t.Context()); err == nil {
		t.Fatal("accepted a different session")
	}
}

func TestCodexSwitchBoundary(t *testing.T) {
	const prefix = `{"type":"response_item","payload":{"id":"a","type":"message","role":"user","content":[{"type":"input_text","text":"old message"}]}}
{"type":"response_item","payload":{"id":"b","type":"function_call","call_id":"read","name":"fetch","arguments":"{}"}}
`
	f := fixture(t, prefix)
	cut, err := LatestID(t.Context(), f.Path, f.Session)
	if err != nil || cut != "b" {
		t.Fatal(cut, err)
	}
	f.Boundary = cut
	if err := os.WriteFile(f.Path, []byte(prefix+`{"type":"response_item","payload":{"id":"c","type":"function_call_output","call_id":"read","output":"private result"}}
{"type":"response_item","payload":{"id":"d","type":"message","role":"assistant","content":[{"type":"output_text","text":"new"}]}}
{"incomplete":`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LatestID(t.Context(), f.Path, f.Session); err == nil {
		t.Fatal("partial record at switch")
	}
	d, err := f.Read(t.Context())
	if err != nil || len(d.Events) != 1 || d.Events[0].Text != "new" || len(d.Context) != 0 {
		t.Fatal(d, err)
	}
}

// These are the old capture queue failure modes. A Stop consumes actual tool
// results in one delta, without running a second MCP client or fetching links.
func TestSessionToolEvidence(t *testing.T) {
	f := fixture(t, "")
	dir := filepath.Join(filepath.Dir(f.Path), f.Session, "tool-results")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "long.txt")
	long := strings.Repeat("資料の本文です。\n", 52000) + "end of document"
	if err := os.WriteFile(path, []byte(long), 0600); err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(log)
	calls := []struct {
		id, tool string
		input    map[string]any
		result   string
	}{
		{"first", "mcp__artifacts__read_artifact", map[string]any{"slug": "plan", "offset": 0, "limit": 100}, "first part"},
		{"second", "mcp__artifacts__read_artifact", map[string]any{"slug": "plan", "offset": 100}, "second part"},
		{"cached", "mcp__gmail__get_thread", map[string]any{"id": "thread"}, "<persisted-output>\nSaved to " + path + "\npreview only"},
		{"issue", "Bash", map[string]any{"command": "gh issue view 42 --repo example/private"}, "private issue text"},
		{"pr", "Bash", map[string]any{"command": "gh pr view 33 --repo example/private"}, "private pull request text"},
	}
	for _, c := range calls {
		if err := enc.Encode(map[string]any{"type": "assistant", "uuid": c.id, "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": c.id, "name": c.tool, "input": c.input}}}}); err != nil {
			t.Fatal(err)
		}
		if err := enc.Encode(map[string]any{"type": "user", "uuid": c.id + "-result", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": c.id, "content": c.result}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := f.Read(t.Context())
	if err != nil || !d.Valid() || len(d.Events) != 2*len(calls) {
		t.Fatal(err, len(d.Events))
	}
	for i, c := range calls {
		input, output := d.Events[2*i], d.Events[2*i+1]
		want := c.result
		if c.id == "cached" {
			want = long
		}
		if input.Tool != c.tool || input.Call != c.id || output.Call != c.id || output.Text != want {
			t.Fatalf("missing evidence for %s (got %d bytes)", c.id, len(output.Text))
		}
	}
}

func TestCodexDocumentCalls(t *testing.T) {
	f := fixture(t, `{"type":"response_item","payload":{"type":"function_call","namespace":"mcp__notion","name":"fetch","call_id":"c","arguments":"{\"url\":\"https://example.org/doc\"}"}}
{"type":"response_item","payload":{"type":"function_call_output","call_id":"c","output":[{"type":"input_text","text":"actual text"},{"type":"input_image","image_url":"hidden"}]}}
{"type":"response_item","payload":{"type":"custom_tool_call","name":"exec","call_id":"shell","input":"gh issue view 1 -R example/repo"}}
{"type":"response_item","payload":{"type":"custom_tool_call_output","call_id":"shell","output":"issue text"}}
`)
	d, err := f.Read(t.Context())
	if err != nil || !d.Valid() || len(d.Events) != 4 || d.Events[0].Tool != "mcp__notion.fetch" || d.Events[1].Text != "actual text" || d.Events[3].Text != "issue text" {
		t.Fatal(d, err)
	}
	f.Cursor = d.Events[0].ID
	after, err := f.Read(t.Context())
	if err != nil || !after.Valid() || len(after.Events) != 3 || after.Events[0] != d.Events[1] {
		t.Fatal(after, err)
	}
	f.Boundary, f.Cursor = f.Cursor, ""
	after, err = f.Read(t.Context())
	if err != nil || !after.Valid() || len(after.Events) != 2 || after.Events[0] != d.Events[2] {
		t.Fatal(after, err)
	}
}

func TestCodexWebReferences(t *testing.T) {
	f := fixture(t, `{"type":"response_item","payload":{"id":"a","type":"web_search_call","status":"completed","action":{"type":"open_page","url":"https://example.org/page"},"encrypted_content":"hidden"}}
{"type":"response_item","payload":{"id":"b","type":"web_search_call","status":"completed","action":{"type":"find_in_page","url":"https://example.org/doc","pattern":"hidden"}}}
{"type":"response_item","payload":{"id":"c","type":"web_search_call","status":"completed","action":{"type":"search","query":"hidden"}}}
{"type":"response_item","payload":{"id":"d","type":"web_search_call","status":"completed","action":{"type":"open_page","url":"https://example.org/doc?signature=hidden"}}}
{"type":"response_item","payload":{"id":"e","type":"web_search_call","status":"completed","action":{"type":"open_page","url":"https://hidden@example.org/doc"}}}
{"type":"response_item","payload":{"id":"f","type":"web_search_call","status":"failed","action":{"type":"open_page","url":"https://example.org/hidden"}}}
`)
	d, err := f.Read(t.Context())
	b, _ := json.Marshal(d)
	if err != nil || !d.Valid() || len(d.Events) != 2 || d.Events[0].SourceURL != "https://example.org/page" || d.Events[1].SourceURL != "https://example.org/doc" || strings.Contains(string(b), "hidden") {
		t.Fatal(d, err)
	}
}

func TestEnabledSessionChildHistory(t *testing.T) {
	f := fixture(t, `{"type":"user","uuid":"cut","message":{"content":"private"}}
{"type":"user","uuid":"summary","isCompactSummary":true,"message":{"content":"private summary"}}
{"type":"user","uuid":"parent","message":{"content":"public"},"toolUseResult":{"status":"completed","agentId":"b"}}
`)
	f.Boundary = "cut"
	f.NotBefore = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	dir := filepath.Join(filepath.Dir(f.Path), f.Session, "subagents")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const child = `{"type":"user","uuid":"old","timestamp":"2025-12-31T23:59:59Z","message":{"content":"private"}}
{"type":"user","uuid":"unknown","message":{"content":"private"}}
{"type":"assistant","uuid":"new","timestamp":"2026-01-01T00:00:01Z","message":{"content":"safe"}}
`
	if err := os.WriteFile(filepath.Join(dir, "agent-b.jsonl"), []byte(child), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := f.Read(t.Context())
	if err != nil || !d.Valid() || len(d.Events) != 2 || d.Events[0].ID != "parent" || d.Events[1].ID != "new" {
		t.Fatal(d, err)
	}
}
