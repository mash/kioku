package wiki

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/mash/kioku/internal/source"
)

type Origin struct {
	URL     string `yaml:"source_url"`
	Session string `yaml:"session_id"`
	Updated string `yaml:"updated_at"`
	Fetched string `yaml:"fetched_at"`
}

func (o Origin) ID() string {
	if o.Session != "" {
		return "session:" + o.Session
	}
	return o.URL
}

var separators = regexp.MustCompile("[^a-z0-9]+")
var sensitiveQuery = regexp.MustCompile("(?i)(token|signature|secret|password|credential|api.?key|^sig$|^code$|^auth$)")

func (o Origin) Path() string {
	slug, key := "session", o.Session
	if key == "" {
		key = o.URL
		slug = "local"
		if u, err := url.Parse(key); err == nil && u.Host != "" {
			slug = strings.Trim(separators.ReplaceAllString(strings.ToLower(u.Hostname()+u.EscapedPath()), "-"), "-")
			slug = strings.TrimRight(slug[:min(100, len(slug))], "-")
			if slug == "" {
				slug = "document"
			}
		}
	}
	return fmt.Sprintf("wiki/source-%s-%.8x.md", slug, sha256.Sum256([]byte(key)))
}

func ReadOrigin(body, sid string) (Origin, error) {
	var o Origin
	fm, err := source.Frontmatter(body)
	if err != nil || fm.Decode(&o) != nil || strings.TrimSpace(source.StripFrontmatter(body)) == "" {
		return o, errors.New("source requires YAML and text")
	}
	if o.Session != "" {
		if o.Session != sid || o.URL != "" {
			return o, errors.New("unexpected session")
		}
		o.Updated = ""
		o.Fetched = ""
		return o, nil
	}
	if source.ValidateSourceURL(o.URL) != nil {
		return o, errors.New("invalid source_url")
	}
	u, _ := url.Parse(o.URL)
	for k := range u.Query() {
		if sensitiveQuery.MatchString(k) {
			return o, errors.New("sensitive source_url")
		}
	}
	if o.Updated == "" {
		o.Updated = o.Fetched
	}
	for _, field := range []*string{&o.Updated, &o.Fetched} {
		t, err := source.Timestamp(*field)
		if err != nil {
			return o, errors.New("expected RFC3339 fetched_at and updated_at")
		}
		*field = t.UTC().Format(time.RFC3339Nano)
	}
	return o, nil
}

func IsSource(name string) bool { return strings.HasPrefix(name, "wiki/source-") }

var internalLink = regexp.MustCompile(`\]\((?:\./|wiki/)?((?:source-|analysis-)[a-z0-9-]+\.md)(?:#[^)]*)?\)`)

func ValidateStage(files, previous map[string]string, sid string) error {
	if sid == "" {
		for _, path := range []string{"wiki/index.md", "wiki/overview.md", "wiki/log.md"} {
			if strings.TrimSpace(files[path]) == "" {
				return fmt.Errorf("required page missing: %s", path)
			}
		}
	}
	for path, body := range files {
		if !ValidFile(path) || !outputPath.MatchString(path) {
			return errors.New("invalid page name")
		}
		if sid != "" {
			o, err := ReadOrigin(body, sid)
			if err != nil {
				return err
			}
			if o.Path() != path {
				return errors.New("wrong source filename")
			}
			if old, ok := previous[path]; ok {
				// Cutover preserves original document bodies, which can predate fetched_at.
				var prior Origin
				fm, err := source.Frontmatter(old)
				if err != nil || fm.Decode(&prior) != nil || prior.Session != o.Session || prior.URL != o.URL {
					return errors.New("source identifier collision")
				}
			}
			if o.Session == "" {
				continue
			}
		} else if path != "wiki/index.md" && path != "wiki/log.md" && path != "wiki/overview.md" && !strings.HasPrefix(path, "wiki/analysis-") {
			return errors.New("only analysis pages, index, overview and log are writable")
		}
		for _, m := range internalLink.FindAllStringSubmatch(body, -1) {
			target := "wiki/" + m[1]
			if _, ok := files[target]; !ok {
				if _, ok = previous[target]; !ok || (!IsSource(target) && sid == "") {
					return errors.New("broken wiki link: " + target)
				}
			}
		}
	}
	return nil
}
