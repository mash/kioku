package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/mash/kioku/internal/source"
)

// A created: source records that a tool created or changed a resource. It
// keeps only the identifiers from the tool's response, so capture can read
// the resource back with a read tool instead of repeating the write.
const createdSourcePrefix = "created:"

const (
	maxCreatedFields     = 8
	maxCreatedValueBytes = 400
	maxCreatedDepth      = 8
)

// createdToolCall is the JSON payload of a created: source. Its field order
// is the canonical order, and keeps "tool" last like captureToolCall.
type createdToolCall struct {
	Response map[string]string `json:"response"`
	Tool     string            `json:"tool"`
}

// isMCPWriteTool reports whether an MCP tool name says that it creates or
// changes a resource that can be read back.
func isMCPWriteTool(name string) bool {
	server, tool := mcpToolParts(name)
	if server == "" || strings.HasPrefix(name, "mcp__plugin_kioku_kioku__") {
		return false
	}
	write := false
	for _, word := range mcpToolWords(tool) {
		switch word {
		case "delete", "remove", "trash", "archive", "unshare", "send":
			return false
		case "create", "add", "publish", "upload", "write", "put", "update", "edit", "append", "insert", "duplicate", "copy", "save":
			write = true
		}
	}
	return write
}

func mcpToolWords(tool string) []string {
	tool = acronymToolBoundary.ReplaceAllString(tool, "${1}_${2}")
	tool = camelToolBoundary.ReplaceAllString(tool, "${1}_${2}")
	return strings.FieldsFunc(strings.ToLower(tool), func(r rune) bool { return r == '-' || r == '_' })
}

// createdSource builds a created: source from a write tool's response, or
// returns "" when the response names no readable resource.
func createdSource(tool string, response json.RawMessage) string {
	fields := createdFields(response)
	if len(fields) == 0 {
		return ""
	}
	out, err := encodeCaptureJSON(createdToolCall{Response: fields, Tool: tool})
	if err != nil || len(out)+len(createdSourcePrefix) > maxCaptureSourceBytes {
		return ""
	}
	return createdSourcePrefix + string(out)
}

// createdFields collects identifier and URL fields from a tool response.
// Built-in tools pass an object; MCP tools pass content blocks whose text is
// usually JSON. Shallower fields win, then keys in sorted order.
func createdFields(response json.RawMessage) map[string]string {
	var root any
	if decodeCreatedJSON(response, &root) != nil {
		return nil
	}
	fields := map[string]string{}
	var texts []string
	level := []any{root}
	for depth := 0; depth <= maxCreatedDepth && len(level) > 0; depth++ {
		var next []any
		for _, v := range level {
			switch v := v.(type) {
			case string:
				var inner any
				if decodeCreatedJSON([]byte(v), &inner) == nil {
					if _, scalar := inner.(string); !scalar {
						next = append(next, inner)
						continue
					}
				}
				texts = append(texts, v)
			case []any:
				next = append(next, v...)
			case map[string]any:
				keys := make([]string, 0, len(v))
				for k := range v {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					child := v[k]
					if value, ok := createdValue(k, child); ok {
						if _, seen := fields[k]; !seen && len(fields) < maxCreatedFields {
							fields[k] = value
						}
						continue
					}
					if _, scalar := child.(json.Number); scalar {
						continue
					}
					next = append(next, child)
				}
			}
		}
		level = next
	}
	if _, ok := fields["url"]; !ok && len(fields) < maxCreatedFields {
		for _, text := range texts {
			if u := textHTTPSURL.FindString(text); u != "" && source.ValidateHTTPS(u) == nil {
				fields["url"] = u
				break
			}
		}
	}
	return fields
}

var textHTTPSURL = regexp.MustCompile(`https://[^\s"'<>()\[\]{}]+[^\s"'<>()\[\]{}.,;:!?]`)

func createdValue(key string, v any) (string, bool) {
	var value string
	switch v := v.(type) {
	case string:
		value = v
	case json.Number:
		value = v.String()
	default:
		return "", false
	}
	return value, validCreatedField(key, value)
}

func validCreatedField(key, value string) bool {
	if value == "" || len(value) > maxCreatedValueBytes || !utf8.ValidString(value) || strings.ContainsAny(value, "\t\r\n") {
		return false
	}
	switch createdKeyKind(key) {
	case "id":
		return true
	case "url":
		return source.ValidateHTTPS(value) == nil
	}
	return false
}

func createdKeyKind(key string) string {
	lower := strings.ToLower(key)
	switch {
	case lower == "id" || strings.HasSuffix(lower, "_id") || strings.HasSuffix(key, "Id") || strings.HasSuffix(key, "ID"):
		return "id"
	case lower == "url" || lower == "uri" || lower == "link" || lower == "permalink" ||
		strings.HasSuffix(lower, "_url") || strings.HasSuffix(lower, "_uri") || strings.HasSuffix(lower, "_link") ||
		strings.HasSuffix(key, "Url") || strings.HasSuffix(key, "URL") || strings.HasSuffix(key, "Uri") || strings.HasSuffix(key, "Link"):
		return "url"
	}
	return ""
}

func decodeCreatedJSON(data []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return errors.New("expected one JSON value")
	}
	return nil
}

// parseCreatedSource validates a canonical created: source.
func parseCreatedSource(raw string) (*createdToolCall, error) {
	payload, ok := strings.CutPrefix(raw, createdSourcePrefix)
	if !ok {
		return nil, errors.New("not a created: source")
	}
	var call createdToolCall
	if err := json.Unmarshal([]byte(payload), &call); err != nil {
		return nil, err
	}
	if call.Tool != artifactToolName && !isMCPWriteTool(call.Tool) {
		return nil, errors.New("created: source must name a write tool")
	}
	if len(call.Response) == 0 || len(call.Response) > maxCreatedFields {
		return nil, errors.New("created: source must have 1 to 8 response fields")
	}
	for k, v := range call.Response {
		if !validCreatedField(k, v) {
			return nil, errors.New("created: source has an invalid response field")
		}
	}
	out, err := encodeCaptureJSON(call)
	if err != nil {
		return nil, err
	}
	if createdSourcePrefix+string(out) != raw {
		return nil, errors.New("created: source must be in canonical form")
	}
	return &call, nil
}

// createdSourceURLs returns the URLs a created: source recorded.
func createdSourceURLs(raw string) []string {
	call, err := parseCreatedSource(raw)
	if err != nil {
		return nil
	}
	var urls []string
	for k, v := range call.Response {
		if createdKeyKind(k) == "url" {
			urls = append(urls, v)
		}
	}
	return urls
}

// isRecordedCallSource reports a source that capture re-reads with a tool
// instead of fetching, and that has no server-side identity until accepted.
func isRecordedCallSource(src string) bool {
	return strings.HasPrefix(src, toolSourcePrefix) || strings.HasPrefix(src, createdSourcePrefix)
}
