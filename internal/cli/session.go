package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mash/kioku/internal/atomicfile"
	"github.com/mash/kioku/prompts"
)

const sessionRetention = 30 * 24 * time.Hour

type sessionPullResult string

const (
	sessionPullNone    sessionPullResult = ""
	sessionPullPending sessionPullResult = "pending"
	sessionPullSuccess sessionPullResult = "success"
	sessionPullFailure sessionPullResult = "failure"
)

// Project operations preserve the current sharing state and upload boundary.
type sessionState struct {
	Segment        string            `json:"segment,omitempty"`
	AccountID      string            `json:"account_id,omitempty"`
	EnabledAt      time.Time         `json:"enabled_at,omitzero"`
	Disabled       bool              `json:"disabled,omitempty"`
	Boundary       string            `json:"fork_boundary,omitempty"`
	Server         string            `json:"server,omitempty"`
	Namespace      string            `json:"namespace,omitempty"`
	Mode           string            `json:"mode,omitempty"`
	Path           string            `json:"path,omitempty"`
	LastPullAt     time.Time         `json:"last_pull_at,omitzero"`
	LastPullResult sessionPullResult `json:"last_pull_result,omitempty"`
}

func sessionPath(sid string) (string, error) {
	if !safeID(sid) {
		return "", errors.New("invalid session ID")
	}
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	if !filepath.IsAbs(base) {
		return "", errors.New("XDG_STATE_HOME must be absolute")
	}
	return filepath.Join(base, "kioku", "sessions", sid+".json"), nil
}

func readSession(path string, now time.Time) (*sessionState, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if now.Sub(info.ModTime()) > sessionRetention {
		return nil, errors.New("expired session state")
	}
	b, err := readRegular(path)
	if err != nil {
		return nil, err
	}
	var s sessionState
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	if s.Namespace == "" && (s.Disabled || s.Mode == "unselected") {
		return &s, nil
	}
	if s.Segment != "" && !safeID(s.Segment) || (s.Segment != "" || !s.EnabledAt.IsZero()) && s.Boundary == "" {
		return nil, errors.New("invalid session segment")
	}
	if s.Mode != "local" || !filepath.IsAbs(s.Path) || !validNamespace(s.Namespace) {
		return nil, errors.New("invalid session state")
	}
	if _, err := normalizeOrigin(s.Server); err != nil {
		return nil, err
	}
	switch s.LastPullResult {
	case sessionPullNone, sessionPullPending:
		if !s.LastPullAt.IsZero() {
			return nil, errors.New("invalid last pull")
		}
	case sessionPullSuccess, sessionPullFailure:
		if s.LastPullAt.IsZero() {
			return nil, errors.New("invalid last pull")
		}
	default:
		return nil, errors.New("invalid last pull")
	}
	return &s, nil
}

// saveSession replaces selection through updateSession.
func saveSession(sid string, now time.Time, s *sessionState) error {
	return updateSession(sid, now, func(*sessionState) (*sessionState, bool) { return s, true })
}

// Ordinary selection and pull updates cannot resume sharing or move its boundary.
func updateSession(sid string, now time.Time, decide func(old *sessionState) (*sessionState, bool)) error {
	return editSession(sid, now, func(old *sessionState) (*sessionState, error) {
		s, write := decide(old)
		if !write {
			return nil, nil
		}
		if old != nil {
			if old.Namespace != "" && (old.Namespace != s.Namespace || old.Server != s.Server) {
				return nil, errors.New("use session select to change project")
			}
			if old.AccountID != "" {
				if s.AccountID != "" && s.AccountID != old.AccountID {
					return nil, errors.New("start a new session to change account")
				}
				s.AccountID = old.AccountID
			}
			if old.Disabled {
				s.Disabled = true
			}
			s.Boundary, s.Segment, s.EnabledAt = old.Boundary, old.Segment, old.EnabledAt
		}
		return s, nil
	})
}

// Hold the lock across the read, decision and atomic replacement. A nil
// replacement leaves the state untouched.
func editSession(sid string, now time.Time, edit func(*sessionState) (*sessionState, error)) error {
	path, err := sessionPath(sid)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := ensureDirectory(dir); err != nil {
		return err
	}
	lock, err := openLockedFile(dir, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	old, readErr := readSession(path, now)
	var pathErr *os.PathError
	if errors.As(readErr, &pathErr) && !os.IsNotExist(readErr) {
		return readErr
	}
	s, err := edit(old)
	if err != nil || s == nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(path, append(b, '\n'), 0600); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".transcript")
		if !strings.HasSuffix(name, ".json") || !safeID(strings.TrimSuffix(name, ".json")) {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > sessionRetention {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

// Reject a change of sender before updating the shared mirror.
func (a *App) checkSessionAccount() error {
	path, err := sessionPath(currentSessionID())
	if err != nil {
		return nil
	}
	s, err := readSession(path, time.Now())
	if err != nil || s.AccountID == "" || s.Server != a.Config.Server {
		return nil
	}
	ns := a.targetNamespace()
	if s.Namespace == ns && s.AccountID != a.accountID {
		return &accountError{fmt.Errorf("session uses account %s; pass --account %s or start a new session to change account", s.AccountID, s.AccountID)}
	}
	return nil
}

func (a *App) recordSessionPull(result error) {
	pullResult := sessionPullSuccess
	if result != nil {
		pullResult = sessionPullFailure
	}
	a.recordSession(pullResult)
}

// An empty lastPullResult records a successful project selection without a pull.
func (a *App) recordSession(lastPullResult sessionPullResult) {
	sid := currentSessionID()
	if sid == "" {
		return
	}
	namespace := a.targetNamespace()
	now := time.Now().UTC()
	err := a.saveSessionSelection(sid, namespace, now, lastPullResult)
	if err != nil && a.Err != nil {
		_, _ = fmt.Fprintf(a.Err, "warning: could not update session state: %s\n", err)
	}
}

func (a *App) saveSessionSelection(sid, namespace string, now time.Time, result sessionPullResult) error {
	return updateSession(sid, now, func(old *sessionState) (*sessionState, bool) {
		s := &sessionState{Server: a.Config.Server, Namespace: namespace, Mode: "local", Path: a.Dir}
		if old != nil && old.Namespace != "" && (old.Namespace != s.Namespace || old.Server != s.Server) {
			return nil, false
		}
		sameProject := old != nil && old.Server == s.Server && old.Namespace == s.Namespace && old.Path == s.Path
		if (a.backgroundPull || result == sessionPullFailure) && !sameProject {
			return nil, false
		}
		// A fast background pull may finish before the hook records its launch.
		if result == sessionPullPending && (!sameProject || old.LastPullResult != sessionPullNone) {
			return nil, false
		}
		if sameProject {
			*s = *old
		}
		if a.accountID != "" && result != sessionPullFailure {
			s.AccountID = a.accountID
		}
		if result != sessionPullNone {
			s.LastPullResult = result
			if result != sessionPullPending {
				s.LastPullAt = now
			}
		}
		return s, true
	})
}

type sessionAction int

const (
	sessionContinue sessionAction = iota
	sessionInitialPull
	sessionWaitForPull
	sessionHandlePullFailure
)

func nextSessionAction(result sessionPullResult) sessionAction {
	switch result {
	case sessionPullNone:
		return sessionInitialPull
	case sessionPullPending:
		return sessionWaitForPull
	case sessionPullFailure:
		return sessionHandlePullFailure
	default:
		return sessionContinue
	}
}

func renderSessionContext(s *sessionState, action sessionAction) string {
	var pull, tail string
	switch action {
	case sessionInitialPull:
		pull = prompts.HookPullNotRunStatus
		tail = prompts.HookFirstPull
	case sessionWaitForPull:
		pull = prompts.HookPullPendingStatus
		tail = prompts.HookPullResume
	case sessionHandlePullFailure:
		pull = prompts.Render(prompts.HookPullFailedStatus, map[string]string{"timestamp": s.LastPullAt.Format(time.RFC3339)})
		tail = prompts.HookPullFailed
	case sessionContinue:
		pull = prompts.Render(prompts.HookPullSucceededStatus, map[string]string{"timestamp": s.LastPullAt.Format(time.RFC3339)})
		tail = prompts.HookKeepSelection
	}
	if s.Disabled {
		tail += " " + prompts.HookDisabled
	}
	return prompts.Render(prompts.HookSessionContext, map[string]string{
		"namespace": s.Namespace, "mode": s.Mode, "server": s.Server,
		"path": strconv.Quote(s.Path), "pull": pull, "tail": tail,
	})
}

func sessionContext(s *sessionState) string {
	if s == nil || s.Namespace == "" {
		return ""
	}
	return renderSessionContext(s, nextSessionAction(s.LastPullResult))
}

func (a *App) session(args []string) error {
	if len(args) == 0 {
		return usageError("kioku session hook [--event EVENT] --prompts DIR")
	}
	switch args[0] {
	case "enable":
		if len(args) != 1 {
			return usageError("kioku session enable")
		}
		return a.enable(currentSessionID(), time.Now().UTC())
	case "disable":
		if len(args) != 1 {
			return usageError("kioku session disable")
		}
		return disable(currentSessionID(), time.Now())
	case "list":
		if len(args) != 1 {
			return usageError("kioku session list")
		}
		authDir, err := defaultAuthDir()
		if err != nil {
			return err
		}
		catalog, err := readProjects((&App{AuthDir: authDir}).projectsPath())
		if err != nil {
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		vars := templateVars(exe, defaultServer, "", "")
		if list := renderProjectList(vars["kioku"], foldProjects(catalog.Projects), nil, 0); list != "" {
			_, err = fmt.Fprintln(a.Out, list)
		}
		return err
	case "hook":
		return a.sessionHook(args[1:], os.Stdin)
	default:
		return fmt.Errorf("unknown session command %s", strconv.Quote(args[0]))
	}
}

// Session utilities require neither a project directory nor credentials.
func (a *App) runSession(args []string) error {
	err := a.session(args)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}
