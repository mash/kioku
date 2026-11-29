package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const listHeaderText = "Kioku: No project selected. Prefer the namespace in the user's first message. If it is not listed, run %[2]s -n <namespace> session select. If none is specified, check each description. If exactly one candidate fits, run %[1]s -n <namespace> session select. For a [server: …] line, use %[1]s --server <server> -n <namespace> session select. If you cannot decide, find the namespace with \"general\": true in %[2]s project list and select it with %[2]s -n <namespace> session select. If selection fails, follow the recovery steps in the kioku skill. A [hint: trigger word(s) …] shows words matched in the message or branch name."
const turnRuleText = "Kioku: %[1]s (Wiki: %[2]s/wiki/, entry: index.md). Search here with grep when investigating. PostToolUse adds sources from eligible tool calls to the queue. A queue entry does not mean the server accepted the source."
const failedPullText = "The last pull failed. Treat the local copy as outdated and follow the recovery steps in the kioku skill."
const startHookText = "Kioku: Keep any project already selected in this conversation. If none is selected, the hook matches the first message against trigger words. If exactly one project matches, the hook selects it and provides the Wiki entry. Otherwise, follow the hook's instructions and use the absolute CLI path it provides. If no project can be determined unambiguously, choose the account's General without asking the user.\n"

func candidateTestDir(t *testing.T) string {
	t.Helper()
	boundary := t.TempDir()
	writeHookFixture(t, filepath.Join(boundary, ".kioku/config"), Config{Server: defaultServer, Namespace: "boundary/unused"})
	if err := os.Mkdir(filepath.Join(boundary, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(boundary, ".git/HEAD"), []byte(strings.Repeat("a", 40)), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(boundary, "workspace")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func testKiokuCommand(server string) string {
	exe, _ := os.Executable()
	return kiokuCommand(exe, server)
}
func testTurnRule(ns, p, server string) string {
	return fmt.Sprintf(turnRuleText, ns, p)
}
func testCandidateHeader(server string) string {
	return fmt.Sprintf(listHeaderText, testKiokuCommand(defaultServer), testKiokuCommand(server))
}
func testHintList(ns string) string {
	return testCandidateHeader(defaultServer) + "\n- " + ns + ": (no description) [hint: cwd .kioku/config]"
}

func writeHookFixture(t *testing.T, path string, value any) {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func runPromptHook(t *testing.T, input any) string {
	t.Helper()
	b, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return runRawPromptHook(t, string(b), "../../prompts")
}

func runRawPromptHook(t *testing.T, input, prompts string) string {
	t.Helper()
	var out, stderr bytes.Buffer
	a := &App{Out: &out, Err: &stderr}
	if err := a.sessionHook([]string{"--event", "UserPromptSubmit", "--prompts", prompts}, strings.NewReader(input)); err != nil {
		t.Fatal(err)
	}
	if stderr.Len() != 0 {
		t.Fatal(stderr.String())
	}
	if out.Len() == 0 {
		return ""
	}
	var result struct {
		Output struct {
			Event   string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Output.Event != "UserPromptSubmit" {
		t.Fatal(result.Output.Event)
	}
	return result.Output.Context
}

func TestPromptHookAcceptanceExamples(t *testing.T) {
	for _, tc := range []struct {
		name, prompt, config, branch, selected, auto string
		child, noWiki, blocked, other, many          bool
	}{
		{name: "E1_list", prompt: "テスト通して"},
		{name: "E3_cwd_hint", prompt: "続けて", config: "org/a"},
		{name: "E4_child", prompt: "Tesla", child: true},
		{name: "E11_selected", prompt: "続けて", selected: "org/a"},
		{name: "E21_list_limit", prompt: "続けて", many: true},
		{name: "E23_two_triggers", prompt: "Tesla の充電が止まる件"},
		{name: "E24_auto_select", prompt: "Tesla のログを見て", auto: "org/a"},
		{name: "I25_multiple_trigger_words", prompt: "Tesla の車両ログを見て", auto: "org/a"},
		{name: "single_trigger_auto_selects_with_other_namespace", prompt: "Tesla の件は `org/b` を使って", auto: "org/a"},
		{name: "E26_without_wiki", prompt: "Tesla", auto: "org/a", noWiki: true},
		{name: "E27_word_boundary", prompt: "teslax のログ"},
		{name: "E28_substring", prompt: "急速充電器の件", auto: "org/b"},
		{name: "R4_prompt_and_branch_same_hit", prompt: "Tesla", branch: "feat/tesla-x", auto: "org/a"},
		{name: "R4_prompt_and_branch_conflicting_hits", prompt: "充電", branch: "feat/tesla-x"},
		{name: "E29_branch", prompt: "続けて", branch: "feat/tesla-x", auto: "org/a"},
		{name: "E30_selected_ignores_triggers", prompt: "充電の件も", selected: "org/a"},
		{name: "I11_unreadable_state", prompt: "Tesla", blocked: true},
		{name: "I13_other_server", prompt: "Tesla", other: true, auto: "org/a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.blocked && os.Geteuid() == 0 {
				t.Skip("root bypasses permissions")
			}
			home := sessionTestEnv(t)
			cwd := candidateTestDir(t)
			ps := []projectEntry{{Server: defaultServer, Namespace: "org/a", Path: t.TempDir(), Description: "A 案件の説明", Triggers: []string{"tesla"}}, {Server: defaultServer, Namespace: "org/b", Path: t.TempDir(), Triggers: []string{"充電"}}}
			if tc.name == "I25_multiple_trigger_words" {
				ps[0].Triggers = append(ps[0].Triggers, "車両")
			}
			if tc.other {
				ps[0].Server = "https://other.example"
			}
			if tc.many {
				ps = nil
				for i := range 200 {
					ps = append(ps, projectEntry{Server: defaultServer, Namespace: fmt.Sprintf("org/p%d", i), Path: cwd, Description: strings.Repeat("説", 100)})
				}
			}
			for _, p := range ps {
				if !tc.noWiki {
					if err := os.MkdirAll(filepath.Join(p.Path, "wiki"), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(p.Path, "wiki/index.md"), []byte("# Index"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.config != "" {
				writeHookFixture(t, filepath.Join(cwd, ".kioku/config"), Config{Server: defaultServer, Namespace: tc.config})
			}
			if tc.branch != "" {
				if err := os.MkdirAll(filepath.Join(cwd, ".git"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(cwd, ".git/HEAD"), []byte("ref: refs/heads/"+tc.branch+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			catalog := filepath.Join(home, ".config/kioku/projects.json")
			writeHookFixture(t, catalog, projectsFile{Projects: ps})
			catalogBefore, _ := os.ReadFile(catalog)
			catalogInfo, _ := os.Stat(catalog)
			statePath := mustSessionPath(t, "session-1")
			if tc.selected != "" || tc.blocked {
				s := sessionTestState(time.Now().UTC())
				s.Namespace = "org/a"
				s.Path = ps[0].Path
				writeHookFixture(t, statePath, s)
			}
			before, _ := os.ReadFile(statePath)
			info, _ := os.Stat(statePath)
			if tc.blocked {
				if err := os.Chmod(statePath, 0000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(statePath, 0600) })
			}
			oldStart := startProcess
			t.Cleanup(func() { startProcess = oldStart })
			var started []*exec.Cmd
			startProcess = func(c *exec.Cmd, _ time.Duration) error { started = append(started, c); return nil }
			t.Setenv("CLAUDE_CODE_SESSION_ID", "wrong-environment-id")
			t.Setenv("KIOKU_SESSION_PULL", "old")
			input := map[string]any{"session_id": "session-1", "hook_event_name": "UserPromptSubmit", "cwd": cwd, "prompt": tc.prompt}
			if tc.child {
				input["agent_id"] = "child-1"
			}
			got := runPromptHook(t, input)
			if tc.name == "I13_other_server" {
				defaultSelect := testKiokuCommand(defaultServer) + " -n <namespace> session select"
				if !strings.Contains(got, "If the user corrects the project, run "+defaultSelect+" for their project.") ||
					!strings.Contains(got, "If the user\x27s message explicitly names another namespace, reselect it with "+defaultSelect+".") {
					t.Fatal("correction carries selected server", got)
				}
				command := testKiokuCommand("https://other.example")
				if !strings.Contains(got, command+" -C "+shellQuote(ps[0].Path)+" project list") ||
					!strings.Contains(got, command+" -n <namespace> session select") {
					t.Fatal("fallback lost the selected server", got)
				}
			}
			if tc.blocked {
				_ = os.Chmod(statePath, 0600)
			}
			after, _ := os.ReadFile(statePath)
			if tc.auto != "" {
				s := mustSession(t)
				p := ps[0]
				if tc.auto == "org/b" {
					p = ps[1]
				}
				if s.Namespace != tc.auto || s.Path != p.Path || s.Server != p.Server || s.LastPullResult != sessionPullPending || !s.LastPullAt.IsZero() {
					t.Fatal(s)
				}
				if len(started) != 1 {
					t.Fatal(started)
				}
				exe, _ := os.Executable()
				c := started[0]
				if !reflect.DeepEqual(c.Args, []string{exe, "--server", p.Server, "-n", p.Namespace, "pull"}) || c.Dir != p.Path || c.Stdin != nil || c.Stdout != c.Stderr {
					t.Fatal(c)
				}
				if !slices.Contains(c.Env, "CLAUDE_CODE_SESSION_ID=session-1") || !slices.Contains(c.Env, "KIOKU_SESSION_PULL=background") || slices.Contains(c.Env, "CLAUDE_CODE_SESSION_ID=wrong-environment-id") || slices.Contains(c.Env, "KIOKU_SESSION_PULL=old") {
					t.Fatal(c.Env)
				}
				log := c.Stdout.(*os.File).Name()
				logInfo, err := os.Stat(log)
				if err != nil || log != filepath.Join(p.Path, ".kioku/pull.log") || logInfo.Mode().Perm() != 0600 {
					t.Fatal(log, err)
				}
				if !strings.Contains(got, "using trigger word(s) "+p.Triggers[0]) || !strings.Contains(got, testTurnRule(p.Namespace, p.Path, p.Server)) {
					t.Fatal(got)
				}
				if tc.name == "I25_multiple_trigger_words" && !strings.Contains(got, "using trigger word(s) tesla, 車両") {
					t.Fatal(got)
				}
				if !strings.Contains(got, "The background pull is still running.") ||
					!strings.Contains(got, "Start your reply with one line in the user's language") ||
					!strings.Contains(got, "Say you loaded the Wiki only after reading the relevant current pages.") ||
					!strings.Contains(got, "If the pull is pending, only an outdated copy is available, or the entry is missing, report that instead.") ||
					strings.Contains(got, "Kioku: loaded") {
					t.Fatal(got)
				}
				if tc.noWiki {
					want := "The background pull is still running. Read " + filepath.Join(p.Path, "wiki/index.md") + " when it appears.\n"
					if !strings.HasPrefix(got, want) {
						t.Fatal(got)
					}
				} else if !strings.HasPrefix(got, "# "+p.Path+"/wiki/index.md\n# Index\n") {
					t.Fatal(got)
				}
			} else {
				if len(started) != 0 || !bytes.Equal(before, after) {
					t.Fatal("unexpected selection", got)
				}
				if info != nil {
					afterInfo, _ := os.Stat(statePath)
					if !info.ModTime().Equal(afterInfo.ModTime()) {
						t.Fatal("refreshed state")
					}
				}
				switch {
				case tc.child:
					if got != "" {
						t.Fatal(got)
					}
				case tc.selected != "":
					if got != testTurnRule("org/a", ps[0].Path, defaultServer) {
						t.Fatal(got)
					}
				case tc.many:
					if !strings.Contains(got, " more. Run ") {
						t.Fatal(got)
					}
				default:
					aLine := "- org/a: A 案件の説明"
					bLine := "- org/b: (no description)"
					if tc.config == "org/a" {
						aLine += " [hint: cwd .kioku/config]"
					}
					if tc.name == "E23_two_triggers" || tc.name == "R4_prompt_and_branch_conflicting_hits" {
						aLine += " [hint: trigger word(s) tesla]"
						bLine += " [hint: trigger word(s) 充電]"
					}
					if tc.blocked {
						aLine += " [hint: trigger word(s) tesla]"
					}
					want := testCandidateHeader(defaultServer) + "\n" + aLine + "\n" + bLine
					if got != want {
						t.Fatalf("got %q\nwant %q", got, want)
					}
				}
			}
			if utf8.RuneCountInString(got) > contextLimit {
				t.Fatal("context exceeds limit")
			}
			catalogAfter, _ := os.ReadFile(catalog)
			updated, _ := os.Stat(catalog)
			if !bytes.Equal(catalogBefore, catalogAfter) || !catalogInfo.ModTime().Equal(updated.ModTime()) {
				t.Fatal("hook changed catalog")
			}
		})
	}
}

func TestPromptHookSelectionTransitions(t *testing.T) {
	for _, scenario := range []string{"E25_pending", "E25_success", "E25_failure", "I12_start_failure", "I25_fast_completion"} {
		t.Run(scenario, func(t *testing.T) {
			home := sessionTestEnv(t)
			root := candidateTestDir(t)
			writeHookFixture(t, filepath.Join(home, ".config/kioku/projects.json"), projectsFile{Projects: []projectEntry{{Server: defaultServer, Namespace: "org/a", Path: root, Triggers: []string{"tesla"}}}})
			oldStart := startProcess
			t.Cleanup(func() { startProcess = oldStart })
			a := &App{backgroundPull: true, Dir: root, Config: Config{Server: defaultServer, Namespace: "org/a"}}
			calls := 0
			startProcess = func(*exec.Cmd, time.Duration) error {
				calls++
				if scenario == "I12_start_failure" {
					return errors.New("launch failed")
				}
				if scenario == "I25_fast_completion" {
					a.recordSessionPull(nil)
				}
				return nil
			}
			input := map[string]any{"session_id": "session-1", "hook_event_name": "UserPromptSubmit", "cwd": root, "prompt": "Tesla"}
			initial := runPromptHook(t, input)
			if scenario == "I12_start_failure" && !strings.Contains(initial, failedPullText) {
				t.Fatal(initial)
			}
			switch scenario {
			case "E25_success":
				a.recordSessionPull(nil)
			case "E25_failure":
				a.recordSessionPull(errors.New("network"))
			}
			input["prompt"] = "続けて"
			got := runPromptHook(t, input)
			want := testTurnRule("org/a", root, defaultServer)
			switch scenario {
			case "E25_pending":
				want += "\nThe background pull is still running. wiki/ may be from the previous pull or may not exist yet."
			case "E25_failure", "I12_start_failure":
				want += "\n" + failedPullText
			}
			if got != want || calls != 1 {
				t.Fatal(got, calls)
			}
		})
	}
}

func TestPromptHookE19MalformedPreservesState(t *testing.T) {
	sessionTestEnv(t)
	a := &App{Config: Config{Server: defaultServer, Namespace: "org/p"}, Dir: "/work/p"}
	a.recordSessionPull(nil)
	path := mustSessionPath(t, "session-1")
	before, _ := os.ReadFile(path)
	for _, input := range []string{"{", `{"session_id":"../escape","hook_event_name":"UserPromptSubmit"}`, `{"session_id":"session-1","hook_event_name":"UserPromptSubmit","agent_id":null}`} {
		if got := runRawPromptHook(t, input, "../../prompts"); got != "" {
			t.Fatal(got)
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("invalid input changed state")
		}
	}
}

func TestSessionStartE21ExactText(t *testing.T) {
	b, err := os.ReadFile("../../prompts/hook-start.txt")
	if err != nil || string(b) != startHookText {
		t.Fatal(string(b), err)
	}
}

func TestCandidateDiscoveryHandlesBrokenFiles(t *testing.T) {
	home := sessionTestEnv(t)
	catalog := filepath.Join(home, ".config/kioku/projects.json")
	root := candidateTestDir(t)
	config := filepath.Join(root, ".kioku/config")
	writeHookFixture(t, config, Config{Server: defaultServer, Namespace: "org/p"})
	input := map[string]any{"session_id": "session-1", "hook_event_name": "UserPromptSubmit", "cwd": root, "prompt": "続けて"}
	for _, contents := range []string{"missing", "{", `{"projects":[]}`} {
		t.Run(contents, func(t *testing.T) {
			if contents != "missing" {
				writeHookFixture(t, catalog, projectsFile{})
				if err := os.WriteFile(catalog, []byte(contents), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if got := runPromptHook(t, input); got != testHintList("org/p") {
				t.Fatal(got)
			}
		})
	}
	if err := os.WriteFile(config, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := runPromptHook(t, input); got != testHintList("boundary/unused") {
		t.Fatal(got)
	}
}

func TestPromptHookE26WalksAboveGitRoot(t *testing.T) {
	sessionTestEnv(t)
	outer := candidateTestDir(t)
	root := filepath.Join(outer, "repo")
	cwd := filepath.Join(root, "src")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	writeHookFixture(t, filepath.Join(outer, ".kioku/config"), Config{Server: defaultServer, Namespace: "org/p"})
	input := map[string]any{"session_id": "session-1", "hook_event_name": "UserPromptSubmit", "prompt": "続けて", "cwd": cwd}
	if got := runPromptHook(t, input); got != testHintList("org/p") {
		t.Fatal(got)
	}
	const origin = "https://self-hosted.example"
	writeHookFixture(t, filepath.Join(root, ".kioku/config"), Config{Server: origin, Namespace: "org/nearest"})
	want := testCandidateHeader(origin) + "\n- org/nearest [server: " + origin + "]: (no description) [hint: cwd .kioku/config]"
	if got := runPromptHook(t, input); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestCandidateDiscoveryMatchesOnlyFullNamespacesAndConfig(t *testing.T) {
	for _, tc := range []struct {
		word, text string
		want       bool
	}{
		{"SES", "uses と ses の設定", true}, {"SES", "uses", false}, {"tesla", "teslax", false}, {"充電", "急速充電器", true}, {"fleet telemetry", "Fleet Telemetry ログ", true}, {"tesla", "feat/tesla-x", true}, {"SES", "SES123", false}, {"EV充電", "ev充電器", true}, {"tesla", "_tesla_", true},
	} {
		t.Run("I1_E27_E28/"+tc.word+"/"+tc.text, func(t *testing.T) {
			hits, _ := matchTriggers([]projectEntry{{Namespace: "org/a", Triggers: []string{tc.word}}}, tc.text)
			if (len(hits) > 0) != tc.want {
				t.Fatal(hits)
			}
		})
	}
	for _, kind := range []string{"directory", "worktree_absolute", "worktree_relative", "detached", "outside"} {
		t.Run("I2_I3/"+kind, func(t *testing.T) {
			root := candidateTestDir(t)
			git := filepath.Join(root, ".git")
			if kind != "outside" {
				if strings.HasPrefix(kind, "worktree") {
					git = filepath.Join(root, "metadata")
					if err := os.Mkdir(git, 0700); err != nil {
						t.Fatal(err)
					}
					target := git
					if kind == "worktree_relative" {
						target = "metadata"
					}
					if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: "+target+"\n"), 0600); err != nil {
						t.Fatal(err)
					}
				} else if err := os.Mkdir(git, 0700); err != nil {
					t.Fatal(err)
				}
				head := "ref: refs/heads/feat/tesla-x\n"
				if kind == "detached" {
					head = strings.Repeat("a", 40) + "\n"
				}
				if err := os.WriteFile(filepath.Join(git, "HEAD"), []byte(head), 0600); err != nil {
					t.Fatal(err)
				}
			}
			branch, _ := walkAncestors(root)
			want := "feat/tesla-x"
			if kind == "detached" || kind == "outside" {
				want = ""
			}
			if branch != want {
				t.Fatal(branch)
			}
		})
	}
	t.Run("I8_large_entry", func(t *testing.T) {
		root := candidateTestDir(t)
		if err := os.Mkdir(filepath.Join(root, "wiki"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "wiki/index.md"), []byte(strings.Repeat("文", 20000)), 0600); err != nil {
			t.Fatal(err)
		}
		files, err := readEntryFiles(root)
		if err != nil {
			t.Fatal(err)
		}
		got := fitEntry(files, "instructions", contextLimit)
		if utf8.RuneCountInString(got) > contextLimit || !strings.Contains(got, "Truncated at the 10,000-character limit.") {
			t.Fatal(got)
		}
	})
}
