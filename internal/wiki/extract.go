package wiki

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/mash/kioku/internal/source"
)

var documentName = regexp.MustCompile(`^wiki/document-[0-9]+\.md$`)
var documentLink = regexp.MustCompile(`\]\((?:\./|wiki/)?(document-[0-9]+\.md)(#[^)]*)?\)`)

// ExtractionPages maps temporary names to durable identities. Apply the same
// deterministic transformation at validation and when replaying the hashed archive.
func ExtractionPages(files map[string]string, sid string) (map[string]string, error) {
	out := make(map[string]string, len(files))
	paths := map[string]string{}
	session := Origin{Session: sid}
	for path, body := range files {
		var origin Origin
		if path == "wiki/session.md" {
			if strings.HasPrefix(body, "---\n") || strings.HasPrefix(body, "---\r\n") {
				if _, err := source.Frontmatter(body); err != nil {
					return nil, errors.New("invalid session header")
				}
				body = source.StripFrontmatter(body)
			}
			origin = session
			body = fmt.Sprintf("---\nsession_id: %q\n---\n%s", sid, body)
		} else {
			var err error
			origin, err = ReadOrigin(body, sid)
			if err != nil {
				return nil, err
			}
			if path != origin.Path() && (origin.Session != "" || !documentName.MatchString(path)) {
				return nil, errors.New("wrong source filename")
			}
		}
		name := origin.Path()
		if prior, ok := out[name]; ok && prior != body {
			return nil, errors.New("duplicate source identity")
		}
		paths[path] = name
		out[name] = body
	}
	if body, ok := out[session.Path()]; ok {
		missing := false
		out[session.Path()] = documentLink.ReplaceAllStringFunc(body, func(link string) string {
			m := documentLink.FindStringSubmatch(link)
			path, ok := paths["wiki/"+m[1]]
			if !ok {
				missing = true
			}
			return "](" + strings.TrimPrefix(path, "wiki/") + m[2] + ")"
		})
		if missing {
			return nil, errors.New("missing linked document")
		}
	}
	return out, nil
}
