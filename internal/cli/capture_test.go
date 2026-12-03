package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/source"
)

// fakeCaptureClaude installs a shell fixture; it never invokes Claude Code.
func fakeCaptureClaude(t *testing.T, output string, status int) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := `#!/bin/sh
printf '%s\000' "$@" > "$CAPTURE_TEST_LOG.args"
pwd > "$CAPTURE_TEST_LOG.cwd"
printf '%s' "${CLAUDE_CODE_SESSION_ID-unset}" > "$CAPTURE_TEST_LOG.sid"
IFS= read -r line && exit 9
printf '%s' "$CAPTURE_TEST_OUTPUT"
if [ "$CAPTURE_TEST_STATUS" != 0 ]; then printf 'Workspace not trusted\n' >&2; fi
exit "$CAPTURE_TEST_STATUS"
`
	path := filepath.Join(dir, "claude")
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("CAPTURE_TEST_LOG", log)
	t.Setenv("CAPTURE_TEST_OUTPUT", output)
	t.Setenv("CAPTURE_TEST_STATUS", strconv.Itoa(status))
	t.Setenv("CLAUDE_PLUGIN_ROOT", dir)
	return log
}

type fetchTestTransport http.HandlerFunc

func TestCaptureLaunchErrorAcknowledgesOnlyMatchingChild(t *testing.T) {
	a := projectEntryApp(t)
	if err := a.recordCaptureLaunchError(errors.New("fixture failure"), false); err != nil {
		t.Fatal(err)
	}
	if a.acknowledgeCaptureLaunchError(os.Getpid() + 1) {
		t.Fatal("acknowledged the failure of a different process")
	}
	if !a.acknowledgeCaptureLaunchError(os.Getpid()) || a.acknowledgeCaptureLaunchError(0) {
		t.Fatal("expected exactly one notification of the failure")
	}
	if got := a.lastCaptureLaunchError(); got != "fixture failure" {
		t.Fatal("lost the failure reason after notification:", got)
	}
}

func (h fetchTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	h(w, r)
	response := w.Result()
	response.Request = r
	return response, nil
}

func TestCaptureKeepsResultTokensAndPackagingRequiresUniqueMarkers(t *testing.T) {
	t.Run("exact command prompt", func(t *testing.T) {
		const want = "Row 1: https://example.com/page?a=1&b=2\n" +
			"Fetch a public HTTPS source. Use Read on the file shown on the first stdout line.\n" +
			"```sh\n" +
			"/bin/kioku capture fetch 'https://example.com/page?a=1&b=2' --capture-token token --dir '/capture dir' --out '/capture dir/source-001.input.raw'\n" +
			"```\n" +
			"Use Write to save the Markdown at /capture dir/source-001.md.\n" +
			"put:\n" +
			"```sh\n" +
			"/bin/kioku -n org/p capture put --capture-token token --source 'https://example.com/page?a=1&b=2' '/capture dir/source-001.md'\n" +
			"```\n" +
			"capture result after confirmed acceptance:\n" +
			"```sh\n" +
			"/bin/kioku -n org/p capture result --capture-token token --result accepted 'https://example.com/page?a=1&b=2'\n" +
			"```\n" +
			"For unsaved or skipped, replace accepted with the result and insert --reason '<reason>' immediately after it.\n" +
			"Row 2: https://claude.ai/artifact/fixture\n" +
			"Use Write to save the Markdown at /capture dir/source-002.md.\n" +
			"put:\n" +
			"```sh\n" +
			"/bin/kioku -n org/p capture put --capture-token token --source https://claude.ai/artifact/fixture '/capture dir/source-002.md'\n" +
			"```\n" +
			"capture result after confirmed acceptance:\n" +
			"```sh\n" +
			"/bin/kioku -n org/p capture result --capture-token token --result accepted https://claude.ai/artifact/fixture\n" +
			"```\n" +
			"For unsaved or skipped, replace accepted with the result and insert --reason '<reason>' immediately after it."
		rows := []queueRow{{Source: "https://example.com/page?a=1&b=2"}, {Source: "https://claude.ai/artifact/fixture"}}
		if got := captureCommands("/bin/kioku", "/bin/kioku -n org/p", "/capture dir", "token", rows); got != want {
			t.Errorf("captureCommands = %q, want %q", got, want)
		}
	})
	t.Run("English command errors", func(t *testing.T) {
		projectRunHome(t)
		useTerminalLocale(t, "", "", "ja")
		a := projectEntryApp(t)
		if err := ensureDirectory(a.metadataDir()); err != nil {
			t.Fatal(err)
		}
		if err := a.saveProjectConfig(); err != nil {
			t.Fatal(err)
		}
		lock := startTestCapture(t, a, time.Now(), "https://example.com/source")
		const missing = "https://example.com/missing"
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"put", "--capture-token", lock.Token, "--source", missing, "source.md"}, "put: source is not in the capture snapshot"},
			{[]string{"result", "--capture-token", lock.Token, "--result", "skipped", "--reason", "not a document", missing}, "capture result: source is not in the capture snapshot"},
			{[]string{"put"}, "usage: kioku capture put --capture-token TOKEN --source SOURCE FILE"},
			{[]string{"result"}, "usage: kioku capture result --capture-token TOKEN --result accepted|unsaved|skipped [--reason TEXT] SOURCE"},
		} {
			out, stderr, err := runProjectCLI(append([]string{"-C", a.Dir, "capture"}, tc.args...)...)
			if out != "" || stderr != "" || err == nil || err.Error() != tc.want {
				t.Errorf("capture %s: stdout=%q stderr=%q err=%v, want %q", tc.args[0], out, stderr, err, tc.want)
			}
		}
	})
	for _, tc := range []struct {
		name, offset, outcome string
		size, status          int
	}{
		{"below_limit", "+09:00", "accepted", 1<<20 - 1, http.StatusAccepted},
		{"at_limit", "-05:30", "accepted", 1 << 20, http.StatusAccepted},
		{"over_limit", "Z", "unsaved", 1<<20 + 1, 0},
		{"no_offset", "", "unsaved", 256, 0},
		{"not_confirmed", "Z", "unsaved", 256, http.StatusOK},
		{"request_failed", "Z", "unsaved", 256, http.StatusInternalServerError},
		{"not_a_document", "Z", "skipped", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const src = "https://example.com/source"
			a := projectEntryApp(t)
			var out bytes.Buffer
			a.Out = &out
			lock := startTestCapture(t, a, time.Now(), src, "https://example.com/other")
			args := []string{"--capture-token", lock.Token, "--result"}
			if err := a.captureResult(append(slices.Clone(args), "accepted", src)); err == nil {
				t.Fatal("accepted without a receipt")
			}

			calls := 0
			if tc.size != 0 {
				stamp := "2026-11-29T01:02:03" + tc.offset
				doc := fmt.Sprintf("---\nsource_url: %s\ntitle: Example\nfetched_at: %s\nupdated_at: %s\n---\nOriginal update time unavailable. Using fetch time.\n\n---\ntitle: 原文\n---\n", src, stamp, stamp)
				fill := tc.size - len(doc)
				doc += strings.Repeat("文", fill/3) + strings.Repeat("x", fill%3)
				a.Client = &http.Client{Transport: fetchTestTransport(func(w http.ResponseWriter, r *http.Request) {
					calls++
					var input model.PutRequest
					if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.File == nil || input.File.Content != doc {
						t.Error("submitted source changed", err)
					}
					if tc.status == 0 {
						t.Error("invalid source was submitted")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					w.WriteHeader(tc.status)
				})}
				dir, _, err := captureSnapshot(lock.Token, a.captureTmp(lock.Token))
				if err != nil {
					t.Fatal(err)
				}
				file := filepath.Join(dir, "source.md")
				if err := os.WriteFile(file, []byte(doc), 0600); err != nil {
					t.Fatal(err)
				}
				err = a.capturePut([]string{"--capture-token", lock.Token, "--source", src, file})
				if tc.outcome == "accepted" {
					if err != nil || out.String() != "accepted "+src+"\n" {
						t.Fatal(err, out.String())
					}
				} else if err == nil || out.Len() != 0 {
					t.Fatal("unexpected receipt", err, out.String())
				}
			}
			if (tc.status == 0 && calls != 0) || (tc.status != 0 && calls != 1) {
				t.Fatalf("submit calls = %d", calls)
			}

			args = append(args, tc.outcome)
			if tc.outcome != "accepted" {
				if err := a.captureResult(append(slices.Clone(args), src)); err == nil {
					t.Fatal("reported without a reason")
				}
				args = append(args, "--reason", "fixture reason")
			}
			args = append(args, src)
			for range 2 {
				if err := a.captureResult(args); err != nil {
					t.Fatal(err)
				}
			}
			log, err := os.ReadFile(filepath.Join(a.metadataDir(), "capture.log"))
			if err != nil || strings.Count(string(log), tc.outcome+" "+src) != 1 {
				t.Fatal("expected one recorded result", string(log), err)
			}
		})
	}
	t.Run("agent instructions", func(t *testing.T) {
		data, err := os.ReadFile("../../prompts/capture-run.txt")
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"HTTP 202", "accepted", "unsaved", "skipped", "exactly once", "Do not retry in the same session.", "1 MiB", "RFC 3339", "use the fetch time", "original frontmatter"} {
			if !strings.Contains(string(data), want) {
				t.Errorf("capture instructions missing %q", want)
			}
		}
	})
}

func BenchmarkBeginCapture(b *testing.B) {
	a := &App{Dir: b.TempDir(), Config: Config{Namespace: "org/p"}, Out: io.Discard}
	if err := a.ensureProject(); err != nil {
		b.Fatal(err)
	}
	now := time.Now().UTC()
	rows := make([]queueRow, 512)
	for i := range rows {
		rows[i] = queueRow{Date: "2026-11-28", Source: fmt.Sprintf("https://example.com/%d", i), State: queueQueued}
	}
	data := formatQueue(rows)
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		if err := os.WriteFile(a.queuePath(), data, 0600); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		lock, _, err := a.beginCapture(now)
		if err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if err := a.releaseCapture(lock.Token); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

func TestCaptureRun(t *testing.T) {
	setup := func(t *testing.T, n int) *App {
		t.Helper()
		sessionTestEnv(t)
		t.Setenv("TMPDIR", t.TempDir())
		a := projectEntryApp(t)
		a.Config.Namespace = "org/a"
		a.Out = &bytes.Buffer{}
		if err := ensureDirectory(a.metadataDir()); err != nil {
			t.Fatal(err)
		}
		var rows []queueRow
		for i := range n {
			rows = append(rows, queueRow{"2026-11-18", fmt.Sprintf("https://x.example/%d", i), 0, queueQueued, ""})
		}
		if err := os.WriteFile(filepath.Join(a.metadataDir(), "queue.tsv"), formatQueue(rows), 0600); err != nil {
			t.Fatal(err)
		}
		return a
	}
	t.Run("missing plugin root does not launch without the guard", func(t *testing.T) {
		a := setup(t, 1)
		log := fakeCaptureClaude(t, "backgrounded · 1a2b3c4d\n", 0)
		t.Setenv("CLAUDE_PLUGIN_ROOT", "")
		before, err := os.ReadFile(a.queuePath())
		if err != nil {
			t.Fatal(err)
		}
		if err := a.captureRun(t.TempDir(), time.Now()); err == nil || !strings.Contains(err.Error(), "CLAUDE_PLUGIN_ROOT") {
			t.Fatalf("want missing plugin root error, got %v", err)
		}
		if _, err := os.Stat(log + ".args"); !os.IsNotExist(err) {
			t.Fatalf("launcher should not run: %v", err)
		}
		after, err := os.ReadFile(a.queuePath())
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("queue changed: %q, %v", after, err)
		}
	})
	t.Run("launch passes capture context and guard in settings", func(t *testing.T) {
		a := setup(t, 1)
		a.Config.Server = "https://kioku.example"
		log := fakeCaptureClaude(t, "backgrounded · 1a2b3c4d\n", 0)
		root := t.TempDir()
		t.Setenv("CLAUDE_PLUGIN_ROOT", root)
		tool, err := captureToolSource("mcp__linear__get_issue", json.RawMessage(`{"id":42}`))
		if err != nil {
			t.Fatal(err)
		}
		if err := a.registerQueueSource(tool, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := a.captureRun(t.TempDir(), time.Now()); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(log + ".args")
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
		tools := slices.Index(args, "--tools")
		if tools < 0 || tools+1 >= len(args) || args[tools+1] != "Artifact,Bash,Read,Write" {
			t.Fatal("capture must restrict built-in tools independently of permission rules", args)
		}
		at := slices.Index(args, "--settings")
		if at < 0 || at+1 >= len(args) {
			t.Fatal("missing capture hook settings", args)
		}
		var settings struct {
			Env   map[string]string
			Hooks map[string][]struct {
				Matcher string
				Hooks   []struct {
					Type, Command, OnFailure string
					Async                    bool
				}
			}
		}
		if err := json.Unmarshal([]byte(args[at+1]), &settings); err != nil {
			t.Fatal(err)
		}
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		dir := settings.Env[captureDirEnv]
		command := shellQuote(exe) + " --server https://kioku.example"
		project := command + " -C " + shellQuote(a.Dir) + " -n org/a"
		if settings.Env[captureModeEnv] != "1" || !filepath.IsAbs(dir) || settings.Env["KIOKU_CAPTURE_CLI"] != exe ||
			settings.Env[captureCommandEnv] != command || settings.Env[captureProjectCommandEnv] != project {
			t.Fatal(settings.Env)
		}
		if _, _, err := captureSnapshot(filepath.Base(dir), dir); err != nil {
			t.Fatal(err)
		}
		pre := settings.Hooks["PreToolUse"]
		if len(pre) != 1 || pre[0].Matcher != "^(Artifact|mcp__.*|Bash|Read|Write)$" || len(pre[0].Hooks) != 1 ||
			pre[0].Hooks[0].Type != "command" || pre[0].Hooks[0].Async || pre[0].Hooks[0].OnFailure != "block" ||
			pre[0].Hooks[0].Command != "sh "+shellQuote(filepath.Join(root, "hooks", "kioku.sh"))+" tool-guard" {
			t.Fatal(settings)
		}
		if !slices.Contains(args, "--plugin-dir") || !slices.Contains(args, root) ||
			!slices.Contains(args, "mcp__linear__*") || slices.Contains(args, "mcp__linear__get_issue") ||
			!strings.Contains(args[len(args)-1], "modifiedTime") ||
			!strings.Contains(args[len(args)-1], dir+"/artifact-001") ||
			strings.Contains(args[len(args)-1], "Do not pass out_dir") ||
			strings.Contains(args[len(args)-1], "capture unlock") {
			t.Fatal(args)
		}
	})
	t.Run("tool source stays literal and out of launch arguments", func(t *testing.T) {
		a := setup(t, 1)
		log := fakeCaptureClaude(t, "backgrounded · 1a2b3c4d\n", 0)
		input := json.RawMessage(`{"query":"` + strings.Repeat("x", 3500) + `"}`)
		src, err := captureToolSource("mcp__fixture__get_document", input)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.registerQueueSource(src, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := a.captureRun(t.TempDir(), time.Now()); err != nil {
			t.Fatal(err)
		}
		args, err := os.ReadFile(log + ".args")
		if err != nil || len(args) > 16<<10 {
			t.Fatal(len(args), err)
		}
		lock, err := readCaptureLock(a.captureLockPath())
		if err != nil || lock == nil {
			t.Fatal(lock, err)
		}
		path := filepath.Join(a.captureTmp(lock.Token), captureInstructionsFile)
		body, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(body), src) || !strings.Contains(string(body), "--source "+shellQuote(src)) {
			t.Fatal(len(body), err)
		}
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal(info, err)
		}
		if err := a.captureResult([]string{"--capture-token", lock.Token, "--result", "unsaved", "--reason", "fixture", src}); err != nil {
			t.Fatal(err)
		}
		rows, err := readQueue(a.queuePath(), true)
		if err != nil || len(rows) != 2 || rows[1].Source != src || rows[1].Attempts != 1 || rows[1].Reason != "fixture" {
			t.Fatal(len(rows), err)
		}
	})
	t.Run("I14_missing_id", func(t *testing.T) {
		a := setup(t, 5)
		fakeCaptureClaude(t, "started without id\n", 0)
		if err := a.captureRun(t.TempDir(), time.Now()); err != nil {
			t.Fatal(err)
		}
		lock, err := readCaptureLock(filepath.Join(a.metadataDir(), "capture.lock"))
		if err != nil || lock.BgID != "" {
			t.Fatal(lock, err)
		}
		if got := a.Out.(*bytes.Buffer).String(); got != "Started kioku-capture in the background (org/a, 5 sources, ID unknown). Check capture.log.\n" {
			t.Fatal(got)
		}

	})
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprintf("E35_launch_failure/missing=%v", missing), func(t *testing.T) {
			a := setup(t, 5)
			fakeCaptureClaude(t, "", 1)
			if missing {
				t.Setenv("PATH", t.TempDir())
			}
			queue := filepath.Join(a.metadataDir(), "queue.tsv")
			before, _ := os.ReadFile(queue)
			err := a.captureRun(t.TempDir(), time.Now())
			want := "capture run: claude --bg failed: Workspace not trusted"
			if missing {
				want = "capture run: claude not found"
			}
			if err == nil || err.Error() != want || a.Out.(*bytes.Buffer).Len() != 0 {
				t.Fatal(err, a.Out)
			}
			if _, err := os.Stat(filepath.Join(a.metadataDir(), "capture.lock")); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			after, _ := os.ReadFile(queue)
			if !bytes.Equal(before, after) {
				t.Fatal("launch failure removed queue")
			}
		})
	}
	t.Run("E36_exclusive_stale_replacement", func(t *testing.T) {
		a := setup(t, 5)
		now := time.Now().UTC()
		path := filepath.Join(a.metadataDir(), "capture.lock")
		writeHookFixture(t, path, captureLock{PID: 123, StartedAt: now.Add(-time.Hour), BgID: "aaaaaaaa"})
		errs := make(chan error, 8)
		for range 8 {
			go func() { _, err := acquireCaptureLock(path, now); errs <- err }()
		}
		successes := 0
		for range 8 {
			err := <-errs
			if err == nil {
				successes++
			} else if !errors.Is(err, errCaptureBusy) {
				t.Fatal(err)
			}
		}
		if successes != 1 {
			t.Fatal(successes)
		}
	})
	t.Run("R2_fetch_confined_https", func(t *testing.T) {
		a := setup(t, 1)
		lock, err := acquireCaptureLock(filepath.Join(a.metadataDir(), "capture.lock"), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		tmp, err := a.prepareCaptureTmp(lock.Token)
		if err != nil {
			t.Fatal(err)
		}
		const origin = "https://example.com"
		const private = "https://127.0.0.1"
		transport := fetchTestTransport(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" {
				t.Error(r.Method)
			}
			switch r.URL.Path {
			case "/chain":
				left, _ := strconv.Atoi(r.URL.Query().Get("left"))
				if left > 0 {
					http.Redirect(w, r, "/chain?left="+strconv.Itoa(left-1), http.StatusFound)
				} else {
					_, _ = fmt.Fprint(w, "source body")
				}
			case "/foreign":
				http.Redirect(w, r, "https://example.invalid/", http.StatusFound)
			case "/downgrade":
				http.Redirect(w, r, "http://"+r.Host+"/ok", http.StatusFound)
			case "/redirect":
				http.Redirect(w, r, "https://"+r.Host+"/ok", http.StatusFound)
			case "/large":
				w.Header().Set("Content-Length", strconv.Itoa(maxFetchBytes+1))
			case "/chunked":
				w.(http.Flusher).Flush()
				_, _ = io.CopyN(w, strings.NewReader(strings.Repeat("x", maxFetchBytes+1)), maxFetchBytes+1)
			default:
				_, _ = fmt.Fprint(w, "source body")
			}
		})
		snapshot := []queueRow{{"2026-11-18", private, 0, queueQueued, ""}}
		for _, path := range []string{"", "/ok", "/redirect", "/downgrade", "/foreign", "/large", "/chunked", "/chain?left=9", "/chain?left=10"} {
			snapshot = append(snapshot, queueRow{"2026-11-18", origin + path, 0, queueQueued, ""})
		}
		if err := a.saveCaptureSnapshot(lock.Token, snapshot); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name, path, out string
			ok              bool
		}{
			{"redirect_nine", "/chain?left=9", "nine", true}, {"redirect_ten", "/chain?left=10", "ten", false}, {"https", "/ok", "ok", true}, {"foreign_redirect", "/foreign", "foreign", false}, {"not_in_snapshot", "/secret", "secret", false}, {"https_redirect", "/redirect", "redirect", true}, {"downgrade", "/downgrade", "bad", false}, {"size_header", "/large", "large", false}, {"size_chunked", "/chunked", "chunked", false}, {"escape", "/ok", "../outside", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				err := fetchURL(context.Background(), transport, origin+tc.path, tmp, tc.out)
				if (err == nil) != tc.ok {
					t.Fatal(err)
				}
				if tc.ok {
					info, err := os.Stat(filepath.Join(tmp, tc.out))
					if err != nil || info.Mode().Perm() != 0600 {
						t.Fatal(info, err)
					}
				}
			})
		}
		outside := filepath.Join(t.TempDir(), "outside")
		if err := os.WriteFile(outside, []byte("untouched"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(tmp, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Dir(outside), filepath.Join(tmp, "dirlink")); err != nil {
			t.Fatal(err)
		}
		for _, out := range []string{"link", "dirlink/outside", "ok"} {
			if err := fetchURL(context.Background(), transport, origin, tmp, out); err == nil {
				t.Fatal("accepted existing file or symlink", out)
			}
		}
		if data, _ := os.ReadFile(outside); string(data) != "untouched" {
			t.Fatal(string(data))
		}

		if err := a.capturePut([]string{"--capture-token", lock.Token, outside}); err == nil {
			t.Fatal("capture put accepted outside file")
		}
		if err := fetchCommand(context.Background(), []string{private, "--capture-token", lock.Token, "--out", "private", "--dir", tmp}); err == nil ||
			(!strings.Contains(err.Error(), "public HTTPS") && !strings.Contains(err.Error(), "private address")) {
			t.Fatal("production fetch must not accept private destinations", err)
		}
		if err := fetchURL(t.Context(), transport, private, tmp, "private"); err == nil || !strings.Contains(err.Error(), "private address") {
			t.Fatal("custom transport must not bypass URL validation", err)
		}
		for _, path := range []string{outside, filepath.Join(tmp, "link"), filepath.Join(tmp, "dirlink/outside")} {
			if _, err := readCaptureSource(tmp, path); err == nil {
				t.Fatal("capture put read outside or symlink", path)
			}
		}
		if data, err := readCaptureSource(tmp, filepath.Join(tmp, "ok")); err != nil || string(data) != "source body" {
			t.Fatal(string(data), err)
		}

		if err := fetchCommand(context.Background(), []string{origin, "--capture-token", lock.Token, "--out", "x", "--dir", filepath.Dir(outside)}); err == nil {
			t.Fatal("accepted foreign --dir")
		}
		if err := fetchURL(context.Background(), nil, "http://example.invalid", tmp, "http"); err == nil {
			t.Fatal("accepted http")
		}
	})
	t.Run("lingering_supervisor", func(t *testing.T) {
		a := setup(t, 1)
		log := fakeCaptureClaude(t, "", 0)
		oldDelay := captureWaitDelay
		captureWaitDelay = 100 * time.Millisecond
		t.Cleanup(func() {
			captureWaitDelay = oldDelay
			data, err := os.ReadFile(log + ".pid")
			if err != nil {
				t.Error(err)
				return
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Error(err)
				return
			}
			process, err := os.FindProcess(pid)
			if err == nil {
				_ = process.Kill()
			}
		})
		script := "#!/bin/sh\n/bin/sleep 7 &\nprintf '%s\\n' \"$!\" > \"$CAPTURE_TEST_LOG.pid\"\nprintf 'backgrounded · 1a2b3c4d\\n'\nexit 0\n"
		if err := os.WriteFile(filepath.Join(filepath.Dir(log), "claude"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := a.captureRun(t.TempDir(), time.Now()); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatal("blocked on supervisor", elapsed)
		}
		lock, _ := readCaptureLock(filepath.Join(a.metadataDir(), "capture.lock"))
		if lock == nil || lock.BgID != "1a2b3c4d" {
			t.Fatal(lock)
		}
	})
	t.Run("R4_github_blob_fetch", func(t *testing.T) {
		a := setup(t, 1)
		lock, err := acquireCaptureLock(a.captureLockPath(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		tmp, err := a.prepareCaptureTmp(lock.Token)
		if err != nil {
			t.Fatal(err)
		}
		original := "https://github.com/owner/repo/blob/abc123/docs/source.md"
		if err := a.saveCaptureSnapshot(lock.Token, []queueRow{{"2026-11-18", original, 0, queueQueued, ""}}); err != nil {
			t.Fatal(err)
		}
		requests := 0
		transport := fetchTestTransport(func(w http.ResponseWriter, r *http.Request) {
			requests++
			if r.Host != "raw.githubusercontent.com" || r.URL.Path != "/owner/repo/abc123/docs/source.md" {
				t.Error(r.Host, r.URL)
			}
			_, _ = fmt.Fprint(w, "raw source")
		})
		if err := fetchURL(context.Background(), transport, original, tmp, "source"); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(tmp, "source"))
		if err != nil || string(data) != "raw source" || requests != 1 {
			t.Fatal(string(data), requests, err)
		}
		if err := fetchURL(context.Background(), transport, "https://raw.githubusercontent.com/owner/repo/abc123/docs/source.md", tmp, "direct"); err == nil || requests != 1 {
			t.Fatal("accepted URL outside snapshot", err)
		}
	})
	t.Run("R8_capture_source_and_extensions", func(t *testing.T) {
		a := setup(t, 0)
		now := time.Now()
		original := "https://github.com/owner/repo/blob/main/docs/source.md"
		raw := "https://raw.githubusercontent.com/owner/repo/main/docs/source.md"
		if err := a.registerQueueSource(original, now); err != nil {
			t.Fatal(err)
		}
		lock, _, err := a.beginCapture(now)
		if err != nil {
			t.Fatal(err)
		}
		tmp, _, err := captureSnapshot(lock.Token, a.captureTmp(lock.Token))
		if err != nil {
			t.Fatal(err)
		}
		writes := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writes++
			var request model.PutRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			doc, err := source.FileWithProvenance(request.File.Name, request.File.Content)
			if err != nil || doc.URL != original || !strings.HasSuffix(request.File.Content, "Evidence") {
				t.Error(doc, err, request.File.Content)
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprint(w, "{}")
		}))
		defer server.Close()
		a.Config.Server, a.Client, a.ctx = server.URL, server.Client(), context.Background()
		file := filepath.Join(tmp, "source.md")
		for _, u := range []string{original, raw} {
			if err := os.WriteFile(file, []byte(SourceContentForTest(u, "Evidence")), 0600); err != nil {
				t.Fatal(err)
			}
			if err := a.capturePut([]string{"--capture-token", lock.Token, "--source", original, file}); (err == nil) != (u == original) {
				t.Fatal(err, u)
			}
		}
		if writes != 1 {
			t.Fatal(writes)
		}
		for _, tc := range []struct{ path, mime, ext string }{
			{"/a.PDF?download=1", "text/plain", ".pdf"},
			{"/a.png", "", ".png"}, {"/a.jpg", "", ".jpg"}, {"/a.jpeg", "", ".jpeg"},
			{"/a.gif", "", ".gif"}, {"/a.webp", "", ".webp"}, {"/a.md", "", ".md"},
			{"/a.txt", "", ".txt"}, {"/a.html", "", ".html"},
			{"/download", "application/pdf", ".pdf"}, {"/download", "image/png", ".png"},
			{"/download", "image/jpeg", ".jpg"}, {"/download", "image/gif", ".gif"},
			{"/download", "image/webp", ".webp"}, {"/download", "text/markdown", ".md"},
			{"/download", "text/plain; charset=utf-8", ".txt"},
			{"/download", "application/octet-stream", ".raw"},
		} {
			t.Run(tc.path+tc.mime, func(t *testing.T) {
				if got := captureFetchExtension("https://example.com"+tc.path, tc.mime); got != tc.ext {
					t.Fatal(got, tc.ext)
				}
			})
		}
		const downloadURL = "https://example.com/download"
		transport := fetchTestTransport(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = fmt.Fprint(w, "%PDF-test")
		})
		if err := a.saveCaptureSnapshot(lock.Token, []queueRow{{"2026-11-18", downloadURL, 0, queueQueued, ""}}); err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := fetchURL(context.Background(), transport, downloadURL, tmp, "download.raw", &output); err != nil {
			t.Fatal(err)
		}
		want := filepath.Join(tmp, "download.pdf")
		data, err := os.ReadFile(want)
		if err != nil || string(data) != "%PDF-test" || !strings.HasPrefix(output.String(), want+"\nfetched_at: ") {
			t.Fatal(err, output.String(), string(data))
		}
		if _, err := os.Stat(filepath.Join(tmp, "download.raw")); !os.IsNotExist(err) {
			t.Fatal(err)
		}
		commands := captureCommands("'/bin/kioku'", "'/bin/kioku' -C '/p' -n org/a", tmp, lock.Token, []queueRow{{"2026-11-18", original, 0, queueQueued, ""}})
		if !strings.Contains(commands, "source-001.input.md") || !strings.Contains(commands, "source-001.md") ||
			!strings.Contains(commands, "Use Read on the file shown on the first stdout line.") {
			t.Fatal(commands)
		}
	})
	t.Run("R9_fetch_timestamps", func(t *testing.T) {
		a := setup(t, 1)
		lock, err := acquireCaptureLock(a.captureLockPath(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		tmp, err := a.prepareCaptureTmp(lock.Token)
		if err != nil {
			t.Fatal(err)
		}
		const origin = "https://example.com"
		transport := fetchTestTransport(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/valid":
				w.Header().Set("Last-Modified", "Wed, 18 Nov 2026 03:04:05 GMT")
			case "/invalid":
				w.Header().Set("Last-Modified", "not a timestamp")
			}
			_, _ = fmt.Fprint(w, "source")
		})
		var rows []queueRow
		for _, name := range []string{"valid", "missing", "invalid"} {
			rows = append(rows, queueRow{"2026-11-18", origin + "/" + name, 0, queueQueued, ""})
		}
		if err := a.saveCaptureSnapshot(lock.Token, rows); err != nil {
			t.Fatal(err)
		}
		for _, row := range rows {
			t.Run(filepath.Base(row.Source), func(t *testing.T) {
				var output bytes.Buffer
				name := filepath.Base(row.Source) + ".txt"
				before := time.Now().UTC().Truncate(time.Second)
				if err := fetchURL(context.Background(), transport, row.Source, tmp, name, &output); err != nil {
					t.Fatal(err)
				}
				after := time.Now().UTC()
				lines := strings.Split(strings.TrimSuffix(output.String(), "\n"), "\n")
				wantLines := 2
				if name == "valid.txt" {
					wantLines = 3
				}
				if len(lines) != wantLines || lines[0] != filepath.Join(tmp, name) || !strings.HasPrefix(lines[1], "fetched_at: ") {
					t.Fatal(output.String())
				}
				stamp := strings.TrimPrefix(lines[1], "fetched_at: ")
				fetched, err := time.Parse(time.RFC3339, stamp)
				if err != nil || !strings.HasSuffix(stamp, "Z") || fetched.Before(before) || fetched.After(after) {
					t.Fatal(stamp, err, before, after)
				}
				if wantLines == 3 && lines[2] != "last_modified: 2026-11-18T03:04:05Z" {
					t.Fatal(output.String())
				}
			})
		}
	})
}
