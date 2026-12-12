package server

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/source"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/internal/wiki"
)

// PrepareSessionWiki is an offline operation, before starting the server.
// Prepare immutable objects first, then switch all project references at once.
func (s *Server) PrepareSessionWiki(ctx context.Context) error {
	var projects []store.ProjectRow
	err := s.Store.Read(ctx, func(q *store.Queries) error {
		var err error
		projects, err = q.CutoverProjects()
		if err != nil {
			return err
		}
		var pending, jobs int
		for _, p := range projects {
			if p.Deleting {
				return errors.New("finish project deletion before cutover")
			}
			n, k, err := q.ProjectCounts(p.ID)
			if err != nil {
				return err
			}
			pending += n
			jobs += k
		}
		if pending+jobs != 0 {
			return fmt.Errorf("drain before cutover: %d pending inputs, %d pending jobs", pending, jobs)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, p := range projects {
		if err = s.convertSources(ctx, p); err != nil {
			return fmt.Errorf("project %s: %w", p.ID, err)
		}
	}
	return nil
}

var sourceLink = regexp.MustCompile(`(\]\((?:\./|wiki/)?|\[\[)(source-[A-Za-z0-9_-]+\.md)([)#|\]])`)

func (s *Server) convertSources(ctx context.Context, p store.ProjectRow) error {
	var tree wikiTree
	if err := s.Store.Read(ctx, func(q *store.Queries) error {
		var err error
		tree, err = wikiProjection(q, p)
		return err
	}); err != nil {
		return err
	}
	names := map[string]string{}
	rows := map[string]store.WikiFileRow{}
	for name, row := range tree.Files {
		if !wiki.IsSource(name) || row.Data.SourceID != "" {
			continue
		}
		body, err := s.wikiFile(ctx, tree, name)
		if err != nil {
			return err
		}
		key, err := wiki.SourceURL(body)
		if err != nil || source.ValidateSourceURL(key) != nil {
			return errors.New("invalid legacy source identity")
		}
		origin := wiki.Origin{URL: key}
		dest := origin.Path()
		if _, exists := rows[dest]; exists {
			return errors.New("duplicate source identity")
		}
		if _, exists := tree.Files[dest]; exists && name != dest {
			return errors.New("occupied source filename")
		}
		row.Path = dest
		row.Data.SourceID = key
		row.Data.SourceRevision = p.Data.SourceRevision + 1
		if fm, err := source.Frontmatter(body); err == nil && fm.Decode(&origin) == nil {
			if t, e := time.Parse(time.RFC3339Nano, origin.Updated); e == nil {
				row.Data.Updated = t.UTC().Format(time.RFC3339Nano)
			}
		}
		names[path.Base(name)] = path.Base(dest)
		rows[dest] = row
	}
	if len(rows) == 0 {
		return nil
	}
	for name, row := range tree.Files {
		if wiki.IsSource(name) {
			continue
		}
		body, err := s.wikiFile(ctx, tree, name)
		if err != nil {
			return err
		}
		updated := sourceLink.ReplaceAllStringFunc(body, func(link string) string {
			old := sourceLink.FindStringSubmatch(link)[2]
			if dst, ok := names[old]; ok {
				return strings.Replace(link, old, dst, 1)
			}
			return link
		})
		if updated == body {
			continue
		}
		row.Hash = string(model.HashContent([]byte(updated)))
		row.Data.Bytes = int64(len(updated))
		if err = s.Blobs.Put(ctx, wikiKey(row), []byte(updated)); err != nil {
			return err
		}
		rows[name] = row
	}
	return s.Store.Write(ctx, func(q *store.Queries) error {
		current, err := q.Project(p.ID)
		if err != nil {
			return err
		}
		if !equalOptional(current.WikiRevision, p.WikiRevision) {
			return errors.New("project changed during cutover")
		}
		for old, newName := range names {
			if old != newName {
				if err = q.DeleteWikiFile(p.ID, "wiki/"+old); err != nil {
					return err
				}
			}
		}
		for _, row := range rows {
			if err = q.PutWikiFile(row); err != nil {
				return err
			}
		}
		now := s.storage.now().UnixMilli()
		current.Data.SourceRevision++
		current.WikiRevision = store.NullableString(s.storage.id())
		current.Data.WikiUpdatedAt = &now
		current.NextGenerateAt = &now
		return q.PutProject(current)
	})
}
