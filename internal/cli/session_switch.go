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

func activeSelection(sid string, now time.Time) (*sessionState, string, error) {
	path, err := sessionPath(sid)
	if err != nil {
		return nil, "", err
	}
	s, err := readSession(path, now)
	if err != nil || s.Disabled || s.Namespace == "" {
		return nil, "", errors.New("switch requires an active selection with sharing enabled")
	}
	b, err := readRegular(path + ".transcript")
	if err != nil || !filepath.IsAbs(string(b)) {
		return nil, "", errors.New("no transcript from the parent hook; resume the session before switching")
	}
	return s, string(b), nil
}

func switchSelection(sid string, now time.Time, old, next *sessionState, log string, sendPrevious bool) error {
	if sendPrevious {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		if err := uploadDelta(sessionHookInput{SessionID: sid, Transcript: log, Cwd: cwd}, old); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cut, err := transcript.LatestID(ctx, log, sid)
	if err != nil {
		return err
	}
	// The server binds each wire ID to a single project and sender. A fresh
	// segment also prevents an A -> B -> A switch from reusing A's cursor.
	next.Boundary = cut
	next.Segment = auth.Token()
	return writeSession(sid, now, old, func(*sessionState) (*sessionState, bool) { return next, true })
}
