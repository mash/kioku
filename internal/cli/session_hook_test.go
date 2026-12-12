package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPluginSeparatesEnglishModelContextFromEnglishNotices(t *testing.T) {
	for _, locale := range []string{"en_US.UTF-8", "ja_JP.UTF-8"} {
		t.Run(locale, func(t *testing.T) {
			home := sessionTestEnv(t)
			t.Setenv("LC_ALL", locale)
			a := projectEntryApp(t)
			a.AuthDir = filepath.Join(home, ".config/kioku/auth")
			a.Config.Namespace = "org/p"
			if err := a.addProjectEntry(a.Config.Server, a.Config.Namespace, a.Dir, nil); err != nil {
				t.Fatal(err)
			}
			run := func(source string) string {
				t.Helper()
				input := strings.NewReader(`{"session_id":"session-1","hook_event_name":"SessionStart","source":"` + source + `"}`)
				var out, stderr bytes.Buffer
				app := &App{Out: &out, Err: &stderr}
				if err := app.sessionHook([]string{"--prompts", "../../prompts"}, input); err != nil || stderr.Len() != 0 {
					t.Fatal(err, stderr.String())
				}
				return out.String()
			}
			if got := run("startup"); !strings.Contains(got, "Keep any project already selected") || json.Valid([]byte(got)) {
				t.Fatal("expected English plain text:", got)
			}
			if err := os.MkdirAll(a.metadataDir(), 0700); err != nil {
				t.Fatal(err)
			}
			now := time.Now()
			if err := updateSession("session-1", now, func(*sessionState) (*sessionState, bool) {
				return &sessionState{Server: a.Config.Server, Namespace: a.Config.Namespace, Mode: "local", Path: a.Dir}, true
			}); err != nil {
				t.Fatal(err)
			}
			var result struct {
				Hook struct {
					Event string `json:"hookEventName"`
					Text  string `json:"additionalContext"`
				} `json:"hookSpecificOutput"`
				Notice string `json:"systemMessage"`
			}
			got := run("resume")
			if err := json.Unmarshal([]byte(got), &result); err != nil {
				t.Fatal(err, got)
			}
			if result.Hook.Event != "SessionStart" || !strings.Contains(result.Hook.Text, "pull not yet run") ||
				result.Notice != "" {
				t.Fatal(got)
			}
		})
	}
}

func TestHookModelContextPreservesExactOutput(t *testing.T) {
	project := projectEntry{Namespace: "org/project", Triggers: []string{"tesla", "車両"}}
	projects := []projectEntry{project}
	hints := map[string][]projectHint{projectKey(project): {{text: "cwd .kioku/config"}, {text: "trigger word(s) 車両", trigger: true}}}
	const kioku = "'/path to/kioku'"
	for _, tc := range []struct {
		hints map[string][]projectHint
		limit int
		want  string
	}{
		{nil, 0, "- org/project: (no description) [trigger words: tesla, 車両]"},
		{hints, 0, "- org/project: (no description) [hint: cwd .kioku/config] [hint: trigger word(s) 車両]"},
		{hints, 70, "… 1 more. Run '/path to/kioku' session list to see all projects."},
	} {
		if got := renderProjectList(kioku, projects, tc.hints, tc.limit); got != tc.want {
			t.Errorf("renderProjectList = %q, want %q", got, tc.want)
		}
	}
	s := &sessionState{
		Namespace: project.Namespace, Mode: "local", Server: defaultServer, Path: "/path \"to\"/資料\n{{pull}}",
		LastPullAt: time.Date(2026, 11, 29, 12, 34, 56, 0, time.UTC),
	}
	const prefix = `Kioku: org/project (local, server=https://kioku.magicians.ee, P="/path \"to\"/資料\n{{pull}}", `
	for _, tc := range []struct {
		result sessionPullResult
		suffix string
	}{
		{sessionPullNone, "pull not yet run). Keep the selection. Run the first pull and read the Wiki."},
		{sessionPullPending, "background pull in progress). Let the background pull finish instead of starting another. Report the Wiki as loaded only after reading the relevant current pages."},
		{sessionPullFailure, "pull 2026-11-29T12:34:56Z failed). The last pull failed. Treat the local copy as outdated and follow the recovery steps in the kioku skill."},
		{sessionPullSuccess, "pull 2026-11-29T12:34:56Z succeeded). Keep the selection. No need to pull again."},
	} {
		s.LastPullResult = tc.result
		if got, want := sessionContext(s), prefix+tc.suffix; got != want {
			t.Errorf("sessionContext(%q) = %q, want %q", tc.result, got, want)
		}
	}
	const path = "/path to/資料.md"
	const header = "# " + path + "\n"
	const tail = "\n… (Truncated at the 10,000-character limit. Read " + path + " for the rest.)\nNext"
	page := entryFile{Path: path, Body: "概要"}
	want := header + "概要" + tail
	page.Truncated = true
	if got := fitEntry([]entryFile{page}, "Next", contextLimit); got != want {
		t.Errorf("fitEntry with a pre-truncated file = %q, want %q", got, want)
	}
	page.Truncated = false
	page.Body += strings.Repeat("長", contextLimit)
	if got := fitEntry([]entryFile{page}, "Next", len([]rune(want))); got != want {
		t.Errorf("fitEntry with a size limit = %q, want %q", got, want)
	}
}

func TestSessionHookOversizedInputIsSilent(t *testing.T) {
	sessionTestEnv(t)
	a := &App{Config: Config{Server: defaultServer, Namespace: "org/p"}, Dir: "/work/p"}
	a.recordSessionPull(nil)
	path := mustSessionPath(t, "session-1")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	prefix := `{"session_id":"session-1","hook_event_name":"UserPromptSubmit","prompt":"https://example.com/doc"}`
	// The prefix alone is valid JSON. Truncating the invalid tail must not turn
	// an oversized malformed input into hook output.
	input := prefix + strings.Repeat(" ", (8<<20)-len(prefix)) + "{"
	var out, stderr bytes.Buffer
	a.Out, a.Err = &out, &stderr
	if err := a.sessionHook([]string{"--prompts", "../../prompts"}, strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || stderr.Len() != 0 {
		t.Error("oversized input emitted output")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("oversized input changed state")
	}
}

func TestReadHookPromptPreservesEmptyMissingAndSymlinkBehavior(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "empty.txt"), []byte(" \n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := readHookPrompt(dir, "empty.txt"); got != "" || err != nil {
		t.Fatal("empty template must remain readable", got, err)
	}
	if _, err := readHookPrompt(dir, "missing.txt"); !os.IsNotExist(err) {
		t.Fatal("missing template must remain distinguishable", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "target.txt"), []byte("  context\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target.txt", filepath.Join(dir, "linked.txt")); err != nil {
		t.Fatal(err)
	}
	if got, err := readHookPrompt(dir, "linked.txt"); got != "context" || err != nil {
		t.Fatal("readable symlink must still work", got, err)
	}
}

func TestHookUnreadableStateStillOffersCandidates(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses filesystem permissions")
	}
	home := sessionTestEnv(t)
	a := &App{Config: Config{Server: defaultServer, Namespace: "org/p"}, Dir: "/work/p"}
	a.recordSessionPull(nil)
	writeHookFixture(t, filepath.Join(home, ".config/kioku/projects.json"), projectsFile{Projects: []projectEntry{
		{Server: defaultServer, Namespace: "org/p", Path: "/work/p"},
	}})
	path := mustSessionPath(t, "session-1")
	if err := os.Chmod(path, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	got := runPromptHook(t, map[string]any{"session_id": "session-1", "hook_event_name": "UserPromptSubmit", "prompt": "続けて"})
	if got != testCandidateHeader(defaultServer)+"\n- org/p: (no description)" {
		t.Fatal(got)
	}
}

func mustSessionPath(t *testing.T, s string) string {
	t.Helper()
	p, e := sessionPath(s)
	if e != nil {
		t.Fatal(e)
	}
	return p
}

func TestSessionRestoreBoundaries(t *testing.T) {
	sessionTestEnv(t)
	now := time.Now()
	for _, source := range []string{"resume", "compact", "fork"} {
		restoreSelection(sessionHookInput{SessionID: source, Source: source}, now)
		s, err := readSession(mustSessionPath(t, source), now)
		if err != nil || !s.Disabled {
			t.Fatal(source, s, err)
		}
	}
	if err := saveSession("parent", now, sessionTestState(now)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "fork.jsonl")
	data := `{"type":"user","uuid":"cut","message":{"content":"before"},"forkedFrom":{"sessionId":"parent","messageUuid":"cut"}}
{"type":"user","uuid":"after","message":{"content":"new"}}
`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"fork-enabled", "fork-disabled"} {
		if id == "fork-disabled" {
			if err := disable("parent", now); err != nil {
				t.Fatal(err)
			}
		}
		for _, source := range []string{"fork", "compact", "resume"} {
			restoreSelection(sessionHookInput{SessionID: id, Source: source, Transcript: path}, now)
			s, err := readSession(mustSessionPath(t, id), now)
			if err != nil || s.Namespace != "org/p" || s.Boundary != "cut" || s.Disabled != (id == "fork-disabled") {
				t.Fatal(id, s, err)
			}
		}
		other := sessionTestState(now)
		other.Namespace = "org/other"
		if err := saveSession(id, now, other); err == nil {
			t.Fatal("changed session destination")
		}
	}
}
