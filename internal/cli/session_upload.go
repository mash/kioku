package cli

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/mash/kioku/internal/transcript"
)

func currentSessionID() string {
	if sid := os.Getenv("CLAUDE_CODE_SESSION_ID"); sid != "" {
		return sid
	}
	return os.Getenv("CODEX_THREAD_ID")
}

func disable(sid string, now time.Time) error {
	if !safeID(sid) {
		return errors.New("no active Kioku session")
	}
	return updateSession(sid, now, func(old *sessionState) (*sessionState, bool) {
		if old == nil {
			old = &sessionState{}
		}
		old.Disabled = true
		return old, true
	})
}

func restoreSelection(in sessionHookInput, now time.Time) {
	path, err := sessionPath(in.SessionID)
	if err != nil {
		return
	}
	if _, err = readSession(path, now); err == nil {
		return
	}
	switch in.Source {
	case "startup":
		// Remember an unselected session so a resume can distinguish it
		// from a lost state file. Never replace an existing selection.
		if os.IsNotExist(err) {
			_ = updateSession(in.SessionID, now, func(old *sessionState) (*sessionState, bool) {
				return &sessionState{Mode: "unselected"}, old == nil
			})
		}
	case "fork":
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		parent, cut := transcript.Fork(ctx, in.Transcript)
		if p, err := sessionPath(parent); err == nil && cut != "" {
			if s, err := readSession(p, now); err == nil {
				s.Boundary = cut
				s.Segment = ""
				_ = saveSession(in.SessionID, now, s)
				return
			}
		}
		_ = disable(in.SessionID, now)
	case "resume", "compact":
		_ = disable(in.SessionID, now)
	}
}

// Stop is best effort. Only a committed server cursor advances the next read.
func uploadDelta(in sessionHookInput, s *sessionState) error {
	if s == nil || s.Disabled || s.Namespace == "" || !filepath.IsAbs(in.Transcript) || !safeID(in.SessionID) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 9500*time.Millisecond)
	defer cancel()
	dir, err := defaultAuthDir()
	if err != nil {
		return err
	}
	a := &App{Dir: s.Path, AuthDir: dir, ctx: ctx, Client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	a.Config, err = a.readProjectConfig()
	if err != nil || a.Config.Server != s.Server || a.Config.Namespace != s.Namespace {
		return errors.New("session binding unavailable")
	}
	// Keep the original sender even if the organization settings changed.
	accounts, err := a.humanLogins()
	if err != nil {
		return err
	}
	switch {
	case s.AccountID != "":
		if err := a.selectNamedAccount(accounts, s.AccountID); err != nil {
			return err
		}
	case legacyLogin(accounts):
		a.useHuman(accounts[0]) // Pre-upgrade session and login.
	case len(accounts) > 0:
		return errors.New("session has no account binding")
	default:
		if err := a.selectAgent(false); err != nil {
			return err
		}
	}
	if a.kind == credentialNone || a.kind == credentialAgent && a.agentRole != "write" {
		return nil
	}
	prefix, err := a.projectPath()
	if err != nil {
		return err
	}
	wireID := in.SessionID
	if s.Segment != "" {
		wireID = s.Segment
	}
	base := prefix + "/sessions/" + wireID
	var cursor transcript.Cursor
	if _, err = a.request("GET", base+"/cursor", nil, &cursor); err != nil {
		return err
	}
	f := transcript.File{Path: in.Transcript, Cwd: in.Cwd, Session: in.SessionID, Cursor: cursor.Last, Boundary: s.Boundary, NotBefore: s.EnabledAt, Wiki: filepath.Join(s.Path, "wiki")}
	delta, err := f.Read(ctx)
	if err != nil || !delta.Valid() {
		return err
	}
	var buf bytes.Buffer
	raw, err := json.Marshal(delta)
	if err != nil || len(raw) > transcript.MaxExpanded {
		return err
	}
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return err
	}
	if _, err = gz.Write(raw); err != nil {
		return err
	}
	if err = gz.Close(); err != nil {
		return err
	}
	if buf.Len() > transcript.MaxCompressed {
		return nil
	}
	path, err := sessionPath(in.SessionID)
	if err != nil {
		return err
	}
	state, err := readSession(path, time.Now())
	if err != nil || state.Disabled || state.Namespace != s.Namespace || state.Server != s.Server || state.AccountID != s.AccountID || state.Segment != s.Segment || state.Boundary != s.Boundary {
		return nil
	}
	var ack transcript.Cursor
	if _, err = a.request("POST", base+"/append", compressedJSON(buf.Bytes()), &ack); err != nil {
		return err
	}
	if ack.Last != delta.Last {
		return errors.New("session upload not acknowledged")
	}
	return nil
}
