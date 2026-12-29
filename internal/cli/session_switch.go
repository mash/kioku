package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/mash/kioku/internal/atomicfile"
	"github.com/mash/kioku/internal/transcript"
)

// Only the host hook knows the active transcript. Keep its path local, separate
// from selection so that a startup hook cannot enable uploads.
func rememberTranscript(path, log string) {
	if path == "" || !filepath.IsAbs(log) || ensureDirectory(filepath.Dir(path)) != nil {
		return
	}
	_ = atomicfile.Write(path+".transcript", []byte(log), 0600)
}

// Initial selection includes the first message. Reselection keeps the cursor.
func (a *App) switchFrom(sid string, now time.Time) (*sessionState, error) {
	path, err := sessionPath(sid)
	if err != nil {
		// Selection also works outside a host session.
		return nil, nil
	}
	old, err := readSession(path, now)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if old.Namespace == "" {
		return nil, nil
	}
	if old.Server != a.Config.Server {
		return nil, errors.New("start a new session to change server")
	}
	if old.Namespace == a.targetNamespace() {
		return nil, nil
	}
	if old.Disabled {
		return nil, errors.New("cannot switch projects while sharing is disabled")
	}
	return old, nil
}

func switchSelection(sid string, now time.Time, old, next *sessionState) error {
	if err := startSegment(sid, next); err != nil {
		return err
	}
	return editSession(sid, now, func(current *sessionState) (*sessionState, error) {
		// The selection checked before the pull must still be active.
		if current == nil || current.Disabled || current.Namespace != old.Namespace || current.Segment != old.Segment ||
			current.Server != next.Server || current.AccountID != next.AccountID || next.Namespace == current.Namespace {
			return nil, errors.New("session changed or switch is not allowed")
		}
		next.EnabledAt = current.EnabledAt
		return next, nil
	})
}

func (a *App) enable(sid string, now time.Time) error {
	if !safeID(sid) {
		return errors.New("no active Kioku session")
	}
	return editSession(sid, now, func(s *sessionState) (*sessionState, error) {
		if s == nil || s.Namespace == "" {
			return nil, errors.New("select a project before enabling uploads")
		}
		// Global flags cannot override consent for a different destination.
		if a.projectNamespace != "" && a.projectNamespace != s.Namespace ||
			a.Config.Server != "" && a.Config.Server != s.Server ||
			a.accountName != "" && a.accountName != s.AccountID {
			return nil, errors.New("session enable uses the selected project, server and account only")
		}
		if a.Dir != "" {
			dir, err := filepath.Abs(a.Dir)
			if err != nil || dir != s.Path {
				return nil, errors.New("session enable requires the selected project directory")
			}
		}
		if !s.Disabled {
			return nil, errors.New("session uploads are already enabled")
		}
		if err := startSegment(sid, s); err != nil {
			return nil, err
		}
		s.Disabled = false
		s.EnabledAt = now
		return s, nil
	})
}

// A new server cursor and an exclusive local boundary keep earlier events
// out of both the upload and its conversational context.
func startSegment(sid string, next *sessionState) error {
	path, err := sessionPath(sid)
	if err != nil {
		return err
	}
	log, err := readRegular(path + ".transcript")
	if err != nil || !filepath.IsAbs(string(log)) {
		return errors.New("no transcript from the parent hook; resume the session and try again")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cut, err := transcript.LatestID(ctx, string(log), sid)
	if err != nil {
		return err
	}
	next.Boundary = cut
	next.Segment = newToken()
	return nil
}
