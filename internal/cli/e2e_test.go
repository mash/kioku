package cli_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/auth"
	"github.com/mash/kioku/internal/blob/local"
	"github.com/mash/kioku/internal/cli"
	"github.com/mash/kioku/internal/server"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/prompts"
)

func TestCLIFullWorkflow(t *testing.T) {
	t.Setenv("LC_ALL", "en")
	// Build before HOME moves to a temp dir, so go keeps the real module cache.
	binary := filepath.Join(t.TempDir(), "kioku")
	build := exec.Command("go", "build", "-o", binary, "./cmd/kioku")
	build.Dir = filepath.Join("..", "..")
	if data, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %s: %v", data, err)
	}
	data := t.TempDir()
	stateStore, err := store.OpenDatabase(filepath.Join(data, "catalog.sqlite"), true)
	if err != nil {
		t.Fatal(err)
	}
	key, err := auth.NewCipher(base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	rendered, err := prompts.Load(prompts.Variables{ClientVersion: server.MinimumClientVersion, MaxOutputBytes: 128 << 20}, server.MCPToolNames())
	if err != nil {
		t.Fatal(err)
	}
	s := server.New(server.Config{Prompts: rendered, BaseURL: "http://127.0.0.1"}, stateStore, local.Store{Dir: filepath.Join(data, "objects")}, key)
	ts := httptest.NewServer(s.Handler())
	s.Config.BaseURL = ts.URL
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.RunWorker(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		ts.Close()
		_ = stateStore.Close()
	}()
	config := t.TempDir()
	run := func(args ...string) (string, error) {
		t.Helper()
		var out, stderr bytes.Buffer
		all := append([]string{"-C", config, "--server", ts.URL}, args...)
		err := cli.Run(ctx, all, &out, &stderr)
		return out.String(), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return out
	}
	// Authentication is seeded only in this test, never through a server route.
	token := auth.Token()
	if err = stateStore.Write(t.Context(), func(q *store.Queries) error {
		if e := q.PutUser(store.UserRow{ID: "test-user", Email: "alice@example.com", Data: store.UserData{Name: "Alice"}}); e != nil {
			return e
		}
		if e := q.PutIdentity("test-user", "test", "alice"); e != nil {
			return e
		}
		raw, e := json.Marshal(store.IdentitySessionData{})
		if e != nil {
			return e
		}
		return q.PutSession(store.SessionRow{ID: auth.Hash(token), Kind: "user", Status: "active", UserID: "test-user", Expires: time.Now().Add(time.Hour).UnixMilli(), Data: raw})
	}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	authDir := filepath.Join(home, ".config", "kioku", "auth")
	if err := os.MkdirAll(authDir, 0700); err != nil {
		t.Fatal(err)
	}
	initial, _ := json.Marshal(map[string]string{"server": ts.URL, "token": token})
	if err = os.WriteFile(filepath.Join(authDir, auth.Hash(ts.URL)+".json"), initial, 0600); err != nil {
		t.Fatal(err)
	}
	must("whoami")
	must("org", "create", "test-org")
	var stdout, stderr bytes.Buffer
	reserved := exec.CommandContext(t.Context(), binary, "-C", config, "--server", ts.URL, "org", "create", "assets")
	reserved.Stdout, reserved.Stderr = &stdout, &stderr
	var exit *exec.ExitError
	if err := reserved.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 || stdout.Len() != 0 ||
		!strings.HasPrefix(stderr.String(), "kioku: ") || !strings.Contains(stderr.String(), "reserved route names are unavailable") {
		t.Fatalf("reserved organization: err=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
	}
	for _, tag := range []string{"ja_JP", ""} {
		stdout.Reset()
		stderr.Reset()
		invalid := exec.CommandContext(t.Context(), binary, "-C", config, "--server", ts.URL, "-n", "test-org/test-project", "project", "create", "--wiki-language", tag)
		invalid.Env = append(os.Environ(), "LC_ALL=ja_JP.UTF-8")
		invalid.Stdout, invalid.Stderr = &stdout, &stderr
		if err := invalid.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 || stdout.Len() != 0 ||
			stderr.String() != "kioku: invalid wiki_language: expected a BCP 47 language tag\n" {
			t.Fatalf("invalid wiki language %q: err=%v stdout=%q stderr=%q", tag, err, stdout.String(), stderr.String())
		}
		if _, err := os.Stat(filepath.Join(config, ".kioku", "config")); !os.IsNotExist(err) {
			t.Fatalf("invalid wiki language %q changed the local binding: %v", tag, err)
		}
	}
	must("-n", "test-org/test-project", "project", "create")
	must("project", "share", "list")
	must("project", "share", "invite", "bob@example.com")
	b, err := os.ReadFile(filepath.Join(config, ".kioku", "config"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg cli.Config
	if err = json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"put", "capture", "delete"} {
		if _, err := run(cmd); err == nil {
			t.Fatal("retired command", cmd)
		}
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "test-session")
	t.Setenv("CLAUDE_PLUGIN_DATA", home)
	if err := os.MkdirAll(filepath.Join(home, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, filepath.Join(home, "bin", "kioku")); err != nil {
		t.Fatal(err)
	}
	must("session", "select")
	path := filepath.Join(home, "test-session.jsonl")
	stop := func(id string) {
		t.Helper()
		line := `{"type":"user","uuid":"` + id + `","toolUseResult":[{"type":"text","text":"tool metadata"}],"message":{"content":"release in April"}}` + "\n"
		file, e := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = file.WriteString(line); e != nil {
			t.Fatal(e)
		}
		if e = file.Close(); e != nil {
			t.Fatal(e)
		}
		cmd := exec.CommandContext(t.Context(), "sh", "../../plugin/hooks/kioku.sh", "stop")
		cmd.Stdin = strings.NewReader(`{"hook_event_name":"Stop","session_id":"test-session","transcript_path":"` + path + `"}`)
		if b, err := cmd.CombinedOutput(); err != nil || len(b) != 0 {
			t.Fatal(err, string(b))
		}
	}
	stop("one")
	stop("one")
	stop("two")
	if out := must("status"); !strings.Contains(out, `"inbox_count": 2`) {
		t.Fatal(out)
	}
	must("session", "disable")
	stop("three")
	if out := must("status"); !strings.Contains(out, `"inbox_count": 2`) {
		t.Fatal(out)
	}
	must("session", "enable")
	stop("four")
	if out := must("status"); !strings.Contains(out, `"inbox_count": 3`) {
		t.Fatal(out)
	}
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "codex-session")
	must("session", "select")
	codexPath := filepath.Join(home, "rollout.jsonl")
	if err := os.WriteFile(codexPath, []byte(`{"type":"response_item","payload":{"id":"codex-event","type":"message","role":"user","content":[{"type":"input_text","text":"release in May"}]}}
`), 0600); err != nil {
		t.Fatal(err)
	}
	hook := exec.CommandContext(t.Context(), binary, "session", "hook", "--event", "Stop", "--prompts", "../../codex-plugin/prompts")
	hook.Stdin = strings.NewReader(`{"hook_event_name":"Stop","session_id":"codex-session","transcript_path":"` + codexPath + `"}`)
	if b, err := hook.CombinedOutput(); err != nil || len(b) != 0 {
		t.Fatal(err, string(b))
	}
	if out := must("status"); !strings.Contains(out, `"inbox_count": 4`) {
		t.Fatal(out)
	}
	must("logout")
	if _, err = run("whoami"); err == nil {
		t.Fatal("logout did not revoke session")
	}
}
