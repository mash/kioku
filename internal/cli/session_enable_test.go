package cli

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionEnable(t *testing.T) {
	f := newAccountFixture(t)
	f.bind("org/one")
	t.Setenv("CODEX_THREAD_ID", "chat")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	path := mustSessionPath(t, "chat")
	in := sessionHookInput{SessionID: "chat", Transcript: filepath.Join(t.TempDir(), "rollout.jsonl")}
	rememberTranscript(path, in.Transcript)
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(in.Transcript, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) *sessionState {
		t.Helper()
		if _, stderr, err := f.run(args...); err != nil || stderr != "" {
			t.Fatal(args, stderr, err)
		}
		s, err := readSession(path, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	initial := run("--account", "one", "session", "select")
	f.checkCalls("one /api/projects/org/one/snapshot")
	const before = `{"type":"response_item","payload":{"id":"pending","type":"message","role":"user","content":"unsent"}}
`
	write(before)
	run("session", "disable")
	const paused = before + `{"type":"response_item","payload":{"id":"private","type":"message","role":"user","content":"private"}}
{"type":"response_item","payload":{"type":"function_call","call_id":"read","name":"read","arguments":"{}"}}
`
	write(paused)
	for _, opt := range [][]string{{"-n", "org/two"}, {"--server", "https://other.example"}, {"--account", "two"}, {"-C", t.TempDir()}} {
		if _, _, err := runProjectCLI(append(opt, "session", "enable")...); err == nil {
			t.Fatal("enabled with a conflicting destination", opt)
		}
	}
	s := run("session", "enable")
	if s.Disabled || s.Boundary != "function_call-read" || s.Segment == "" || s.EnabledAt.IsZero() ||
		s.Namespace != initial.Namespace || s.AccountID != initial.AccountID || s.Path != initial.Path || !s.LastPullAt.Equal(initial.LastPullAt) {
		t.Fatal(s)
	}
	f.checkCalls() // enable is local
	base := "one /api/projects/org/one/sessions/" + s.Segment
	const after = paused + `{"type":"response_item","payload":{"type":"function_call_output","call_id":"read","output":"private result"}}
{"type":"response_item","timestamp":"2000-01-01T00:00:00Z","payload":{"id":"late","type":"message","role":"user","content":"delayed private record"}}
{"type":"response_item","payload":{"id":"next","type":"message","role":"user","content":"public"}}
`
	write(after)
	if _, _, err := f.run("session", "enable"); err == nil {
		t.Fatal("duplicate enable must not move the boundary")
	}
	restoreSelection(sessionHookInput{SessionID: "chat", Source: "compact"}, time.Now())
	same := run("--account", "one", "session", "select")
	if same.Boundary != s.Boundary || same.Segment != s.Segment || !same.EnabledAt.Equal(s.EnabledAt) {
		t.Fatal(same)
	}
	if err := uploadDelta(in, same); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects/org/one/snapshot", base+"/cursor", base+"/append")
	const more = after + `{"type":"response_item","payload":{"id":"later","type":"message","role":"assistant","content":"also public"}}
`
	write(more)
	if err := uploadDelta(in, same); err != nil {
		t.Fatal(err)
	}
	f.checkCalls(base+"/cursor", base+"/append")
	run("session", "disable")
	again := run("session", "enable")
	if again.Segment == s.Segment || again.Boundary != "later" {
		t.Fatal(again)
	}
	if err := uploadDelta(in, again); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects/org/one/sessions/" + again.Segment + "/cursor")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.uploads) != 2 {
		t.Fatal(f.uploads)
	}
	first, second := f.uploads[0], f.uploads[1]
	if first.Base != "" || len(first.Context) != 0 || len(first.Events) != 1 || first.Events[0].Text != "public" ||
		second.Base != "next" || len(second.Context) != 1 || second.Context[0].Text != "public" ||
		len(second.Events) != 1 || second.Events[0].Text != "also public" {
		t.Fatal(f.uploads)
	}
}

func TestSessionEnableRequiresBoundary(t *testing.T) {
	f := newAccountFixture(t)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "chat")
	path := mustSessionPath(t, "chat")
	reject := func(extra ...string) {
		t.Helper()
		if _, _, err := f.run(append([]string{"session", "enable"}, extra...)...); err == nil {
			t.Fatal("enabled without valid consent boundary")
		}
		if s, err := readSession(path, time.Now()); err != nil || !s.Disabled {
			t.Fatal(s, err)
		}
	}
	if _, _, err := f.run("session", "disable"); err != nil {
		t.Fatal(err)
	}
	reject() // no selection
	f.bind("org/one")
	if _, _, err := f.run("--account", "one", "session", "select"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects/org/one/snapshot")
	reject() // no hook
	log := filepath.Join(t.TempDir(), "chat.jsonl")
	rememberTranscript(path, log)
	reject() // missing file
	for _, body := range []string{"", "{}\n", "{\n", "{\"type\":\"user\",\"uuid\":\"cut\"}\n{", "{\"type\":\"user\",\"uuid\":\"cut\",\"sessionId\":\"other\"}\n"} {
		if err := os.WriteFile(log, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		reject()
	}
	if err := os.WriteFile(log, []byte(`{"type":"user","uuid":"cut"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	reject("extra")
	if _, _, err := runProjectCLI("session", "enable"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls()
}
