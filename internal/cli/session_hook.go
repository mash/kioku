package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/mash/kioku/prompts"
)

type sessionHookInput struct {
	Transcript string          `json:"transcript_path"`
	SessionID  string          `json:"session_id"`
	Event      string          `json:"hook_event_name"`
	Source     string          `json:"source"`
	Cwd        string          `json:"cwd"`
	Prompt     string          `json:"prompt"`
	AgentID    json.RawMessage `json:"agent_id"`
}

func allowedHookEvent(event string) bool {
	switch event {
	case "SessionStart", "UserPromptSubmit", "Stop":
		return true
	default:
		return false
	}
}

// Parse hook JSON in the CLI so sh needs neither jq nor a language runtime.
func (a *App) sessionHook(args []string, input io.Reader) error {
	f := newFlagSet("session hook", a.Err)
	event := f.String("event", "", "hook event (defaults to the input event)")
	promptDir := f.String("prompts", "", "plugin prompt directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *promptDir == "" || (*event != "" && !allowedHookEvent(*event)) {
		return usageError("kioku session hook [--event EVENT] --prompts DIR")
	}
	var in sessionHookInput
	if decodeHookEvent(input, &in) != nil || (*event != "" && in.Event != *event) || len(in.AgentID) != 0 {
		if *event == "SessionStart" {
			// An empty object distinguishes an ignored event from an older
			// CLI that did not handle SessionStart.
			_, err := fmt.Fprintln(a.Out, "{}")
			return err
		}
		return nil
	}
	if !allowedHookEvent(in.Event) {
		return nil
	}
	path, err := sessionPath(in.SessionID)
	now := time.Now().UTC()

	if in.Event == "SessionStart" {
		restoreSelection(in, now)
		return a.sessionStartHook(in, path, *promptDir, now)
	}
	if err != nil {
		return nil
	}
	s, _ := readSession(path, now)
	if in.Event == "Stop" {
		_ = uploadDelta(in, s)
		return nil
	}
	return writeHookOutput(a.Out, in.Event, promptHook(in, s, *promptDir, now), "")
}

func (a *App) sessionStartHook(in sessionHookInput, path, promptDir string, now time.Time) error {
	var additionalContext, message string
	contextPrompt := "hook-start.txt"
	if in.Source == "compact" || in.Source == "resume" {
		contextPrompt = "hook-compact.txt"
		if path != "" {
			s, _ := readSession(path, now)
			additionalContext = sessionContext(s)
		}
	}

	if additionalContext == "" {
		data, err := os.ReadFile(filepath.Join(promptDir, contextPrompt))
		if message == "" {
			if err != nil {
				return err
			}
			_, err = a.Out.Write(data)
			return err
		}
		additionalContext = strings.TrimSpace(string(data))
	}
	return writeHookOutput(a.Out, in.Event, additionalContext, message)
}

func readHookPrompt(prompts, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(prompts, name))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func writeHookOutput(out io.Writer, event, additionalContext, message string) error {
	result := map[string]any{}
	if additionalContext != "" {
		result["hookSpecificOutput"] = map[string]string{"hookEventName": event, "additionalContext": additionalContext}
	}
	if message != "" {
		result["systemMessage"] = message
	}
	if len(result) == 0 {
		return nil
	}
	return json.NewEncoder(out).Encode(result)
}

func promptTurnContext(promptDir string, s *sessionState) string {
	prompt, _ := readHookPrompt(promptDir, "hook-turn.txt")
	exe, _ := os.Executable()
	line := prompts.Render(prompt, templateVars(exe, s.Server, s.Namespace, s.Path))
	var suffix string
	switch s.LastPullResult {
	case sessionPullNone:
		suffix = prompts.HookPullNotRun
	case sessionPullPending:
		suffix = prompts.HookPullPending
	case sessionPullFailure:
		suffix = prompts.HookPullFailed
	}
	if suffix != "" {
		if line != "" {
			line += "\n"
		}
		line += suffix
	}
	return line
}

func promptHook(in sessionHookInput, s *sessionState, promptDir string, now time.Time) string {
	if s != nil && s.Namespace != "" {
		return promptTurnContext(promptDir, s)
	}
	var ps []projectEntry
	if authDir, err := defaultAuthDir(); err == nil {
		if catalog, err := readProjects((&App{AuthDir: authDir}).projectsPath()); err == nil {
			ps = foldProjects(catalog.Projects)
		}
	}
	hits, words := matchTriggers(ps, in.Prompt)
	branch, config := walkAncestors(in.Cwd)
	if branch != "" {
		_, branchWords := matchTriggers(ps, branch)
		hits = nil
		for _, p := range ps {
			key := projectKey(p)
			matched := append(words[key], branchWords[key]...)
			words[key] = nil
			for _, word := range p.Triggers {
				if slices.Contains(matched, word) {
					words[key] = append(words[key], word)
				}
			}
			if len(words[key]) > 0 {
				hits = append(hits, p)
			}
		}
	}
	if len(hits) == 1 {
		if line := autoSelect(in, hits[0], words[projectKey(hits[0])], promptDir, now); line != "" {
			return line
		}
	}
	if len(ps) == 0 && config.Namespace != "" {
		ps = []projectEntry{{Namespace: config.Namespace, Server: config.Server}}
	}
	exe, _ := os.Executable()
	vars := templateVars(exe, defaultServer, "", "")
	server := os.Getenv("KIOKU_SERVER")
	if server == "" {
		server = config.Server
	}
	origin, _ := resolveServer(server)
	vars["general_kioku"] = kiokuCommand(exe, origin)
	hints := make(map[string][]projectHint)
	for _, p := range ps {
		key := projectKey(p)
		if p.Namespace == config.Namespace && p.Server == config.Server {
			hints[key] = append(hints[key], projectHint{text: prompts.HookCWDHint})
		}
		if len(words[key]) > 0 {
			hints[key] = append(hints[key], projectHint{text: prompts.HookTriggerHint + " " + strings.Join(words[key], ", "), trigger: true})
		}
	}
	header, _ := readHookPrompt(promptDir, "hook-candidates.txt")
	if header == "" {
		return ""
	}
	header = prompts.Render(header, vars)
	list := renderProjectList(vars["kioku"], ps, hints, contextLimit-utf8.RuneCountInString(header)-1)
	if list == "" {
		return header
	}
	return header + "\n" + list
}

func autoSelect(in sessionHookInput, p projectEntry, words []string, promptDir string, now time.Time) string {
	// A trigger runs before membership discovery. Defer ambiguous cases to
	// session select, where the user can choose the account.
	authDir, err := defaultAuthDir()
	if err != nil {
		return ""
	}
	client := App{AuthDir: authDir, Config: Config{Server: p.Server}}
	logins, err := client.humanLogins()
	if err != nil {
		return ""
	}
	name, err := client.orgAccount(p.Namespace)
	if err != nil {
		return ""
	}
	if name != "" {
		// Triggers must not contact the server to identify a legacy login.
		login, err := namedAccount(logins, name)
		if err != nil {
			return ""
		}
		p.AccountID = login.ID
	}
	if len(logins) > 1 && p.AccountID == "" {
		return ""
	}
	if len(logins) == 1 && p.AccountID == "" {
		p.AccountID = logins[0].ID
	}
	if p.AccountID != "" && !slices.ContainsFunc(logins, func(c humanLogin) bool { return c.ID == p.AccountID }) {
		return ""
	}
	files, err := readEntryFiles(p.Path)
	if err != nil {
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	prompt, err := readHookPrompt(promptDir, "hook-trigger.txt")
	if err != nil || prompt == "" {
		return ""
	}
	wikiInfo, wikiErr := os.Stat(filepath.Join(p.Path, "wiki"))
	localCopy := wikiErr == nil && wikiInfo.IsDir()
	s := &sessionState{AccountID: p.AccountID, Server: p.Server, Namespace: p.Namespace, Mode: "local", Path: p.Path}
	written := false
	err = updateSession(in.SessionID, now, func(old *sessionState) (*sessionState, bool) {
		if old != nil {
			return nil, false
		}
		written = true
		return s, true
	})
	if err != nil || !written {
		return ""
	}
	if err = startBackgroundPull(in, p, exe); err != nil {
		s.LastPullAt, s.LastPullResult = now, sessionPullFailure
	} else {
		s.LastPullResult = sessionPullPending
	}
	a := &App{Dir: p.Path, Config: Config{Server: p.Server, Namespace: p.Namespace}, backgroundPull: true}
	_ = a.saveSessionSelection(in.SessionID, p.Namespace, now, s.LastPullResult)
	vars := templateVars(exe, p.Server, p.Namespace, p.Path)
	vars["words"] = strings.Join(words, ", ")
	turn, _ := readHookPrompt(promptDir, "hook-turn.txt")
	tail := prompts.Render(prompt, vars) + "\n" + prompts.Render(turn, vars)
	if s.LastPullResult == sessionPullFailure {
		tail += "\n" + prompts.HookPullFailed
	}
	if !localCopy && s.LastPullResult == sessionPullPending {
		tail = prompts.Render(prompts.HookPullRunningEntry, vars) + "\n" + tail
	} else {
		if s.LastPullResult == sessionPullPending {
			tail += "\n" + prompts.HookPullPending
		}
		if len(files) == 0 {
			tail = prompts.Render(prompts.HookMissingEntry, vars) + "\n" + tail
		}
	}
	return fitEntry(files, tail, contextLimit)
}

var startProcess = func(c *exec.Cmd, wait time.Duration) error {
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	if wait == 0 {
		return c.Process.Release()
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return nil
	}
}

func backgroundLog(path string) (*os.File, error) {
	return openBackgroundLog(path, os.O_TRUNC)
}
func openBackgroundLog(path string, mode int) (*os.File, error) {
	if err := ensureDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|mode|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Chmod(0600); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func processEnv(exclude ...string) []string {
	var env []string
	for _, value := range os.Environ() {
		key, _, _ := strings.Cut(value, "=")
		if !slices.Contains(exclude, key) {
			env = append(env, value)
		}
	}
	return env
}

func startBackgroundPull(in sessionHookInput, p projectEntry, exe string) error {
	log, err := backgroundLog(filepath.Join(p.Path, ".kioku/pull.log"))
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	args := []string{"--server", p.Server, "-n", p.Namespace}
	if p.AccountID != "" {
		args = append(args, "--account", p.AccountID)
	}
	c := exec.Command(exe, append(args, "pull")...)
	c.Dir = p.Path
	c.Env = append(processEnv("CLAUDE_CODE_SESSION_ID", "KIOKU_SESSION_PULL"), "CLAUDE_CODE_SESSION_ID="+in.SessionID, "KIOKU_SESSION_PULL=background")
	c.Stdout, c.Stderr = log, log
	return startProcess(c, 0)
}

func decodeHookEvent(input io.Reader, event any) error {
	d := json.NewDecoder(input)
	if err := d.Decode(event); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("expected one hook event")
	}
	return nil
}
