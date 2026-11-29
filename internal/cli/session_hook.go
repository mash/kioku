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
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

type sessionHookInput struct {
	locale    cliLocale
	SessionID string          `json:"session_id"`
	Event     string          `json:"hook_event_name"`
	Source    string          `json:"source"`
	Cwd       string          `json:"cwd"`
	Prompt    string          `json:"prompt"`
	AgentID   json.RawMessage `json:"agent_id"`
}

func allowedHookEvent(event string) bool {
	switch event {
	case "SessionStart", "UserPromptSubmit", "Stop", "SessionEnd":
		return true
	default:
		return false
	}
}

// Parse hook JSON in the CLI so sh needs neither jq nor a language runtime.
func (a *App) sessionHook(args []string, input io.Reader) error {
	if os.Getenv(captureModeEnv) == "1" {
		return nil
	}
	f := a.flags("session hook", a.Err)
	event := f.String("event", "", a.text("flag.hook_event", nil))
	prompts := f.String("prompts", "", a.text("flag.hook_prompts", nil))
	if err := parseFlags(f, args); err != nil {
		return err
	}
	if f.NArg() != 0 || *prompts == "" || (*event != "" && !allowedHookEvent(*event)) {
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
	in.locale = a.cliLocale
	path, err := sessionPath(in.SessionID)
	now := time.Now().UTC()

	if in.Event == "SessionStart" {
		return a.sessionStartHook(in, path, *prompts, now)
	}
	if err != nil {
		return nil
	}
	s, _ := readSession(path, now)
	if in.Event == "Stop" || in.Event == "SessionEnd" {
		return writeHookOutput(a.Out, in.Event, "", stopHook(in, s, now))
	}
	return writeHookOutput(a.Out, in.Event, promptHook(in, s, *prompts, now), "")
}

func (a *App) sessionStartHook(in sessionHookInput, path, prompts string, now time.Time) error {
	var additionalContext, message string
	contextPrompt := "hook-start.txt"
	if in.Source == "compact" || in.Source == "resume" {
		contextPrompt = "hook-compact.txt"
		if path != "" {
			s, _ := readSession(path, now)
			additionalContext = sessionContext(s)
			if s != nil && s.LastPullResult == sessionPullNone {
				additionalContext += " If a background pull is already running, let it finish instead of starting another."
			}
		}
	}
	if path != "" {
		message = sessionStartCapture(in, now)
	}
	if additionalContext == "" {
		data, err := os.ReadFile(filepath.Join(prompts, contextPrompt))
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

const sessionPullPendingContext = "The background pull is still running. wiki/ may be from the previous pull or may not exist yet."

func renderTemplate(text string, vars map[string]string) string {
	pairs := make([]string, 0, len(vars)*2)
	for _, key := range sortedKeys(vars) {
		pairs = append(pairs, "{{"+key+"}}", vars[key])
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

func promptTurnContext(prompts string, s *sessionState) string {
	prompt, _ := readHookPrompt(prompts, "hook-turn.txt")
	exe, _ := os.Executable()
	line := renderTemplate(prompt, templateVars(exe, s.Server, s.Namespace, s.Path))
	var suffix string
	switch s.LastPullResult {
	case sessionPullNone:
		suffix = sessionPullPendingContext
	case sessionPullFailure:
		suffix = sessionPullFailedContext
	}
	if suffix != "" {
		if line != "" {
			line += "\n"
		}
		line += suffix
	}
	return line
}

func promptHook(in sessionHookInput, s *sessionState, prompts string, now time.Time) string {
	if s != nil {
		return promptTurnContext(prompts, s)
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
		if line := autoSelect(in, hits[0], words[projectKey(hits[0])], prompts, now); line != "" {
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
	hints := make(map[string][]string)
	for _, p := range ps {
		key := projectKey(p)
		if p.Namespace == config.Namespace && p.Server == config.Server {
			hints[key] = append(hints[key], "cwd .kioku/config")
		}
		if len(words[key]) > 0 {
			hints[key] = append(hints[key], "trigger word(s) "+strings.Join(words[key], ", "))
		}
	}
	header, _ := readHookPrompt(prompts, "hook-candidates.txt")
	if header == "" {
		return ""
	}
	header = renderTemplate(header, vars)
	list := renderProjectList(vars["kioku"], ps, hints, contextLimit-utf8.RuneCountInString(header)-1)
	if list == "" {
		return header
	}
	return header + "\n" + list
}

func autoSelect(in sessionHookInput, p projectEntry, words []string, prompts string, now time.Time) string {
	files, err := readEntryFiles(p.Path)
	if err != nil {
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	prompt, err := readHookPrompt(prompts, "hook-trigger.txt")
	if err != nil || prompt == "" {
		return ""
	}
	wikiInfo, wikiErr := os.Stat(filepath.Join(p.Path, "wiki"))
	localCopy := wikiErr == nil && wikiInfo.IsDir()
	s := &sessionState{Server: p.Server, Namespace: p.Namespace, Mode: "local", Path: p.Path}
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
		a := &App{Dir: p.Path, Config: Config{Server: p.Server, Namespace: p.Namespace}, backgroundPull: true}
		_ = a.saveSessionSelection(in.SessionID, p.Namespace, now, sessionPullFailure)
		s.LastPullAt, s.LastPullResult = now, sessionPullFailure
	}
	vars := templateVars(exe, p.Server, p.Namespace, p.Path)
	vars["words"] = strings.Join(words, ", ")
	turn, _ := readHookPrompt(prompts, "hook-turn.txt")
	tail := renderTemplate(prompt, vars) + "\n" + renderTemplate(turn, vars)
	if s.LastPullResult == sessionPullFailure {
		tail += "\n" + sessionPullFailedContext
	}
	if !localCopy && s.LastPullResult != sessionPullFailure {
		tail = "The background pull is still running. Read " + filepath.Join(p.Path, "wiki/index.md") + " when it appears.\n" + tail
	} else {
		if s.LastPullResult == sessionPullNone {
			tail += "\n" + sessionPullPendingContext
		}
		if len(files) == 0 {
			tail = missingEntryContext(vars["wiki"]) + "\n" + tail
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
	c := exec.Command(exe, "--server", p.Server, "-n", p.Namespace, "pull")
	c.Dir = p.Path
	c.Env = append(processEnv("CLAUDE_CODE_SESSION_ID", "KIOKU_SESSION_PULL"), "CLAUDE_CODE_SESSION_ID="+in.SessionID, "KIOKU_SESSION_PULL=background")
	c.Stdout, c.Stderr = log, log
	return startProcess(c, 0)
}

func stopHook(in sessionHookInput, s *sessionState, now time.Time) string {
	if s == nil || s.Mode != "local" || !filepath.IsAbs(in.Cwd) {
		return ""
	}
	p := projectEntry{Server: s.Server, Namespace: s.Namespace, Path: s.Path}
	return projectCaptureNotice(in, p, now)
}

func sessionStartCapture(in sessionHookInput, now time.Time) string {
	authDir, err := defaultAuthDir()
	if err != nil {
		return ""
	}
	catalog, err := readProjects((&App{AuthDir: authDir}).projectsPath())
	if err != nil {
		return ""
	}
	messages := make([]string, len(catalog.Projects))
	var launches sync.WaitGroup
	for i, p := range catalog.Projects {
		launches.Go(func() { messages[i] = projectCaptureNotice(in, p, now) })
	}
	launches.Wait()
	return strings.Join(slices.DeleteFunc(messages, func(s string) bool { return s == "" }), "\n")
}

func projectCaptureNotice(in sessionHookInput, p projectEntry, now time.Time) string {
	a := &App{Dir: p.Path}
	queued, failed, err := readHookQueueCounts(a.queuePath())
	if err != nil {
		return ""
	}
	if in.Event == "SessionEnd" {
		if queued != 0 && a.captureIdle(now) {
			if err := startHookCapture(captureCwd(in, p), p, 0); err != nil {
				_ = a.recordCaptureLaunchError(err, false)
			}
		}
		return ""
	}
	var messages []string
	// Only a hook that can notify the user acknowledges a pending failure.
	// Keep its reason available to status after the notification.
	launchFailed := a.acknowledgeCaptureLaunchError(0)
	if queued != 0 && a.captureIdle(now) {
		// Observe the detached launcher briefly, without cancelling it.
		wait := 750 * time.Millisecond
		if in.Event == "SessionStart" {
			wait = 8 * time.Second
			if d, err := time.ParseDuration(os.Getenv("KIOKU_SESSION_START_CAPTURE_WAIT")); err == nil && d > 0 && d < wait {
				wait = d
			}
		}
		if err := startHookCapture(captureCwd(in, p), p, wait); err != nil {
			launchFailed = true
			var exited *exec.ExitError
			if errors.As(err, &exited) {
				a.acknowledgeCaptureLaunchError(exited.Pid())
			} else {
				// The child could not run to record its own error.
				_ = a.recordCaptureLaunchError(err, true)
			}
		}
		if _, currentFailed, err := readHookQueueCounts(a.queuePath()); err == nil {
			failed = currentFailed
		}
	}
	if launchFailed {
		messages = append(messages, in.locale.text("hook.capture_launch_failed", messageArgs{"Namespace": p.Namespace, "Path": shellQuote(p.Path)}))
	}
	if failed != 0 {
		messages = append(messages, in.locale.text("hook.capture_unsaved", messageArgs{"Namespace": p.Namespace, "Count": failed, "Path": shellQuote(p.Path)}))
	}
	return strings.Join(messages, "\n")
}

func (a *App) captureIdle(now time.Time) bool {
	lock, err := readCaptureLock(a.captureLockPath())
	return err == nil && !lockBusy(lock, now)
}

func captureCwd(in sessionHookInput, p projectEntry) string {
	if filepath.IsAbs(in.Cwd) {
		return in.Cwd
	}
	return p.Path
}

func startHookCapture(cwd string, p projectEntry, wait time.Duration) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	var args []string
	if p.Server != defaultServer {
		args = append(args, "--server", p.Server)
	}
	args = append(args, "-C", p.Path, "-n", p.Namespace, "capture", "run")
	a := &App{Dir: p.Path}
	log, err := a.openCaptureLog()
	if err != nil {
		return err
	}
	defer func() { _ = log.Close() }()
	bound, err := a.readProjectConfig()
	if err != nil {
		return err
	}
	if bound.Server != p.Server || bound.Namespace != p.Namespace {
		return errors.New("capture run: project selection conflicts with .kioku/config")
	}
	c := exec.Command(exe, args...)
	c.Dir = cwd
	c.Env = processEnv("KIOKU_SERVER", "CLAUDE_CODE_SESSION_ID", "KIOKU_SESSION_PULL")
	c.Stdout, c.Stderr = log, log
	return startProcess(c, wait)
}

func readHookQueueCounts(path string) (queued, failed int, err error) {
	rows, err := readQueue(path, false)
	if err != nil {
		return 0, 0, err
	}
	queued, failed = queueCounts(rows)
	return queued, failed, nil
}
