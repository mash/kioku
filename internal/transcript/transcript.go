// Package transcript translates local chat logs into the text-only Kioku wire format.
package transcript

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mash/kioku/internal/source"
)

const MaxCompressed = 32 << 20
const MaxExpanded = 256 << 20

type Cursor struct {
	Last string `json:"last_message_uuid"`
}
type Delta struct {
	Base    string  `json:"base"`
	Last    string  `json:"last_message_uuid"`
	Context []Event `json:"context,omitempty"`
	Events  []Event `json:"events"`
}
type Event struct {
	ID        string `json:"id"`
	Time      string `json:"time,omitempty"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	Tool      string `json:"tool,omitempty"`
	Call      string `json:"call_id,omitempty"`
	Agent     string `json:"agent,omitempty"`
	SourceURL string `json:"source_url,omitempty"`
}

func (d Delta) Valid() bool {
	if len(d.Events) == 0 || d.Last == "" || d.Last == d.Base || len(d.Last) > 256 || len(d.Base) > 256 {
		return false
	}
	for _, e := range d.Context {
		if e.ID == "" || len(e.ID) > 256 || e.Text == "" || e.Kind != "user" && e.Kind != "assistant" {
			return false
		}
	}
	last := ""
	for _, e := range d.Events {
		if e.Agent == "" {
			last = e.ID
		}
		if e.ID == "" || len(e.ID) > 256 || e.Text == "" {
			return false
		}
		switch e.Kind {
		case "user", "assistant", "input", "result", "summary":
		default:
			return false
		}
	}
	return last == d.Last
}

type File struct {
	Path, Session, Cursor, Boundary, Wiki, Cwd string
	NotBefore                                  time.Time
}
type record struct {
	Type    string `json:"type"`
	UUID    string `json:"uuid"`
	Session string `json:"sessionId"`
	Time    string `json:"timestamp"`
	Summary bool   `json:"isCompactSummary"`
	Message block  `json:"message"`
	Payload block  `json:"payload"`
	Fork    struct {
		Session string `json:"sessionId"`
		Message string `json:"messageUuid"`
	} `json:"forkedFrom"`
	Result toolMetadata `json:"toolUseResult"`
}

type toolCall struct {
	allowed, publish bool
	path             string
}

type block struct {
	Type, Role, Name, ID, Text        string
	Call                              string `json:"call_id"`
	Use                               string `json:"tool_use_id"`
	IsError                           bool   `json:"is_error"`
	Content, Input, Output, Arguments json.RawMessage
	Namespace, Status                 string
	Action                            json.RawMessage
	Parent                            string `json:"forked_from_id"`
}

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
var sensitive = regexp.MustCompile(`(?i)(^|[/\s"'=:])(\.env(\.[\w.-]+)?|\.netrc|\.npmrc|\.ssh|\.aws|\.gnupg|\.config/kioku/(auth|agents)|credentials(\.\w+)?|auth\.json|id_(rsa|ed25519)|[^/ \t"]+\.(pem|key|p12))([/\\\s"'\x60]|$)|kioku[_-]{1,2}(wiki|view|cli_login_code)|cli_login_code|kioku["']?\s+agent\s+login|BEGIN [A-Z ]*PRIVATE KEY|data:[^; ]+;base64,`)
var secrets = regexp.MustCompile(`(?i)((?:authorization["']?\s*[:=]\s*["']?)?(?:bearer|basic)\s+|(?:authorization|kioku_session|kioku_oauth|api[_-]?key|password|passwd|secret|token|access[_-]?key|signature|x-amz-signature|x-goog-signature|sig|code)["']?\s*[:=]\s*["']?)[^\s"'&,}]+|(?:sk-|gh[pousr]_|github_pat_|xox[baprs]-|kioku_(?:agent|user|job|session|code|loopback|oauth|access|refresh)[_.-]|AKIA)[a-zA-Z0-9_.-]{8,}`)

func clean(s, wiki string) string {
	if strings.Contains(s, `\"`) {
		decoded := strings.ReplaceAll(s, `\"`, `"`)
		if sensitive.MatchString(decoded) || secrets.MatchString(decoded) {
			return ""
		}
	}
	if s == "" || strings.ContainsRune(s, 0) || sensitive.MatchString(s) || wiki != "" && strings.Contains(s, wiki) || strings.Contains(s, "/.local/share/kioku/projects/") {
		return ""
	}
	return secrets.ReplaceAllString(s, "[redacted]")
}
func text(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	var parts []block
	if raw[0] == '[' && json.Unmarshal(raw, &parts) == nil {
		var out []string
		for _, p := range parts {
			switch p.Type {
			case "text", "input_text", "output_text":
				out = append(out, p.Text)
			}
		}
		return strings.Join(out, "\n")
	}
	if raw[0] == '{' {
		var fields map[string]any
		if json.Unmarshal(raw, &fields) != nil {
			return ""
		}
		scrub(fields)
		b, _ := json.Marshal(fields)
		return string(b)
	}
	return string(raw)
}
func scrub(v any) {
	switch m := v.(type) {
	case map[string]any:
		for k, x := range m {
			switch strings.ToLower(k) {
			case "image", "images", "image_url", "base64", "encrypted_content", "thinking", "signature", "binary", "blob", "audio", "authorization", "password", "api_key", "token", "secret":
				delete(m, k)
			default:
				scrub(x)
			}
		}
	case []any:
		for _, x := range m {
			scrub(x)
		}
	}
}

// Only follow regular artifacts inside the current session. A tool response
// cannot redirect the reader to a different file via a symbolic link.
func (f File) artifact(dir, name string) bool {
	if !idPattern.MatchString(f.Session) || filepath.Base(name) != name {
		return false
	}
	path := filepath.Dir(f.Path)
	for _, part := range []string{f.Session, dir} {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	info, err := os.Lstat(filepath.Join(path, name))
	return err == nil && info.Mode().IsRegular()
}

func (f File) external(s string) string {
	if !strings.HasPrefix(strings.TrimSpace(s), "<persisted-output>") || !idPattern.MatchString(f.Session) {
		return s
	}
	dir := filepath.Join(filepath.Dir(f.Path), f.Session, "tool-results")
	_, tail, ok := strings.Cut(s, dir+string(filepath.Separator))
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(tail, "\n")
	name = strings.TrimSpace(name)
	if !strings.HasSuffix(name, ".txt") || !f.artifact("tool-results", name) {
		return ""
	}
	root, err := os.OpenRoot(filepath.Dir(f.Path))
	if err != nil {
		return ""
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(filepath.Join(f.Session, "tool-results", name))
	if err != nil {
		return ""
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxExpanded {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(file, MaxExpanded+1))
	if err != nil || len(b) > MaxExpanded || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return ""
	}
	return string(b)
}

// Read complete lines in reverse. Never acknowledge an incomplete trailing record.
func reverse(ctx context.Context, path string, visit func(record) bool) error {
	return reverseLog(ctx, path, false, visit)
}

func reverseLog(ctx context.Context, path string, requireComplete bool, visit func(record) bool) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	stat, err := file.Stat()
	if err != nil {
		return err
	}
	if !stat.Mode().IsRegular() {
		return errors.New("invalid transcript")
	}
	var tail []byte
	end := stat.Size()
	trailing := true
	for end > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := max(0, end-int64(max(256<<10, len(tail))))
		b := make([]byte, end-start+int64(len(tail)))
		if _, err := file.ReadAt(b[:end-start], start); err != nil {
			return err
		}
		copy(b[end-start:], tail)
		if trailing {
			if requireComplete && b[len(b)-1] != '\n' {
				return errors.New("incomplete transcript at upload boundary")
			}
			b = b[:bytes.LastIndexByte(b, '\n')+1]
		}
		trailing = len(b) == 0
		if len(tail) > MaxExpanded {
			return errors.New("oversized transcript record")
		}
		for len(b) > 0 {
			n := bytes.LastIndexByte(b[:len(b)-1], '\n')
			if n < 0 && start > 0 {
				break
			}
			line := b[n+1 : len(b)-1]
			if len(line) > MaxExpanded {
				return errors.New("oversized transcript record")
			}
			if len(bytes.TrimSpace(line)) > 0 {
				var r record
				if err := json.Unmarshal(line, &r); err != nil {
					return err
				}
				if !visit(r) {
					return nil
				}
			}
			b = b[:n+1]
		}
		tail = b
		end = start
	}
	return nil
}
func (r record) id() string {
	if r.Type == "response_item" {
		p := r.Payload
		if p.ID == "" && idPattern.MatchString(p.Call) {
			// Codex can omit the item ID. The call ID alone is shared
			// by the input and output and cannot distinguish their cursors.
			switch p.Type {
			case "function_call", "custom_tool_call", "function_call_output", "custom_tool_call_output":
				return p.Type + "-" + p.Call
			}
		}
		return p.ID
	}
	if r.Type == "user" || r.Type == "assistant" {
		return r.UUID
	}
	return ""
}
func (r record) role() string {
	if r.Summary {
		return "summary"
	}
	if r.Type == "response_item" {
		return r.Payload.Role
	}
	return r.Type
}

// LatestID establishes an exclusive cut even when the last message is
// filtered from uploads. Never fall back to sending the entire transcript.
func LatestID(ctx context.Context, path, session string) (string, error) {
	var id string
	err := reverseLog(ctx, path, true, func(r record) bool {
		if r.id() == "" {
			return true
		}
		if r.Session == "" || r.Session == session {
			id = r.id()
		}
		return false
	})
	if err != nil {
		return "", err
	}
	if id == "" || len(id) > 256 {
		return "", errors.New("session upload boundary unavailable")
	}
	return id, nil
}

// A host may flush older records after enable. The parent log also has an
// exclusive ID boundary, but a separate child log has no corresponding ID.
func (f File) eligible(r record, child bool) bool {
	if f.NotBefore.IsZero() {
		return true
	}
	if r.Time == "" {
		return !child
	}
	stamp, err := time.Parse(time.RFC3339Nano, r.Time)
	return err == nil && !stamp.Before(f.NotBefore)
}

func (f File) Read(ctx context.Context) (Delta, error) {
	d := Delta{Base: f.Cursor}
	var rows, prev []record
	found := false
	turns := 0
	mismatch := false
	boundary := f.Boundary == ""
	err := reverse(ctx, f.Path, func(r record) bool {
		id := r.id()
		if id == "" {
			return true
		}
		if id == f.Boundary {
			boundary = true
			return false
		}
		if r.Session != "" && r.Session != f.Session || r.Fork.Session != "" {
			mismatch = true
			return false
		}
		if !f.eligible(r, false) {
			return true
		}
		if id == f.Cursor {
			found = true
		}
		if !found {
			rows = append(rows, r)
			return true
		}
		if turns < 3 {
			prev = append(prev, r)
			if r.role() == "user" && hasSpeech(r) {
				turns++
			}
		}
		return turns < 3 || !boundary
	})
	if err != nil {
		return d, err
	}
	if mismatch || !boundary {
		return d, errors.New("fork boundary unavailable")
	}
	if len(rows) == 0 {
		return d, nil
	}
	slices.Reverse(prev)
	slices.Reverse(rows)
	calls := map[string]toolCall{}
	history := f
	history.Cwd = "" // Context never needs to reopen a published file.
	for _, r := range prev {
		for _, e := range history.events(r, calls) {
			if e.Kind == "user" || e.Kind == "assistant" {
				d.Context = append(d.Context, e)
			}
		}
	}
	children := map[string]bool{}
	for _, r := range rows {
		if err := ctx.Err(); err != nil {
			return d, err
		}
		events := f.events(r, calls)
		if len(events) == 0 {
			continue
		}
		d.Last = r.id()
		d.Events = append(d.Events, events...)
		if a := r.Result.Agent; idPattern.MatchString(a) && !children[a] {
			children[a] = true
			f.addChild(ctx, &d, a)
		}
	}
	f.localKeys(d.Events)
	return d, nil
}

// Only inspect repository markers. Never open a document named in tool input.
func (f File) localKeys(events []Event) {
	reads := map[string]string{}
	for i, e := range events {
		if e.Kind == "input" && e.Tool == "Read" {
			var in struct {
				Path string `json:"file_path"`
			}
			if json.Unmarshal([]byte(e.Text), &in) == nil && in.Path != "" {
				reads[e.Call] = in.Path
			}
		}
		if name := reads[e.Call]; e.Kind == "result" && name != "" {
			if !filepath.IsAbs(name) {
				name = filepath.Join(f.Cwd, name)
			}
			identity := e.Text
			for dir := filepath.Dir(name); filepath.IsAbs(dir) && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
				if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
					if rel, err := filepath.Rel(dir, name); err == nil {
						identity = filepath.Base(dir) + "/" + filepath.ToSlash(rel)
					}
					break
				}
			}
			events[i].SourceURL = fmt.Sprintf("kioku:local/%x", sha256.Sum256([]byte(identity)))
		}
	}
}

func hasSpeech(r record) bool {
	raw := r.Message.Content
	if r.Type == "response_item" {
		raw = r.Payload.Content
	}
	return text(raw) != ""
}
func (f File) addChild(ctx context.Context, d *Delta, a string) {
	path := filepath.Join(filepath.Dir(f.Path), f.Session, "subagents", "agent-"+a+".jsonl")
	if !f.artifact("subagents", filepath.Base(path)) {
		return
	}
	var rows []record
	if reverse(ctx, path, func(r record) bool {
		if r.id() != "" && f.eligible(r, true) {
			rows = append(rows, r)
		}
		return true
	}) != nil {
		return
	}
	slices.Reverse(rows)
	calls := map[string]toolCall{}
	for _, r := range rows {
		for _, e := range f.events(r, calls) {
			if slices.ContainsFunc(d.Events, func(other Event) bool { return other.ID == e.ID || other.Kind == "result" && other.Text == e.Text }) {
				continue
			}
			e.Agent = a
			d.Events = append(d.Events, e)
		}
	}
}
func (f File) events(r record, calls map[string]toolCall) []Event {
	var out []Event
	emit := func(k, s, name, call string) {
		// Compaction summaries may include speech before the boundary.
		if k == "summary" && f.Boundary != "" {
			return
		}
		if k == "user" && (strings.HasPrefix(s, "<environment_context>") || strings.HasPrefix(s, "# AGENTS.md instructions") || strings.HasPrefix(s, "<system-reminder>")) {
			return
		}
		s = clean(s, f.Wiki)
		if k == "input" {
			if calls == nil || call == "" {
				return
			}
			calls[call] = toolCall{allowed: s != "" && !sensitive.MatchString(name)}
			if !calls[call].allowed {
				return
			}
		}
		if k == "result" && (calls == nil || !calls[call].allowed) {
			return
		}
		if s != "" {
			out = append(out, Event{ID: r.id(), Time: r.Time, Kind: k, Text: s, Tool: name, Call: call})
		}
	}
	switch r.Type {
	case "response_item":
		p := r.Payload
		switch p.Type {
		case "message":
			if p.Role == "user" || p.Role == "assistant" {
				emit(p.Role, text(p.Content), "", "")
			}
		case "function_call", "custom_tool_call":
			raw := p.Arguments
			if len(raw) == 0 {
				raw = p.Input
			}
			name := p.Name
			if p.Namespace != "" {
				name = p.Namespace + "." + name
			}
			emit("input", text(raw), name, p.Call)
		case "web_search_call":
			// Native Web actions record a URL, not a copy of the page.
			var action struct{ Type, URL string }
			if p.Status != "completed" || json.Unmarshal(p.Action, &action) != nil ||
				action.Type != "open_page" && action.Type != "find_in_page" ||
				source.ValidateHTTPS(action.URL) != nil || clean(action.URL, f.Wiki) != action.URL {
				break
			}
			out = append(out, Event{ID: p.ID, Time: r.Time, Kind: "input", Tool: "web_search." + action.Type,
				Call: p.ID, Text: action.URL, SourceURL: action.URL})
		case "function_call_output", "custom_tool_call_output":
			if calls != nil {
				emit("result", text(p.Output), "", p.Call)
			}
		}
	case "user", "assistant":
		if len(r.Message.Content) == 0 {
			return nil
		}
		if r.Message.Content[0] == '"' {
			emit(r.role(), text(r.Message.Content), "", "")
			break
		}
		var parts []block
		if json.Unmarshal(r.Message.Content, &parts) != nil {
			return nil
		}
		// Record-level metadata cannot identify one of multiple results.
		results := 0
		for _, p := range parts {
			if p.Type == "tool_result" {
				results++
			}
		}
		for _, p := range parts {
			switch p.Type {
			case "text":
				emit(r.role(), p.Text, "", "")
			case "tool_use":
				emit("input", text(p.Input), p.Name, p.ID)
				if p.Name == "Artifact" && calls[p.ID].allowed {
					calls[p.ID] = artifactCall(p.Input)
				}
			case "tool_result":
				call := calls[p.Use]
				if !call.allowed {
					continue
				}
				if !call.publish {
					emit("result", f.external(text(p.Content)), "", p.Use)
					continue
				}
				var metadata toolMetadata
				if results == 1 {
					metadata = r.Result
				}
				if url := metadata.publishedURL(p.Content); !p.IsError && url != "" {
					body := url
					if metadata.Published == url {
						if html := f.publishedHTML(call.path, metadata.Path, r.Time); html != "" {
							body = html
						}
					}
					out = append(out, Event{ID: r.id(), Time: r.Time, Kind: "result", Call: p.Use, Text: body, SourceURL: url})
				}
			}
		}
	}
	return out
}
func Fork(ctx context.Context, path string) (string, string) {
	var parent, cut string
	err := reverse(ctx, path, func(r record) bool {
		if r.Fork.Session != "" && r.Fork.Message != "" {
			parent = r.Fork.Session
			cut = r.id()
			return false
		}
		if r.Type == "session_meta" && r.Payload.Parent != "" {
			parent = r.Payload.Parent
			return false
		}
		if cut == "" {
			cut = r.id()
		}
		return true
	})
	if err != nil || !idPattern.MatchString(parent) {
		return "", ""
	}
	return parent, cut
}
