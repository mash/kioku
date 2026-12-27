package cli

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mash/kioku/internal/transcript"
)

type accountFixture struct {
	uploads  []transcript.Delta
	cursors  map[string]string
	t        *testing.T
	app      *App
	server   *httptest.Server
	mu       sync.Mutex
	projects map[string][]map[string]any
	orgs     map[string][]map[string]any
	failures map[string]int
	calls    []string
}

func newAccountFixture(t *testing.T) *accountFixture {
	t.Helper()
	home := projectRunHome(t)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("XDG_STATE_HOME", "")
	f := &accountFixture{t: t, cursors: map[string]string{}, projects: map[string][]map[string]any{
		"one": {{"namespace": "org/one", "name": "one"}},
		"two": {{"namespace": "org/two", "name": "two"}},
	}, orgs: map[string][]map[string]any{}, failures: map[string]int{}}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		id := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer token-")
		key := id + " " + r.URL.Path
		f.calls = append(f.calls, key)
		if status := f.failures[key]; status != 0 {
			w.WriteHeader(status)
			_, _ = fmt.Fprint(w, `{"error":"test failure"}`)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/cursor"):
			_ = json.NewEncoder(w).Encode(transcript.Cursor{Last: f.cursors[strings.TrimSuffix(key, "/cursor")]})
		case strings.HasSuffix(r.URL.Path, "/append"):
			gz, err := gzip.NewReader(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = gz.Close() }()
			var d transcript.Delta
			if err := json.NewDecoder(gz).Decode(&d); err != nil || !d.Valid() {
				t.Error(err, d)
				return
			}
			f.cursors[strings.TrimSuffix(key, "/append")] = d.Last
			f.uploads = append(f.uploads, d)
			_ = json.NewEncoder(w).Encode(transcript.Cursor{Last: d.Last})
		case r.URL.Path == "/api/me":
			_ = json.NewEncoder(w).Encode(map[string]string{"id": id, "email": id + "@example.com"})
		case r.URL.Path == "/api/join":
			_, _ = fmt.Fprint(w, `{"namespace":"org/shared"}`)
		case r.URL.Path == "/api/projects" && r.Method == "POST":
			var input map[string]string
			_ = json.NewDecoder(r.Body).Decode(&input)
			_ = json.NewEncoder(w).Encode(map[string]string{"namespace": input["name"]})
		case r.URL.Path == "/api/projects":
			_ = json.NewEncoder(w).Encode(f.projects[id])
		case r.URL.Path == "/api/orgs":
			_ = json.NewEncoder(w).Encode(f.orgs[id])
		default:
			_, _ = fmt.Fprint(w, `{"revision":"empty","files":{}}`)
		}
	}))
	t.Cleanup(f.server.Close)
	f.app = &App{AuthDir: filepath.Join(home, ".config", "kioku", "auth"), Dir: t.TempDir(), Config: Config{Server: f.server.URL}, ctx: t.Context(), Client: f.server.Client(), Err: io.Discard}
	for _, id := range []string{"one", "two"} {
		if err := f.app.storeLogin(humanLogin{ID: id, Email: id + "@example.com", Token: "token-" + id}); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *accountFixture) run(args ...string) (string, string, error) {
	f.t.Helper()
	return runProjectCLI(append([]string{"-C", f.app.Dir, "--server", f.server.URL}, args...)...)
}

func (f *accountFixture) bind(namespace string) {
	f.t.Helper()
	f.app.Config.Namespace = namespace
	unlock, err := f.app.localLock()
	if err != nil {
		f.t.Fatal(err)
	}
	defer unlock()
	if err := f.app.saveProjectConfig(); err != nil {
		f.t.Fatal(err)
	}
}

func (f *accountFixture) checkCalls(want ...string) {
	f.t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !reflect.DeepEqual(f.calls, want) {
		f.t.Fatalf("requests: %v, want %v", f.calls, want)
	}
	f.calls = nil
}

func (f *accountFixture) checkProjectRegistry() {
	f.t.Helper()
	data, err := os.ReadFile(f.app.projectsPath())
	if err != nil {
		f.t.Fatal(err)
	}
	for _, field := range []string{"account_id", "token-", "@example.com"} {
		if strings.Contains(string(data), field) {
			f.t.Fatalf("unexpected %q in projects.json", field)
		}
	}
}

func TestUnboundSelectionWaitsForPullToAddEntry(t *testing.T) {
	f := newAccountFixture(t)
	if _, _, err := f.run("-n", "org/one", "--account", "one", "whoami"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.app.projectsPath()); !os.IsNotExist(err) {
		t.Fatal("unbound selection wrote catalog", err)
	}
	if _, _, err := f.run("-n", "org/one", "pull"); err != nil {
		t.Fatal(err)
	}
	f.checkProjectRegistry()
}

func TestServerCommandsAggregateAccounts(t *testing.T) {
	for _, command := range [][]string{{"whoami"}, {"project", "list"}, {"org", "list"}} {
		t.Run(strings.Join(command, "-"), func(t *testing.T) {
			f := newAccountFixture(t)
			f.projects["one"][0]["general"] = true
			f.orgs["one"] = []map[string]any{{"slug": "org", "role": "owner"}}
			f.orgs["two"] = []map[string]any{{"slug": "org", "role": "member"}}
			out, _, err := f.run(command...)
			if err != nil {
				t.Fatal(err)
			}
			var rows []map[string]any
			if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 2 {
				t.Fatal(out, err)
			}
			for i, id := range []string{"one", "two"} {
				if rows[i]["account_id"] != id || rows[i]["email"] != id+"@example.com" {
					t.Fatal(rows)
				}
			}
			if command[0] == "project" && (rows[0]["general"] != true || rows[1]["general"] != nil) {
				t.Fatal("lost the account-specific General flag", rows)
			}
			if strings.Contains(out, "token-") {
				t.Fatal("token leaked")
			}
			out, _, err = f.run(append([]string{"--account", "two"}, command...)...)
			if err != nil || strings.Contains(out, `"account_id"`) || strings.Contains(out, `one@example.com`) {
				t.Fatal(out, err)
			}
			if command[0] == "whoami" && !strings.HasPrefix(strings.TrimSpace(out), "{") {
				t.Fatal(out)
			}
		})
	}
}

func TestServerMutationsRequireAccount(t *testing.T) {
	for _, command := range [][]string{{"logout"}, {"project", "join", "invite"}, {"org", "create", "new"}, {"org", "transfer", "org", "other@example.com"}, {"account", "status"}} {
		t.Run(strings.Join(command, "-"), func(t *testing.T) {
			f := newAccountFixture(t)
			if _, _, err := f.run(command...); err == nil || !strings.Contains(err.Error(), "--account") {
				t.Fatal(err)
			}
			f.checkCalls()
		})
	}
}

func TestVersionDoesNotSelectAnAccount(t *testing.T) {
	for _, bound := range []bool{false, true} {
		t.Run(strconv.FormatBool(bound), func(t *testing.T) {
			f := newAccountFixture(t)
			if bound {
				f.bind("org/one")
			}
			if _, _, err := f.run("version"); err != nil {
				t.Fatal(err)
			}
			f.checkCalls()
		})
	}
}

func TestProjectAccountRouting(t *testing.T) {
	f := newAccountFixture(t)
	for _, id := range []string{"one", "two"} {
		f.app.Dir = t.TempDir()
		ns := "org/" + id
		if _, _, err := f.run("-n", ns, "pull"); err != nil {
			t.Fatal(err)
		}
		f.checkCalls("one /api/projects", "two /api/projects", id+" /api/projects/"+ns+"/snapshot")
		if _, _, err := f.run("-n", ns, "whoami"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.run("status"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.run("-n", ns, "project", "set", "--wiki-language", "ja"); err != nil {
			t.Fatal(err)
		}
		f.checkCalls("one /api/projects", "two /api/projects", id+" /api/me",
			"one /api/projects", "two /api/projects",
			"one /api/projects", "two /api/projects", id+" /api/projects/"+ns)
	}
	f.checkProjectRegistry()
}

func TestOldProjectAccountIgnored(t *testing.T) {
	f := newAccountFixture(t)
	f.bind("org/one")
	path := f.app.projectsPath()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := strings.Replace(string(data), `"namespace":`, `"account_id":"two","namespace":`, 1)
	if legacy == string(data) {
		t.Fatal("missing project entry")
	}
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.run("pull", "--description", "new description"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects", "two /api/projects", "one /api/projects/org/one/snapshot")
	f.checkProjectRegistry()
}

func TestAmbiguousSelectionAndLogout(t *testing.T) {
	f := newAccountFixture(t)
	f.projects["two"] = f.projects["one"]
	f.bind("org/one")
	if err := os.MkdirAll(filepath.Join(f.app.Dir, "wiki"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.run("session", "select"); err == nil || !strings.Contains(err.Error(), "--account") {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects", "two /api/projects")
	if _, _, err := f.run("--account", "two@example.com", "pull"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("two /api/projects/org/one/snapshot")
	f.checkProjectRegistry()
	if _, _, err := f.run("pull"); err == nil || !strings.Contains(err.Error(), "--account") {
		t.Fatal("explicit choice persisted", err)
	}
	f.checkCalls("one /api/projects", "two /api/projects")
	if _, _, err := f.run("--account", "two", "logout"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.run("pull"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("two /api/logout", "one /api/projects/org/one/snapshot")
}

func TestAccountDiscoveryFailsClosed(t *testing.T) {
	f := newAccountFixture(t)
	f.bind("org/one")
	f.failures["two /api/projects"] = 401
	if _, _, err := f.run("pull"); err == nil || !strings.Contains(err.Error(), "--account") {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects", "two /api/projects")
	for _, name := range []string{"missing", "", "unknown@example.com"} {
		if _, _, err := f.run("--account", name, "pull"); err == nil {
			t.Fatal("accepted account", name)
		}
	}
	if err := f.app.storeLogin(humanLogin{ID: "two", Email: "one@example.com", Token: "token-two"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.run("--account", "one@example.com", "pull"); err == nil || !strings.Contains(err.Error(), "select by id") {
		t.Fatal(err)
	}
	f.checkCalls()
}

func TestAccountMigrationAndRefresh(t *testing.T) {
	f := newAccountFixture(t)
	f.app.AuthDir = t.TempDir()
	f.app.Config.Token = "token-old"
	if err := f.app.saveCredentials(); err != nil {
		t.Fatal(err)
	}
	f.failures["old /api/me"] = 500
	login := humanLogin{ID: "new", Email: "new@example.com", Token: "token-new"}
	if err := f.app.storeLogin(login); err == nil {
		t.Fatal("migration ignored lookup failure")
	}
	if got, err := f.app.humanLogins(); err != nil || len(got) != 1 || got[0].Token != "token-old" {
		t.Fatal("old login not preserved", err)
	}
	delete(f.failures, "old /api/me")
	if err := f.app.storeLogin(login); err != nil {
		t.Fatal(err)
	}
	if err := f.app.storeLogin(humanLogin{ID: "old", Email: "changed@example.com", Token: "refreshed"}); err != nil {
		t.Fatal(err)
	}
	if err := f.app.removeLogin(); err != nil {
		t.Fatal(err)
	}
	if got, err := f.app.humanLogins(); err != nil || len(got) != 2 || got[0].Token != "refreshed" || got[1] != login {
		t.Fatal("refresh lost login", err)
	}
	f.checkCalls("old /api/me", "old /api/me")
}

func TestStopUsesOriginalAccount(t *testing.T) {
	f := newAccountFixture(t)
	f.bind("org/one")
	t.Setenv("CODEX_THREAD_ID", "chat")
	if _, _, err := f.run("--account", "one", "session", "select"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.run("--account", "two", "session", "select"); err == nil || !strings.Contains(err.Error(), "new session") {
		t.Fatal("switched account in active session", err)
	}
	f.setOrgAccounts(map[string]string{"org": "two"})
	t.Setenv("CODEX_THREAD_ID", "other")
	if _, _, err := f.run("--account", "two", "pull"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects/org/one/snapshot", "two /api/projects/org/one/snapshot")
	s, err := readSession(mustSessionPath(t, "chat"), time.Now())
	if err != nil || s.AccountID != "one" {
		t.Fatal("wrong session account", err)
	}
	in := sessionHookInput{SessionID: "chat", Transcript: filepath.Join(t.TempDir(), "rollout.jsonl")}
	if err := os.WriteFile(in.Transcript, []byte(`{"type":"response_item","payload":{"id":"event","type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}}
`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := uploadDelta(in, s); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects/org/one/sessions/chat/cursor", "one /api/projects/org/one/sessions/chat/append")
	if _, _, err := f.run("--account", "one", "logout"); err != nil {
		t.Fatal(err)
	}
	if err := uploadDelta(in, s); err == nil {
		t.Fatal("missing account accepted")
	}
	f.checkCalls("one /api/logout")
}

func TestAccountRemovalOnlyClearsSelectedLogin(t *testing.T) {
	for _, cmd := range []string{"delete", "revoke-all"} {
		t.Run(cmd, func(t *testing.T) {
			f := newAccountFixture(t)
			if _, _, err := f.run("--account", "one", "account", cmd, "--yes"); err != nil {
				t.Fatal(err)
			}
			logins, err := f.app.humanLogins()
			if err != nil || len(logins) != 1 || logins[0].ID != "two" {
				t.Fatal("wrong account removed", err)
			}
		})
	}
}

func TestConcurrentAccountLogins(t *testing.T) {
	f := newAccountFixture(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			id := strconv.Itoa(i)
			if err := f.app.storeLogin(humanLogin{ID: id, Token: "token-" + id}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	logins, err := f.app.humanLogins()
	if err != nil || len(logins) != 10 {
		t.Fatal("lost login", len(logins), err)
	}
}

func TestJoinAndCreateDoNotStoreAccount(t *testing.T) {
	for name, cmd := range map[string][]string{
		"org/shared": {"project", "join", "invite"},
		"org/new":    {"-n", "org/new", "project", "create"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAccountFixture(t)
			if _, _, err := f.run(cmd...); err == nil || !strings.Contains(err.Error(), "--account") {
				t.Fatal("missing account accepted", err)
			}
			f.checkCalls()
			if _, _, err := f.run(append([]string{"--account", "two"}, cmd...)...); err != nil {
				t.Fatal(err)
			}
			f.checkProjectRegistry()
		})
	}
}

func TestTriggerDefersLegacyAccountLookup(t *testing.T) {
	f := newAccountFixture(t)
	f.setOrgAccounts(map[string]string{"org": "old"})
	if err := f.app.updateLogins(func(c *credentials) error {
		c.Accounts, c.Token = nil, "token-old"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.app.Config.Namespace = "org/one"
	if err := f.app.loadCredentials(false); err == nil {
		t.Fatal("trigger selected an unidentified legacy login")
	}
	f.checkCalls()
	if err := f.app.loadCredentials(true); err != nil || f.app.accountID != "old" {
		t.Fatal("interactive command did not resolve the legacy login", err)
	}
	f.checkCalls("old /api/me")
}

func TestTriggerRequiresKnownAccountBeforeBackgroundPull(t *testing.T) {
	f := newAccountFixture(t)
	f.bind("org/one")
	in := sessionHookInput{SessionID: "session-1"}
	p := projectEntry{Namespace: "org/one", Server: f.server.URL, Path: f.app.Dir}
	old := startProcess
	t.Cleanup(func() { startProcess = old })
	var args []string
	startProcess = func(cmd *exec.Cmd, _ time.Duration) error { args = cmd.Args; return nil }
	if got := autoSelect(in, p, nil, "../../prompts", time.Now()); got != "" || args != nil {
		t.Fatal("trigger guessed account")
	}
	f.setOrgAccounts(map[string]string{"org": "two@example.com"})
	if got := autoSelect(in, p, nil, "../../prompts", time.Now()); got == "" || len(args) < 3 || !reflect.DeepEqual(args[len(args)-3:], []string{"--account", "two", "pull"}) {
		t.Fatal("trigger lost account", args)
	}
	if mustSession(t).AccountID != "two" {
		t.Fatal("missing trigger account")
	}
	f.checkCalls()
}

func (f *accountFixture) setOrgAccounts(rules map[string]string) {
	f.t.Helper()
	data, err := json.Marshal(map[string]map[string]string{f.server.URL: rules})
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(f.app.AuthDir), "org-accounts.json"), data, 0600); err != nil {
		f.t.Fatal(err)
	}
}

func TestExplicitAccountOverridesOrgForOneCommand(t *testing.T) {
	f := newAccountFixture(t)
	f.setOrgAccounts(map[string]string{"work": "one@example.com", "personal": "two"})
	for _, tc := range []struct{ ns, login string }{{"work/a", "one"}, {"personal/a", "two"}, {"personal/b", "two"}} {
		f.app.Dir = t.TempDir()
		f.bind(tc.ns)
		if _, _, err := f.run("--account", "one", "pull"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.run("-n", tc.ns, "whoami"); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.run("pull"); err != nil {
			t.Fatal("unexpected project login", tc.ns, err)
		}
		endpoint := " /api/projects/" + tc.ns + "/snapshot"
		f.checkCalls("one"+endpoint, tc.login+" /api/me", tc.login+endpoint)
	}
	f.app.Dir = t.TempDir()
	if _, _, err := f.run("-n", "personal/new", "project", "create"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("two /api/projects")
}

func TestOrgAccountNeverFallsBack(t *testing.T) {
	f := newAccountFixture(t)
	f.bind("org/one")
	f.setOrgAccounts(map[string]string{"org": "two@example.com"})
	if _, _, err := f.run("--account", "two", "logout"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("two /api/logout")
	if err := os.MkdirAll(filepath.Join(f.app.Dir, "wiki"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.run("session", "select"); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Fatal("fell back to other login or mirror", err)
	}
	f.setOrgAccounts(map[string]string{"org": ""})
	if _, _, err := f.run("pull"); err == nil {
		t.Fatal("empty preference accepted")
	}
	f.checkCalls()
	f.setOrgAccounts(map[string]string{"org-other": "two"})
	if _, _, err := f.run("pull"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects/org/one/snapshot")
}

func TestOrgAccountDoesNotCrossServers(t *testing.T) {
	f := newAccountFixture(t)
	f.bind("org/one")
	path := filepath.Join(filepath.Dir(f.app.AuthDir), "org-accounts.json")
	if err := os.WriteFile(path, []byte(`{"https://other.example":{"org":"two"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.run("-n", "org/one", "whoami"); err != nil {
		t.Fatal(err)
	}
	f.checkCalls("one /api/projects", "two /api/projects", "one /api/me")
}

func TestSessionSwitch(t *testing.T) {
	f := newAccountFixture(t)
	t.Setenv("CODEX_THREAD_ID", "chat")
	f.bind("org/one")
	oldDir := f.app.Dir
	log := filepath.Join(t.TempDir(), "rollout.jsonl")
	in := sessionHookInput{SessionID: "chat", Transcript: log, Event: "SessionStart"}
	f.app.Out = io.Discard
	raw, _ := json.Marshal(map[string]string{"session_id": in.SessionID, "transcript_path": log, "hook_event_name": in.Event})
	if err := f.app.sessionHook([]string{"--prompts", "../../prompts"}, strings.NewReader(string(raw))); err != nil {
		t.Fatal(err)
	}
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(log, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	selectProject := func() *sessionState {
		t.Helper()
		if _, _, err := f.run("--account", "one", "session", "select"); err != nil {
			t.Fatal(err)
		}
		s, err := readSession(mustSessionPath(t, "chat"), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	checkUpload := func(s *sessionState, base, want string) {
		t.Helper()
		if err := uploadDelta(in, s); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if len(f.uploads) == 0 {
			t.Fatal("missing upload")
		}
		d := f.uploads[len(f.uploads)-1]
		if d.Base != base || len(d.Events) != 1 || d.Events[0].Text != want || (base == "" && len(d.Context) != 0) {
			t.Fatal(d)
		}
	}

	const first = `{"type":"user","uuid":"first","message":{"content":"first request"}}
`
	write(first)
	checkUpload(selectProject(), "", "first request")
	f.checkCalls("one /api/projects/org/one/snapshot", "one /api/projects/org/one/sessions/chat/cursor", "one /api/projects/org/one/sessions/chat/append")

	const before = first + `{"type":"user","uuid":"private","message":{"content":"unsent"}}
{"type":"assistant","uuid":"boundary","message":{"content":[{"type":"tool_use","id":"read","name":"Read","input":{"file_path":"old"}}]}}
`
	write(before)
	f.app.Dir = t.TempDir()
	f.bind("org/shared")
	if _, _, err := f.run("--account", "two", "session", "select"); err == nil {
		t.Fatal("switch changed sender")
	}
	s := selectProject()
	if s.Namespace != "org/shared" || s.Boundary != "boundary" || s.Segment == "" {
		t.Fatal(s)
	}
	// The switch itself sends nothing to either project.
	f.checkCalls("one /api/projects/org/shared/snapshot")
	const after = `{"type":"user","uuid":"result","message":{"content":[{"type":"tool_result","tool_use_id":"read","content":"private result"}]}}
{"type":"user","uuid":"compact","isCompactSummary":true,"message":{"content":"private summary"}}
{"type":"user","uuid":"next","message":{"content":"future only"}}
`
	write(before + after)
	checkUpload(s, "", "future only")
	base := "one /api/projects/org/shared/sessions/" + s.Segment
	f.checkCalls(base+"/cursor", base+"/append")

	const all = before + after + `{"type":"user","uuid":"more","message":{"content":"pending on same project"}}
`
	write(all)
	same := selectProject()
	if same.Segment != s.Segment || same.Boundary != s.Boundary {
		t.Fatal(same)
	}
	checkUpload(same, "next", "pending on same project")
	f.checkCalls("one /api/projects/org/shared/snapshot", base+"/cursor", base+"/append")
	write(after)
	if err := uploadDelta(in, same); err == nil {
		t.Fatal("missing boundary permitted replay")
	}
	write(all)
	f.app.Dir = oldDir
	if again := selectProject(); again.Segment == s.Segment || again.Boundary != "more" || again.Segment == "" {
		t.Fatal(again)
	}
	if err := disable("chat", time.Now()); err != nil {
		t.Fatal(err)
	}
	f.app.Dir = s.Path
	if _, _, err := f.run("--account", "one", "session", "select"); err == nil {
		t.Fatal("switched disabled session")
	}
}

func TestFirstSelectionAfterResume(t *testing.T) {
	for _, tc := range []struct {
		name, source  string
		disable, lost bool
	}{
		{name: "resume", source: "resume"},
		{name: "compact", source: "compact"},
		{name: "disabled", source: "resume", disable: true},
		{name: "lost", source: "compact", lost: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAccountFixture(t)
			f.bind("org/one")
			t.Setenv("CLAUDE_CODE_SESSION_ID", "chat")
			log := filepath.Join(t.TempDir(), "chat.jsonl")
			if err := os.WriteFile(log, []byte(`{"type":"user","uuid":"first","message":{"content":"first request"}}
`), 0600); err != nil {
				t.Fatal(err)
			}
			hook := func(event, source string) string {
				t.Helper()
				raw, err := json.Marshal(map[string]string{"hook_event_name": event, "session_id": "chat", "source": source, "transcript_path": log})
				if err != nil {
					t.Fatal(err)
				}
				var out strings.Builder
				f.app.Out = &out
				if err := f.app.sessionHook([]string{"--prompts", "../../prompts"}, strings.NewReader(string(raw))); err != nil {
					t.Fatal(err)
				}
				return out.String()
			}
			if !tc.lost {
				hook("SessionStart", "startup")
			}
			if tc.disable {
				if err := disable("chat", time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			hook("SessionStart", tc.source)
			out, _, err := f.run("--account", "one", "session", "select")
			if err != nil {
				t.Fatal(err)
			}
			disabled := tc.disable || tc.lost
			turn := hook("UserPromptSubmit", "")
			if strings.Contains(out, "uploads are disabled") != disabled || strings.Contains(turn, "uploads are disabled") != disabled || strings.Contains(turn, "Stop uploads") == disabled {
				t.Fatal(out, turn)
			}
			hook("Stop", "")
			f.mu.Lock()
			defer f.mu.Unlock()
			if disabled {
				if len(f.uploads) != 0 {
					t.Fatal("disabled session uploaded")
				}
			} else if len(f.uploads) != 1 || f.uploads[0].Events[0].Text != "first request" {
				t.Fatal(f.uploads)
			}
		})
	}
}

func TestStopPublishedHTML(t *testing.T) {
	f := newAccountFixture(t)
	f.bind("org/one")
	t.Setenv("CODEX_THREAD_ID", "chat")
	if _, _, err := f.run("--account", "one", "session", "select"); err != nil {
		t.Fatal(err)
	}
	s, err := readSession(mustSessionPath(t, "chat"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "roadmap.html")
	if err := os.WriteFile(path, []byte("<h1>Plans</h1> token=hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	const url = "https://claude.ai/artifact/plan"
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	log := fmt.Sprintf(`{"type":"assistant","uuid":"a","message":{"content":[{"type":"tool_use","id":"p","name":"Artifact","input":{"action":"publish","file_path":"roadmap.html"}}]}}
{"type":"user","uuid":"b","timestamp":%q,"toolUseResult":{"url":%q,"path":%q},"message":{"content":[{"type":"tool_result","tool_use_id":"p","content":"Published"}]}}
`, info.ModTime().Add(time.Second).Format(time.RFC3339Nano), url, path)
	in := sessionHookInput{SessionID: "chat", Cwd: dir, Transcript: filepath.Join(dir, "chat.jsonl")}
	if err := os.WriteFile(in.Transcript, []byte(log), 0600); err != nil {
		t.Fatal(err)
	}
	if err := uploadDelta(in, s); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.uploads) != 1 || len(f.uploads[0].Events) != 2 {
		t.Fatal(f.uploads)
	}
	got := f.uploads[0].Events[1]
	if got.Text != "<h1>Plans</h1> [redacted]" || got.SourceURL != url {
		t.Fatal(got)
	}
}
