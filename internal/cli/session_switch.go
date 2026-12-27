package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/mash/kioku/internal/atomicfile"
	"github.com/mash/kioku/internal/auth"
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

// Only changing projects needs a new cursor. Initial selection includes the
// first message, and selecting the current project preserves its upload state.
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
	path, err := sessionPath(sid)
	if err != nil {
		return err
	}
	log, err := readRegular(path + ".transcript")
	if err != nil || !filepath.IsAbs(string(log)) {
		return errors.New("no transcript from the parent hook; resume the session before switching")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cut, err := transcript.LatestID(ctx, string(log), sid)
	if err != nil {
		return err
	}
	// The server binds each wire ID to a single project and sender. A fresh
	// segment also prevents an A -> B -> A switch from reusing A's cursor.
	next.Boundary = cut
	next.Segment = auth.Token()
	return writeSession(sid, now, old, func(*sessionState) (*sessionState, bool) { return next, true })
}
