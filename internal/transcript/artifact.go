package transcript

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Keep only completed child references and candidate publish URLs. Claude
// also puts local paths, private metadata and arbitrary MCP arrays here.
type toolMetadata struct {
	Agent, Published string
	Failed           bool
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
			Agent       string `json:"agentId"`
			Status, URL string
			Success     *bool
			Error       any
		}
		if json.Unmarshal(data, &result) != nil {
			return nil
		}
		if result.Status == "completed" {
			m.Agent = result.Agent
		}
		m.Failed = result.Success != nil && !*result.Success || result.Error != nil ||
			result.Status == "failed" || result.Status == "error"
		m.Published = result.URL
	}
	return nil
}

func isPublish(input json.RawMessage) bool {
	var arg struct {
		Action string
		Path   string `json:"file_path"`
	}
	return json.Unmarshal(input, &arg) == nil && (arg.Action == "publish" || arg.Action == "" && arg.Path != "")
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
