package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func useTerminalLocale(t *testing.T, all, messages, lang string) {
	t.Helper()
	t.Setenv("LC_ALL", all)
	t.Setenv("LC_MESSAGES", messages)
	t.Setenv("LANG", lang)
	t.Setenv("LANGUAGE", "ja")
}

func TestPutEmptyDirectoryIsEnglishWithoutMutation(t *testing.T) {
	projectRunHome(t)
	dir, empty := t.TempDir(), t.TempDir()
	a := &App{Dir: dir, Config: Config{Server: defaultServer, Namespace: "org/p"}}
	if err := a.ensureProject(); err != nil {
		t.Fatal(err)
	}
	config := []byte(`{"server":"https://kioku.magicians.ee","namespace":"org/p"}`)
	name := filepath.Join(a.metadataDir(), "config")
	if err := os.WriteFile(name, config, 0600); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en_US.UTF-8", "ja_JP.UTF-8"} {
		t.Run(lang, func(t *testing.T) {
			useTerminalLocale(t, "", "", lang)
			out, stderr, err := runProjectCLI("-C", dir, "put", empty)
			if err == nil || !strings.Contains(err.Error(), "unknown command") || stderr != "" || out != "" {
				t.Fatalf("stdout=%q stderr=%q err=%v", out, stderr, err)
			}
			if data, err := os.ReadFile(name); err != nil || !bytes.Equal(data, config) {
				t.Fatal("put changed config", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "inbox")); !os.IsNotExist(err) {
				t.Fatal("put changed inbox", err)
			}
		})
	}
}

func TestHelpUsageAndFlagErrorsAreEnglish(t *testing.T) {
	projectRunHome(t)
	t.Chdir(t.TempDir())
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			useTerminalLocale(t, "", "", lang)
			out, stderr, err := runProjectCLI("put")
			if out != "" || stderr != "" || err == nil || err.Error() != `unknown command "put"; run kioku help` {
				t.Fatalf("put stdout=%q stderr=%q err=%v", out, stderr, err)
			}
			out, stderr, err = runProjectCLI("-h")
			if err != nil || !strings.Contains(out, "shared project context") || !strings.Contains(out, "project create [--description TEXT] [--wiki-language TAG]") ||
				!strings.Contains(out, "defaults to en when omitted") || !strings.Contains(stderr, "-server") {
				t.Fatalf("help stdout=%q stderr=%q err=%v", out, stderr, err)
			}
			out, stderr, err = runProjectCLI("view", "help")
			if err != nil || stderr != "" || !strings.HasPrefix(out, "Usage: kioku [-n ORG/PROJECT] view COMMAND") {
				t.Fatalf("view help stdout=%q stderr=%q err=%v", out, stderr, err)
			}
			out, stderr, err = runProjectCLI("--what")
			if out != "" || !strings.Contains(stderr, "flag provided but not defined: -what") || err == nil || !strings.Contains(err.Error(), "flag provided but not defined: -what") {
				t.Fatalf("flag stdout=%q stderr=%q err=%v", out, stderr, err)
			}
		})
	}
}

func TestProjectCreateWikiLanguageIgnoresLocale(t *testing.T) {
	projectRunHome(t)
	for _, tc := range []struct {
		name     string
		locale   [4]string
		explicit bool
		failSave bool
	}{
		{name: "no locale"},
		{name: "LC_ALL only", locale: [4]string{"ja_JP.UTF-8", "", "", ""}},
		{name: "LC_MESSAGES only", locale: [4]string{"", "fr_CA.UTF-8", "", ""}},
		{name: "LANG only", locale: [4]string{"", "", "de_DE.UTF-8", ""}},
		{name: "LANGUAGE only", locale: [4]string{"", "", "", "es:ja"}},
		{name: "explicit tag without locale", explicit: true},
		{name: "explicit tag with locale", locale: [4]string{"ja_JP.UTF-8", "fr", "de", "es:ja"}, explicit: true},
		{name: "save failure", failSave: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG", "LANGUAGE"} {
				t.Setenv(key, tc.locale[i])
			}
			const tag = "EN-gb"
			want := map[string]string{"name": "org/created"}
			if tc.explicit {
				want["wiki_language"] = tag
			}
			dir := t.TempDir()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var input map[string]string
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil || r.Method != http.MethodPost ||
					r.URL.Path != "/api/projects" || len(input) != len(want) ||
					input["name"] != want["name"] || input["wiki_language"] != want["wiki_language"] {
					t.Errorf("create request %s %s %v, want POST /api/projects %v: %v", r.Method, r.URL.Path, input, want, err)
				}
				if tc.failSave {
					if err := os.Mkdir(filepath.Join(dir, ".kioku", "config"), 0700); err != nil {
						t.Error(err)
					}
				}
				w.WriteHeader(http.StatusCreated)
				_, _ = fmt.Fprint(w, `{"namespace":"org/created"}`)
			}))
			defer server.Close()
			args := []string{"--server", server.URL, "-C", dir, "-n", "org/created", "project", "create", "--description", "local only"}
			if tc.explicit {
				args = append(args, "--wiki-language", tag)
			}
			out, stderr, err := runProjectCLI(args...)
			if tc.failSave {
				want := "saving .kioku/config failed"
				if out != "" || stderr != "" || err == nil || !strings.Contains(err.Error(), want) ||
					!strings.Contains(err.Error(), "kioku -C "+shellQuote(dir)+" --server "+server.URL+" -n org/created pull") {
					t.Fatalf("save failure stdout=%q stderr=%q err=%v", out, stderr, err)
				}
			} else if err != nil || stderr != "" || out != "org/created\n"+dir+"\n" {
				t.Fatalf("create stdout=%q stderr=%q err=%v", out, stderr, err)
			}
		})
	}
}

func TestProjectSetDistinguishesChangedNoopAndFailureWithoutWritingConfig(t *testing.T) {
	home := projectRunHome(t)
	useTerminalLocale(t, "", "", "en")
	var mu sync.Mutex
	var calls int
	runDir, conflictDir, targetDir := t.TempDir(), t.TempDir(), t.TempDir()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input map[string]string
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || r.Method != http.MethodPatch ||
			r.URL.Path != "/api/projects/org/target" || (input["wiki_language"] != "EN-gb" && input["wiki_language"] != "invalid_tag") || len(input) != 1 ||
			r.Header.Get("Authorization") != "Bearer human-token" {
			t.Errorf("PATCH %s %s %v %v", r.Method, r.URL.Path, input, err)
		}
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		switch n {
		case 1, 2:
			_, _ = fmt.Fprint(w, `{"namespace":"org/target","wiki_language":"en-GB"}`)
		case 3:
			w.WriteHeader(http.StatusNoContent)
		case 5:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"error":"invalid wiki_language: expected a BCP 47 language tag"}`)
		case 6:
			_, _ = fmt.Fprint(w, `{"wiki_language":`)
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = fmt.Fprint(w, `{"error":"project owner permission required"}`)
		}
	}))
	defer server.Close()
	a := &App{AuthDir: filepath.Join(home, ".config", "kioku", "auth"), Config: Config{Server: server.URL, Token: "human-token"}}
	if err := a.saveCredentials(); err != nil {
		t.Fatal(err)
	}
	encodeConfig := func(dir, origin, namespace string) string {
		t.Helper()
		path := filepath.Join(dir, ".kioku", "config")
		data := fmt.Sprintf(`{"server":%q,"namespace":%q}`, origin, namespace)
		if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return data
	}
	conflict := encodeConfig(conflictDir, "https://unrelated.example", "unrelated/project")
	target := encodeConfig(targetDir, server.URL, "org/target")
	for _, test := range []struct {
		name     string
		args     []string
		lang     string
		out, err string
	}{
		{"changed in English", []string{"--server", server.URL, "-C", runDir, "-n", "org/target", "project", "set", "--wiki-language", "EN-gb"},
			"en", "Run kioku generate --rewrite to rewrite all non-source pages. Until then, only new and updated pages use the new language.\n", ""},
		{"changed under Japanese locale", []string{"-C", targetDir, "project", "set", "--wiki-language", "EN-gb"},
			"ja", "Run kioku generate --rewrite to rewrite all non-source pages. Until then, only new and updated pages use the new language.\n", ""},
		{"noop from a different binding", []string{"--server", server.URL, "-C", conflictDir, "-n", "org/target", "project", "set", "--wiki-language", "EN-gb"},
			"en", "No changes.\n", ""},
		{"forbidden from current binding", []string{"-C", targetDir, "project", "set", "--wiki-language", "EN-gb"},
			"ja", "", "project owner permission required"},
		{"missing tag", []string{"-C", targetDir, "project", "set"},
			"ja", "", "usage: kioku project set --wiki-language TAG"},
		{"no binding", []string{"-C", runDir, "project", "set", "--wiki-language", "EN-gb"},
			"en", "", "no project configured"},
		{"invalid tag", []string{"-C", targetDir, "project", "set", "--wiki-language", "invalid_tag"},
			"ja", "", "invalid wiki_language: expected a BCP 47 language tag"},
		{"malformed 200 response", []string{"-C", targetDir, "project", "set", "--wiki-language", "EN-gb"},
			"en", "", "unexpected EOF"},
	} {
		t.Run(test.name, func(t *testing.T) {
			useTerminalLocale(t, "", "", test.lang)
			out, stderr, err := runProjectCLI(test.args...)
			if stderr != "" || out != test.out ||
				(test.err == "" && err != nil) ||
				(test.err != "" && (out != "" || err == nil || !strings.Contains(err.Error(), test.err))) {
				t.Fatalf("stdout=%q stderr=%q err=%v", out, stderr, err)
			}
		})
	}
	server.Close()
	out, stderr, err := runProjectCLI("-C", targetDir, "project", "set", "--wiki-language", "EN-gb")
	if out != "" || stderr != "" || err == nil || !strings.Contains(err.Error(), "GET /api/projects") {
		t.Fatalf("communication failure stdout=%q stderr=%q err=%v", out, stderr, err)
	}
	if entries, err := os.ReadDir(runDir); err != nil || len(entries) != 0 {
		t.Fatal("set wrote local files", entries, err)
	}
	for dir, want := range map[string]string{conflictDir: conflict, targetDir: target} {
		if b, err := os.ReadFile(filepath.Join(dir, ".kioku", "config")); err != nil || string(b) != want {
			t.Fatal("set changed config", dir, err)
		}
	}
	if _, err := os.Stat(a.projectsPath()); !os.IsNotExist(err) {
		t.Fatal("set changed projects.json", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 6 {
		t.Fatal("unexpected calls", calls)
	}
}

func TestProjectSetUsesMatchingDirectoryServerWithoutWritingConfig(t *testing.T) {
	home := projectRunHome(t)
	useTerminalLocale(t, "", "", "en")
	calls := make(chan string, 4)
	newServer := func(name string) string {
		t.Helper()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var input map[string]string
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || r.Method != http.MethodPatch ||
				r.URL.Path != "/api/projects/org/target" || len(input) != 1 || input["wiki_language"] != "en-GB" ||
				r.Header.Get("Authorization") != "Bearer "+name+"-token" {
				t.Errorf("%s server: %s %s %v %v", name, r.Method, r.URL.Path, input, err)
			}
			calls <- name
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(server.Close)
		a := &App{AuthDir: filepath.Join(home, ".config/kioku/auth"), Config: Config{Server: server.URL, Token: name + "-token"}}
		if err := a.saveCredentials(); err != nil {
			t.Fatal(err)
		}
		return server.URL
	}
	boundServer, fallbackServer := newServer("bound"), newServer("fallback")
	t.Setenv("KIOKU_SERVER", fallbackServer)
	bound, other, unbound := t.TempDir(), t.TempDir(), t.TempDir()
	boundConfig := filepath.Join(bound, ".kioku/config")
	otherConfig := filepath.Join(other, ".kioku/config")
	writeHookFixture(t, boundConfig, Config{Server: boundServer, Namespace: "org/target"})
	writeHookFixture(t, otherConfig, Config{Server: boundServer, Namespace: "org/other"})
	t.Chdir(bound)

	for _, tc := range []struct {
		name, wantServer string
		flags            []string
	}{
		{"matching -C binding", "bound", []string{"-C", bound}},
		{"matching cwd binding", "bound", nil},
		{"explicit server overrides matching binding", "fallback", []string{"-C", bound, "--server", fallbackServer}},
		{"ignore different namespace", "fallback", []string{"-C", other}},
		{"unbound directory", "fallback", []string{"-C", unbound}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(tc.flags, "-n", "org/target", "project", "set", "--wiki-language", "en-GB")
			out, stderr, err := runProjectCLI(args...)
			if err != nil || stderr != "" || out != "No changes.\n" {
				t.Fatalf("stdout=%q stderr=%q err=%v", out, stderr, err)
			}
			select {
			case got := <-calls:
				if got != tc.wantServer {
					t.Errorf("PATCH sent to %s, want %s", got, tc.wantServer)
				}
			default:
				t.Fatal("no PATCH received")
			}
		})
	}
	for _, path := range []string{boundConfig, otherConfig} {
		wantNamespace := "org/target"
		if path == otherConfig {
			wantNamespace = "org/other"
		}
		want, err := json.Marshal(Config{Server: boundServer, Namespace: wantNamespace})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("config changed: %s: %q (%v)", path, got, err)
		}
	}
	for _, path := range []string{filepath.Join(unbound, ".kioku"), filepath.Join(home, ".config/kioku/projects.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected local state: %s: %v", path, err)
		}
	}
}

func TestGenerateAcceptsOnlyBooleanRewriteAndKeepsWaitAndJSONContracts(t *testing.T) {
	for _, args := range [][]string{nil, {"--rewrite"}, {"--wait"}, {"--rewrite", "--wait"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			rewrite := slices.Contains(args, "--rewrite")
			wait := slices.Contains(args, "--wait")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil || r.Method != http.MethodPost || r.URL.Path != "/api/projects/org/p/generate" ||
					(rewrite && string(b) != `{"rewrite":true}`) || (!rewrite && len(b) != 0) {
					t.Errorf("generate request %s %s %q %v", r.Method, r.URL.Path, b, err)
				}
				w.WriteHeader(http.StatusAccepted)
				_, _ = fmt.Fprint(w, `{"id":"job","status":"failed","wiki_status":"failed","error":"invalid output: provider error 7"}`)
			}))
			defer server.Close()
			var out, stderr bytes.Buffer
			a := &App{Config: Config{Server: server.URL, Namespace: "org/p"}, Client: server.Client(), Out: &out, Err: &stderr, ctx: context.Background()}
			err := a.generate(args)
			if wait {
				want := "kioku generate --wait"
				if rewrite {
					want = "kioku generate --rewrite --wait"
				}
				if stderr.Len() != 0 || out.String() != "job job\n" || err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("wait stdout=%q stderr=%q err=%v", out.String(), stderr.String(), err)
				}
			} else if err != nil || stderr.Len() != 0 || !json.Valid(out.Bytes()) ||
				!strings.Contains(out.String(), "invalid output: provider error 7") {
				t.Fatalf("JSON stdout=%q stderr=%q err=%v", out.String(), stderr.String(), err)
			}
		})
	}
}

func TestCLIAndMachineOutputPreserveServerErrors(t *testing.T) {
	projectRunHome(t)
	useTerminalLocale(t, "", "", "ja")
	dir := t.TempDir()
	const raw = "invalid output: provider error 7 at /tmp/案件"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/views") {
			w.WriteHeader(http.StatusConflict)
			_, _ = fmt.Fprint(w, `{"error":"View settings changed while you were editing"}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/generate") {
			w.WriteHeader(http.StatusAccepted)
			_, _ = fmt.Fprint(w, `{"id":"job","status":"completed","wiki_status":"completed","views":[{"slug":"map","status":"failed","error":"invalid output: index.html: required file is empty or missing"}]}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/snapshot") {
			_, _ = fmt.Fprint(w, `{"revision":"published","files":{}}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":"job","status":"failed","wiki_status":"failed","error":%q}`, raw)
	}))
	defer server.Close()
	a := &App{Dir: dir, Config: Config{Server: server.URL, Namespace: "org/p"}}
	if err := a.ensureProject(); err != nil {
		t.Fatal(err)
	}
	config, err := json.Marshal(a.Config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.metadataDir(), "config"), config, 0600); err != nil {
		t.Fatal(err)
	}
	out, stderr, err := runProjectCLI("-C", dir, "job", "status", "job")
	if err != nil || stderr != "" || !json.Valid([]byte(out)) || !strings.Contains(out, raw) {
		t.Fatalf("machine stdout=%q stderr=%q err=%v", out, stderr, err)
	}
	out, stderr, err = runProjectCLI("-C", dir, "job", "wait", "job")
	if err == nil || stderr != "" || out != "job job\n" || err.Error() != "job failed: "+raw+"; rerun the original kioku generate command with --wait" {
		t.Fatalf("wait stdout=%q stderr=%q err=%v", out, stderr, err)
	}
	out, stderr, err = runProjectCLI("-C", dir, "view", "list")
	if err == nil || out != "" || stderr != "" || err.Error() != "View settings changed while you were editing" {
		t.Errorf("view stdout=%q stderr=%q err=%v", out, stderr, err)
	}
	out, stderr, err = runProjectCLI("-C", dir, "generate", "--wait")
	if err != nil || stderr != "" || !strings.Contains(out, "View map: failed (invalid output: index.html: required file is empty or missing)\n") {
		t.Errorf("generate stdout=%q stderr=%q err=%v", out, stderr, err)
	}
}

func TestLoopbackPageIsAlwaysEnglish(t *testing.T) {
	for _, test := range []struct{ cli, browser string }{
		{"ja", "ja"},
		{"en", "en"},
	} {
		for _, failed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%v", test.cli, failed), func(t *testing.T) {
				home := projectRunHome(t)
				useTerminalLocale(t, "", "", test.cli)
				f := newLoginFixture(t)
				a := &App{AuthDir: filepath.Join(home, ".config", "kioku", "auth"), Config: Config{Server: f.server.URL}}
				if err := os.MkdirAll(a.AuthDir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(a.credentialPath()+".trusted", []byte(strconv.Quote(f.server.URL)), 0600); err != nil {
					t.Fatal(err)
				}
				stubBrowser(t, func(_, _ string) error {
					start := <-f.started
					values, want, status := url.Values{"code": {loopbackTestCode}}, "Logged in", http.StatusOK
					if failed {
						values, want, status = url.Values{"error": {"access_denied"}}, "Login failed", http.StatusBadRequest
					}
					req, err := http.NewRequest(http.MethodGet, loginCallbackURL(start, values), nil)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Accept-Language", test.browser)
					req.AddCookie(&http.Cookie{Name: "kioku_lang", Value: test.browser})
					resp, err := f.server.Client().Do(req)
					if err != nil {
						t.Fatal(err)
					}
					defer func() { _ = resp.Body.Close() }()
					body, err := io.ReadAll(resp.Body)
					if err != nil || resp.StatusCode != status || !strings.Contains(string(body), `lang="en"`) ||
						!strings.Contains(string(body), want) || len(resp.Cookies()) != 0 || resp.Header.Get("Cache-Control") != "no-store" {
						t.Errorf("loopback %d headers=%v body=%q err=%v", resp.StatusCode, resp.Header, body, err)
					}
					return nil
				})
				_, _, err := runProjectCLI("--server", f.server.URL, "-C", t.TempDir(), "login")
				if (err != nil) != failed {
					t.Fatal("login result", err)
				}
			})
		}
	}
}

func TestGenerateWaitReportsWhatSucceededWithoutRewritingAgain(t *testing.T) {
	for _, lang := range []string{"en", "ja"} {
		for _, tc := range []struct {
			name, status, wikiStatus, reason string
			reject, pull, failPull           bool
		}{
			{name: "rejected", reject: true},
			{name: "revoked after publication", status: "failed", wikiStatus: "completed", reason: "generation authorization was revoked"},
			{name: "unavailable Wiki", status: "completed", wikiStatus: "unavailable"},
			{name: "partial View failure", status: "completed", wikiStatus: "completed", pull: true},
			{name: "pull failed", status: "completed", wikiStatus: "completed", pull: true, failPull: true},
		} {
			t.Run(lang+"/"+tc.name, func(t *testing.T) {
				projectRunHome(t)
				useTerminalLocale(t, "", "", lang)
				dir := t.TempDir()
				calls := make(chan string, 5)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls <- r.URL.Path
					switch r.URL.Path {
					case "/api/projects/org/p/generate":
						if tc.reject {
							w.WriteHeader(http.StatusTooManyRequests)
							_, _ = fmt.Fprint(w, `{"error":"project generation queue is full"}`)
							return
						}
						w.WriteHeader(http.StatusAccepted)
						_ = json.NewEncoder(w).Encode(map[string]any{
							"id": "j1", "status": tc.status, "wiki_status": tc.wikiStatus, "error": tc.reason,
							"views": []map[string]string{{"slug": "map", "status": "failed", "error": "provider report at /tmp/example"}},
						})
					case "/api/projects/org/p/snapshot":
						if tc.failPull {
							w.WriteHeader(http.StatusForbidden)
							_, _ = fmt.Fprint(w, `{"error":"login required"}`)
							return
						}
						_, _ = fmt.Fprint(w, `{"revision":"published","files":{}}`)
					default:
						t.Error("unexpected request", r.URL.Path)
						w.WriteHeader(http.StatusNotFound)
					}
				}))
				defer server.Close()
				meta := filepath.Join(dir, ".kioku")
				if err := os.Mkdir(meta, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(meta, "config"), []byte(fmt.Sprintf(`{"server":%q,"namespace":"org/p"}`, server.URL)), 0600); err != nil {
					t.Fatal(err)
				}
				out, stderr, err := runProjectCLI("-C", dir, "generate", "--rewrite", "--wait")
				if stderr != "" || (err != nil) != (tc.reject || tc.status == "failed" || tc.failPull) {
					t.Fatalf("stdout=%q stderr=%q err=%v", out, stderr, err)
				}
				if tc.reject {
					if out != "" {
						t.Fatal("rejected command printed acceptance", out)
					}
				} else {
					first, tail, _ := strings.Cut(out, "\n")
					if first != "job j1" {
						t.Fatal("missing job ID", out)
					}
					if tc.wikiStatus == "unavailable" && (!json.Valid([]byte(tail)) || !strings.Contains(tail, "provider report at /tmp/example")) {
						t.Fatal("unavailable Wiki didn't keep its Job JSON", tail)
					}
					if tc.pull && !strings.Contains(tail, "provider report at /tmp/example") {
						t.Fatal("View result missing", tail)
					}
				}
				if err != nil && (strings.Contains(err.Error(), "kioku generate --rewrite") || strings.Contains(err.Error(), "kioku pull") != tc.failPull) {
					t.Fatal("wrong retry advice", err)
				}
				wantCalls := 1
				if tc.pull {
					wantCalls++
				}
				if len(calls) != wantCalls {
					t.Fatal("wrong number of API requests", len(calls))
				}
			})
		}
	}
}
