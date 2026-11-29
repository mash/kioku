package l10n

import (
	"iter"
	"regexp"
	"strings"
)

// These strings are the English machine diagnostics. Translate them only at display time.
const (
	InvalidJSON             = "invalid JSON or request exceeds 16 MiB"
	TrailingJSON            = "unexpected trailing JSON"
	InternalServerError     = "internal server error"
	ViewSettingsChanged     = "View settings changed while you were editing"
	InvalidWikiLanguage     = "invalid wiki_language: expected a BCP 47 language tag"
	ProjectOwnerRequired    = "project owner permission required"
	LoginRequired           = "login required"
	ProjectNotFound         = "project not found"
	ProjectDeleting         = "project deletion is in progress"
	AgentDenied             = "agent credential does not permit this operation"
	OrganizationNotFound    = "organization not found or owner permission required"
	ProjectNameConflict     = "project name is already in use in this organization"
	InvalidGeneration       = "invalid generation request"
	InvalidBudget           = "budget is outside the allowed range"
	GenerationQueueFull     = "project generation queue is full"
	GenerationRevoked       = "generation authorization was revoked"
	GenerationChanged       = "Wiki or generation job changed"
	GenerationLocaleMissing = "generation stopped because its language was not recorded"
	SystemPromptTooLong     = "system prompt exceeds the character limit"

	InvalidOutput          = "invalid output"
	ViewArchiveInvalid     = "invalid View archive"
	ViewOutputTooLarge     = "View output exceeds the limit"
	ViewFileInvalid        = "invalid View file name or format"
	ViewHTMLInvalid        = "disallowed HTML element or attribute"
	ViewReferenceInvalid   = "View references must point to a bundled file or the Wiki"
	ViewCSSInvalid         = "disallowed CSS"
	ViewRequiredFileFormat = "%s: required file is empty or missing"
	ViewUTF8Format         = "%s: UTF-8 is required"
	ViewJSONFormat         = "%s: valid JSON is required"

	ViewNameTooLong              = "(name is too long)"
	ViewElementFormat            = ViewHTMLInvalid + " (element %s)"
	ViewDuplicateAttributeFormat = ViewHTMLInvalid + " (duplicate attribute %s on element %s)"
	ViewAttributeFormat          = ViewHTMLInvalid + " (attribute %s on element %s)"
	ViewNamespaceFormat          = ViewHTMLInvalid + " (namespace of element %s)"
	ViewMetaInvalid              = ViewHTMLInvalid + " (meta charset or name)"
	ViewImageSourceInvalid       = ViewReferenceInvalid + " (img src)"
	ViewStylesheetInvalid        = ViewReferenceInvalid + " (link rel or href)"
	ViewAnchorInvalid            = ViewReferenceInvalid + " (a href)"
	ViewCSSURLInvalid            = ViewReferenceInvalid + " (CSS url())"
	ViewCSSRuleFormat            = ViewCSSInvalid + " (rule %s)"
	ViewCSSFunctionFormat        = ViewCSSInvalid + " (function %s)"
	ViewStyleElementPrefix       = "style element"
	ViewStyleAttributePrefix     = "style attribute on %s"
	ViewStyleElementFormat       = ViewStyleElementPrefix + ": %s"
	ViewStyleAttributeFormat     = ViewStyleAttributePrefix + ": %s"

	ViewDeleted            = "View was deleted"
	ViewPreviousFailed     = "a previous View failed"
	ViewWikiUnavailable    = "Wiki has not been generated"
	ViewWikiUnpublished    = "Wiki publication did not complete"
	ViewBudgetInsufficient = "not enough remaining generation budget"
	ViewExecutionFailed    = "generation stopped after a View execution error"
	ViewBudgetReached      = "View generation reached its budget limit"
	ViewOutputMissing      = "View output was not submitted"
	ViewTimedOut           = "View generation timed out"
	AgentTimedOut          = "agent job timed out"
	ManagedAgentsTimedOut  = "managed agents unavailable; job timed out"
)

var exactDiagnostics = map[string]struct {
	key  string
	form bool
}{
	InvalidJSON:          {"error.invalid_json", true},
	TrailingJSON:         {"error.trailing_json", true},
	InternalServerError:  {"error.internal_server", true},
	ViewSettingsChanged:  {"error.view_settings_changed", true},
	InvalidWikiLanguage:  {"error.invalid_wiki_language", true},
	ProjectOwnerRequired: {"error.project_owner_required", true},
	ProjectNotFound:      {"error.project_not_found", true},

	LoginRequired:           {"error.login_required", false},
	ProjectDeleting:         {"error.project_deleting", false},
	AgentDenied:             {"error.agent_denied", false},
	OrganizationNotFound:    {"error.organization_not_found", false},
	ProjectNameConflict:     {"error.project_name_conflict", false},
	InvalidGeneration:       {"error.invalid_generation", false},
	InvalidBudget:           {"error.invalid_budget", false},
	GenerationQueueFull:     {"error.generation_queue_full", false},
	GenerationRevoked:       {"error.generation_revoked", false},
	GenerationChanged:       {"error.generation_changed", false},
	GenerationLocaleMissing: {"error.generation_locale_missing", false},
	SystemPromptTooLong:     {"error.system_prompt_too_long", false},
	InvalidOutput:           {"error.invalid_output", false},
	ViewDeleted:             {"error.view_deleted", false},
	ViewPreviousFailed:      {"error.view_previous_failed", false},
	ViewWikiUnavailable:     {"error.view_wiki_unavailable", false},
	ViewWikiUnpublished:     {"error.view_wiki_unpublished", false},
	ViewBudgetInsufficient:  {"error.view_budget_insufficient", false},
	ViewExecutionFailed:     {"error.view_execution_failed", false},
	ViewBudgetReached:       {"error.view_budget_reached", false},
	ViewOutputMissing:       {"error.view_output_missing", false},
	ViewTimedOut:            {"error.view_timed_out", false},
	AgentTimedOut:           {"error.agent_timed_out", false},
	ManagedAgentsTimedOut:   {"error.managed_agents_timed_out", false},
}

// FormDiagnostics yields the standard diagnostic strings used by Web forms.
func FormDiagnostics() iter.Seq[string] {
	return func(yield func(string) bool) {
		for raw, entry := range exactDiagnostics {
			if entry.form && !yield(raw) {
				return
			}
		}
	}
}

type diagnosticFrame struct {
	key string
	re  *regexp.Regexp
}

func newDiagnosticFrame(key, format string, arguments ...string) diagnosticFrame {
	pieces := strings.Split(format, "%s")
	var pattern strings.Builder
	pattern.WriteString("\\A")
	for i, piece := range pieces {
		if i > 0 {
			pattern.WriteString("(?P<" + arguments[i-1] + ">(?s:.+))")
		}
		pattern.WriteString(regexp.QuoteMeta(piece))
	}
	pattern.WriteString("\\z")
	return diagnosticFrame{key: key, re: regexp.MustCompile(pattern.String())}
}

func (f diagnosticFrame) match(raw string) (string, map[string]any) {
	matches := f.re.FindStringSubmatch(raw)
	if matches == nil {
		return "", nil
	}
	names := f.re.SubexpNames()
	args := make(map[string]any, len(names)-1)
	for i := 1; i < len(matches); i++ {
		args[names[i]] = matches[i]
	}
	return f.key, args
}

var invalidOutputFrame = newDiagnosticFrame("error.invalid_output_detail", InvalidOutput+": %s", "Detail")

var viewRules = []diagnosticFrame{
	newDiagnosticFrame("error.view_archive_invalid", ViewArchiveInvalid),
	newDiagnosticFrame("error.view_output_too_large", ViewOutputTooLarge),
	newDiagnosticFrame("error.view_file_invalid", ViewFileInvalid),
	newDiagnosticFrame("error.view_html_invalid", ViewHTMLInvalid),
	newDiagnosticFrame("error.view_reference_invalid", ViewReferenceInvalid),
	newDiagnosticFrame("error.view_css_invalid", ViewCSSInvalid),
	newDiagnosticFrame("error.view_element", ViewElementFormat, "Element"),
	newDiagnosticFrame("error.view_duplicate_attribute", ViewDuplicateAttributeFormat, "Attribute", "Element"),
	newDiagnosticFrame("error.view_attribute", ViewAttributeFormat, "Attribute", "Element"),
	newDiagnosticFrame("error.view_namespace", ViewNamespaceFormat, "Element"),
	newDiagnosticFrame("error.view_meta_invalid", ViewMetaInvalid),
	newDiagnosticFrame("error.view_image_source_invalid", ViewImageSourceInvalid),
	newDiagnosticFrame("error.view_stylesheet_invalid", ViewStylesheetInvalid),
	newDiagnosticFrame("error.view_anchor_invalid", ViewAnchorInvalid),
	newDiagnosticFrame("error.view_css_url_invalid", ViewCSSURLInvalid),
	newDiagnosticFrame("error.view_css_rule", ViewCSSRuleFormat, "Rule"),
	newDiagnosticFrame("error.view_css_function", ViewCSSFunctionFormat, "Function"),
}

var viewDiagnostics = append([]diagnosticFrame{
	newDiagnosticFrame("error.view_required_file", ViewRequiredFileFormat, "Path"),
	newDiagnosticFrame("error.view_utf8", ViewUTF8Format, "Path"),
	newDiagnosticFrame("error.view_json", ViewJSONFormat, "Path"),
	newDiagnosticFrame("error.view_name_too_long", ViewNameTooLong),
}, viewRules...)

var viewStyleContexts = []diagnosticFrame{
	newDiagnosticFrame("error.view_style_element", ViewStyleElementPrefix),
	newDiagnosticFrame("error.view_style_attribute", ViewStyleAttributePrefix, "Element"),
}

func matchDiagnosticFrames(frames []diagnosticFrame, raw string) (string, map[string]any) {
	for _, frame := range frames {
		if key, args := frame.match(raw); key != "" {
			return key, args
		}
	}
	return "", nil
}

// Diagnostic renders a known diagnostic or returns the original text.
func (c *Catalog) Diagnostic(lang, raw string) string {
	text, _ := c.LocalizedDiagnostic(lang, raw)
	return text
}

// LocalizedDiagnostic reports whether the text was rendered by the catalog.
func (c *Catalog) LocalizedDiagnostic(lang, raw string) (string, bool) {
	reason, detail, ok := strings.Cut(raw, " · "+InvalidOutput+": ")
	if ok && detail != "" && (reason == ViewExecutionFailed || reason == ViewBudgetReached || reason == ViewTimedOut) {
		reason = c.renderDiagnostic(lang, exactDiagnostics[reason].key, nil)
		detail, _ = c.viewDiagnosticDetail(lang, detail)
		args := map[string]any{"Reason": reason, "Detail": detail}
		return c.MustRender(lang, "error.with_invalid_output", args), true
	}

	if key := exactDiagnostics[raw].key; key != "" {
		return c.renderDiagnostic(lang, key, nil), true
	}
	if key, args := invalidOutputFrame.match(raw); key != "" {
		detail, _ := c.viewDiagnosticDetail(lang, args["Detail"].(string))
		args["Detail"] = detail
		return c.renderDiagnostic(lang, key, args), true
	}
	return c.viewDiagnosticDetail(lang, raw)
}

func (c *Catalog) viewDiagnosticDetail(lang, raw string) (string, bool) {
	if key, args := matchDiagnosticFrames(viewDiagnostics, raw); key != "" {
		return c.renderDiagnostic(lang, key, args), true
	}
	// Only a known View validation rule can be nested inside a file or style diagnostic.
	if text, ok := c.renderViewRule(lang, raw); ok {
		return text, true
	}
	return raw, false
}

func (c *Catalog) renderViewRule(lang, raw string) (string, bool) {
	path, rule, wrapped := strings.Cut(raw, ": ")
	if !wrapped || path == "" {
		return "", false
	}
	key, args := matchDiagnosticFrames(viewRules, rule)
	if key == "" {
		if context, inner, ok := strings.Cut(rule, ": "); ok {
			key, args = matchDiagnosticFrames(viewRules, inner)
			if key != "" {
				if text, ok := c.renderViewContext(lang, context, key, args); ok {
					return c.renderViewFileDetail(lang, path, text), true
				}
			}
		}
		return "", false
	}
	if text, ok := c.renderViewContext(lang, path, key, args); ok {
		return text, true
	}
	return c.renderViewFileDetail(lang, path, c.renderDiagnostic(lang, key, args)), true
}

func (c *Catalog) renderViewContext(lang, context, key string, args map[string]any) (string, bool) {
	contextKey, contextArgs := matchDiagnosticFrames(viewStyleContexts, context)
	if contextKey == "" {
		return "", false
	}
	contextArgs["Detail"] = c.renderDiagnostic(lang, key, args)
	return c.MustRender(lang, contextKey, contextArgs), true
}

func (c *Catalog) renderDiagnostic(lang, key string, args map[string]any) string {
	for _, name := range []string{"Element", "Attribute", "Rule", "Function"} {
		if args[name] == ViewNameTooLong {
			args[name] = c.MustRender(lang, "error.view_name_too_long", nil)
		}
	}
	return c.MustRender(lang, key, args)
}

func (c *Catalog) renderViewFileDetail(lang, path, detail string) string {
	return c.MustRender(lang, "error.view_file_detail", map[string]any{"Path": path, "Detail": detail})
}
