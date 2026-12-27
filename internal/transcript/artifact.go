package transcript

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Never serialize the raw result. The reported path is only a local
// cross-check against the input of the matching publish call.
type toolMetadata struct {
	Agent, Published, Path string
	Failed                 bool
}

func (m *toolMetadata) UnmarshalJSON(data []byte) error {
	*m = toolMetadata{}
	if len(data) == 0 {
		return nil
	}
	switch data[0] {
	case '"':
		m.setLine(text(data))
	case '{':
		var result struct {
			Agent             string `json:"agentId"`
			Status, URL, Path string
			Success           *bool
			Error             any
		}
		if json.Unmarshal(data, &result) != nil {
			return nil
		}
		if result.Status == "completed" {
			m.Agent = result.Agent
		}
		m.Failed = result.Success != nil && !*result.Success || result.Error != nil ||
			result.Status == "failed" || result.Status == "error"
		m.Published, m.Path = result.URL, result.Path
	}
	return nil
}

func artifactCall(input json.RawMessage) toolCall {
	var arg struct {
		Action string
		Path   string `json:"file_path"`
	}
	publish := json.Unmarshal(input, &arg) == nil && (arg.Action == "publish" || arg.Action == "" && arg.Path != "")
	return toolCall{allowed: true, publish: publish, path: arg.Path}
}

var artifactURL = regexp.MustCompile(`^https://claude\.ai/(?:artifact|code/artifact|public/artifacts)/[a-zA-Z0-9_-]+$`)
var publishLine = regexp.MustCompile(`^Published [^\r\n]+ at (https://[^ \t\r\n]+) \(Version [0-9]+, version id [^() \t\r\n]+\)`)

func (m *toolMetadata) setLine(body string) {
	m.Failed = strings.HasPrefix(strings.TrimSpace(body), "Error:")
	if match := publishLine.FindStringSubmatch(body); match != nil {
		m.Published = match[1]
	}
}

func (m toolMetadata) publishedURL(content json.RawMessage) string {
	var result toolMetadata
	if len(content) > 0 && content[0] == '{' {
		if json.Unmarshal(content, &result) != nil {
			return ""
		}
	} else {
		result.setLine(text(content))
	}
	if m.Failed || result.Failed || m.Published != "" && result.Published != "" && m.Published != result.Published {
		return ""
	}
	url := m.Published
	if url == "" {
		url = result.Published
	}
	if !artifactURL.MatchString(url) || clean(url, "") != url {
		return ""
	}
	return url
}

// A publish result cannot direct us to an arbitrary file. Require both
// paths to name the same HTML file under the hook working directory.
func (f File) publishedHTML(input, reported, timestamp string) string {
	if !filepath.IsAbs(f.Cwd) || input == "" || !filepath.IsAbs(reported) ||
		strings.Contains("/"+input+"/", "/../") || strings.Contains(reported+"/", "/../") {
		return ""
	}
	absolute := func(path string) string {
		if filepath.IsAbs(path) {
			return filepath.Clean(path)
		}
		return filepath.Join(f.Cwd, path)
	}
	path := absolute(input)
	ext := strings.ToLower(filepath.Ext(path))
	if (ext != ".html" && ext != ".htm") || path != absolute(reported) || clean(path, f.Wiki) != path {
		return ""
	}
	name, err := filepath.Rel(f.Cwd, path)
	if err != nil || !filepath.IsLocal(name) {
		return ""
	}
	at, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return ""
	}
	root, err := os.OpenRoot(f.Cwd)
	if err != nil {
		return ""
	}
	defer func() { _ = root.Close() }()
	for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
		if info, err := root.Lstat(dir); err != nil || !info.IsDir() {
			return ""
		}
	}
	const limit = 8 << 20
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit || info.ModTime().After(at) {
		return ""
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	before, err := file.Stat()
	if err != nil || !os.SameFile(info, before) || before.Sys().(*syscall.Stat_t).Nlink != 1 {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) {
		return ""
	}
	after, err := file.Stat()
	if err != nil || !after.ModTime().Equal(info.ModTime()) || info.Size() != int64(len(data)) {
		return ""
	}
	return clean(string(data), f.Wiki)
}
