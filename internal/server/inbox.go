package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/internal/transcript"
)

const cursorRoute = "GET /api/projects/{org}/{slug}/sessions/{sid}/cursor"
const appendRoute = "POST /api/projects/{org}/{slug}/sessions/{sid}/append"

var conversationID = regexp.MustCompile("^[A-Za-z0-9_-]{1,160}$")

func (s *Server) transcript(w http.ResponseWriter, r *http.Request, uid string) error {
	pid, sid := r.PathValue("project"), r.PathValue("sid")
	if !conversationID.MatchString(sid) {
		return fail(400, "invalid session identifier")
	}
	ctx := r.Context()
	var cursor transcript.Cursor
	check := func(q *store.Queries) error {
		if err := s.checkMutation(q, r, uid, pid); err != nil {
			return err
		}
		p, err := sqlMember(q, pid, uid)
		if err != nil {
			return err
		}
		project, user, last, err := q.TranscriptCursor(sid)
		if err == nil && (project != pid || user != uid) {
			return fail(403, "session unavailable")
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		cursor.Last = last
		size, err := wikiCapacity(q, p)
		if err != nil {
			return err
		}
		if size > s.Config.MaxWikiBytes {
			return fail(413, "wiki capacity exceeded")
		}
		return nil
	}
	if err := s.Store.Read(ctx, check); err != nil {
		return err
	}
	if r.Method == "GET" {
		jsonOut(w, 200, cursor)
		return nil
	}
	if r.Header.Get("Content-Encoding") != "gzip" {
		return fail(415, "gzip required")
	}
	gz, err := gzip.NewReader(http.MaxBytesReader(w, r.Body, transcript.MaxCompressed))
	if err != nil {
		return fail(400, "invalid compressed delta")
	}
	defer func() { _ = gz.Close() }()
	raw, err := io.ReadAll(io.LimitReader(gz, transcript.MaxExpanded+1))
	if err != nil || len(raw) > transcript.MaxExpanded {
		return fail(413, "invalid or oversized session delta")
	}
	var d transcript.Delta
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&d) != nil || decoder.Decode(new(any)) != io.EOF || !d.Valid() {
		return fail(400, "invalid session delta")
	}
	o := s.storage
	unlock, err := o.lock(ctx, pid)
	if err != nil {
		return err
	}
	defer unlock()
	if err = s.Store.Read(ctx, check); err != nil {
		return err
	}
	if cursor.Last == d.Last {
		jsonOut(w, 200, cursor)
		return nil
	}
	if cursor.Last != d.Base {
		return fail(409, "cursor changed")
	}
	id := o.id()
	item := store.InboxRow{ID: id, ProjectID: pid, SourceURL: id, Created: o.now().UnixMilli(), Data: store.InboxData{Submitter: uid, SessionID: sid}}
	if err = o.saveDelta(ctx, item, raw, d.Last, s.requestHook(ctx, pid), func(q *store.Queries) error {
		if err := check(q); err != nil {
			return err
		}
		if cursor.Last != d.Base {
			return fail(409, "cursor changed")
		}
		return nil
	}); err != nil {
		return err
	}
	jsonOut(w, http.StatusAccepted, transcript.Cursor{Last: d.Last})
	return nil
}
func (o *storageOperations) saveDelta(ctx context.Context, item store.InboxRow, raw []byte, last string, hook mutationHook, check func(*store.Queries) error) error {
	pid := item.ProjectID
	if err := o.objects.Put(ctx, sqlInboxKey(item), raw); err != nil {
		return err
	}
	return hook.write(ctx, o.db, func(q *store.Queries) error {
		if err := check(q); err != nil {
			return err
		}
		if err := q.SaveTranscriptCursor(item.Data.SessionID, pid, item.Data.Submitter, last); err != nil {
			return err
		}
		if err := q.PutInbox(item); err != nil {
			return err
		}
		p, err := q.Project(pid)
		if err != nil {
			return err
		}
		if p.NextGenerateAt != nil {
			return nil
		}
		wait := 12 * time.Hour
		if p.WikiRevision == nil && !p.Data.GenerationStarted {
			wait = time.Hour
		}
		due := o.now().Add(wait).UnixMilli()
		p.NextGenerateAt = &due
		return q.PutProject(p)
	})
}
