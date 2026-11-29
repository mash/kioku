package l10n

import (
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
	ViewStyleElementFormat       = "style element: %s"
	ViewStyleAttributeFormat     = "style attribute on %s: %s"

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

var exactDiagnostics = map[string]string{
	InvalidJSON:             "error.invalid_json",
	TrailingJSON:            "error.trailing_json",
	InternalServerError:     "error.internal_server",
	ViewSettingsChanged:     "error.view_settings_changed",
	InvalidWikiLanguage:     "error.invalid_wiki_language",
	ProjectOwnerRequired:    "error.project_owner_required",
	LoginRequired:           "error.login_required",
	ProjectNotFound:         "error.project_not_found",
	ProjectDeleting:         "error.project_deleting",
	AgentDenied:             "error.agent_denied",
	OrganizationNotFound:    "error.organization_not_found",
	ProjectNameConflict:     "error.project_name_conflict",
	InvalidGeneration:       "error.invalid_generation",
	InvalidBudget:           "error.invalid_budget",
	GenerationQueueFull:     "error.generation_queue_full",
	GenerationRevoked:       "error.generation_revoked",
	GenerationChanged:       "error.generation_changed",
	GenerationLocaleMissing: "error.generation_locale_missing",
	InvalidOutput:           "error.invalid_output",
	ViewDeleted:             "error.view_deleted",
	ViewPreviousFailed:      "error.view_previous_failed",
	ViewWikiUnavailable:     "error.view_wiki_unavailable",
	ViewWikiUnpublished:     "error.view_wiki_unpublished",
	ViewBudgetInsufficient:  "error.view_budget_insufficient",
	ViewExecutionFailed:     "error.view_execution_failed",
	ViewBudgetReached:       "error.view_budget_reached",
	ViewOutputMissing:       "error.view_output_missing",
	ViewTimedOut:            "error.view_timed_out",
	AgentTimedOut:           "error.agent_timed_out",
	ManagedAgentsTimedOut:   "error.managed_agents_timed_out",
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

var viewFileFrames = []diagnosticFrame{
	newDiagnosticFrame("error.view_required_file", ViewRequiredFileFormat, "Path"),
	newDiagnosticFrame("error.view_utf8", ViewUTF8Format, "Path"),
	newDiagnosticFrame("error.view_json", ViewJSONFormat, "Path"),
	newDiagnosticFrame("error.view_name_too_long", ViewNameTooLong),
}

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

var viewStyleContexts = []diagnosticFrame{
	newDiagnosticFrame("error.view_style_element", strings.TrimSuffix(ViewStyleElementFormat, ": %s")),
	newDiagnosticFrame("error.view_style_attribute", strings.TrimSuffix(ViewStyleAttributeFormat, ": %s"), "Element"),
}

func matchDiagnosticFrames(frames []diagnosticFrame, raw string) (string, map[string]any) {
	for _, frame := range frames {
		if key, args := frame.match(raw); key != "" {
			return key, args
		}
	}
	return "", nil
}

// DiagnosticKey identifies known machine diagnostics without changing captured details.
// A blank key means the caller must display the original message.
func DiagnosticKey(raw string) (string, map[string]any) {
	if key := exactDiagnostics[raw]; key != "" {
		return key, nil
	}
	if key, args := invalidOutputFrame.match(raw); key != "" {
		return key, args
	}
	return viewDiagnosticKey(raw)
}

func viewDiagnosticKey(raw string) (string, map[string]any) {
	if key, args := matchDiagnosticFrames(viewFileFrames, raw); key != "" {
		return key, args
	}
	return matchDiagnosticFrames(viewRules, raw)
}

// Diagnostic renders a known diagnostic when the catalog supplies its translation.
func (c *Catalog) Diagnostic(lang, raw string) string {
	text, _ := c.LocalizedDiagnostic(lang, raw)
	return text
}

// LocalizedDiagnostic reports whether the text was rendered by the catalog.
func (c *Catalog) LocalizedDiagnostic(lang, raw string) (string, bool) {
	reason, detail, ok := strings.Cut(raw, " · "+InvalidOutput+": ")
	if ok && detail != "" && (reason == ViewExecutionFailed || reason == ViewBudgetReached || reason == ViewTimedOut) {
		args := map[string]any{"Reason": c.Diagnostic(lang, reason), "Detail": c.viewDiagnosticDetail(lang, detail)}
		if text, err := c.Render(lang, "error.with_invalid_output", args); err == nil {
			return text, true
		}
	}

	key, args := DiagnosticKey(raw)
	if key != "" {
		if key == "error.invalid_output_detail" {
			detail, _ := args["Detail"].(string)
			args["Detail"] = c.viewDiagnosticDetail(lang, detail)
		}
		if text, err := c.renderDiagnostic(lang, key, args); err == nil {
			return text, true
		}
		return raw, false
	}

	// Only a known View validation rule can be nested inside a file or style diagnostic.
	if text, ok := c.renderViewRule(lang, raw); ok {
		return text, true
	}
	return raw, false
}

func (c *Catalog) viewDiagnosticDetail(lang, raw string) string {
	if key, args := viewDiagnosticKey(raw); key != "" {
		if text, err := c.renderDiagnostic(lang, key, args); err == nil {
			return text
		}
	}
	if text, ok := c.renderViewRule(lang, raw); ok {
		return text
	}
	return raw
}

func (c *Catalog) renderViewRule(lang, raw string) (string, bool) {
	path, rule, wrapped := strings.Cut(raw, ": ")
	if !wrapped || path == "" {
		return "", false
	}
	key, args := matchDiagnosticFrames(viewRules, rule)
	if key == "" {
		if context, inner, ok := strings.Cut(rule, ": "); ok {
			rule = inner
			key, args = matchDiagnosticFrames(viewRules, rule)
			if key != "" {
				if text, ok := c.renderViewContext(lang, context, key, args); ok {
					return c.renderViewFileDetail(lang, path, text)
				}
			}
		}
		return "", false
	}
	if text, ok := c.renderViewContext(lang, path, key, args); ok {
		return text, true
	}
	if text, err := c.renderDiagnostic(lang, key, args); err == nil {
		return c.renderViewFileDetail(lang, path, text)
	}
	return "", false
}

func (c *Catalog) renderViewContext(lang, context, key string, args map[string]any) (string, bool) {
	contextKey, contextArgs := matchDiagnosticFrames(viewStyleContexts, context)
	if contextKey == "" {
		return "", false
	}
	text, err := c.renderDiagnostic(lang, key, args)
	if err != nil {
		return "", false
	}
	contextArgs["Detail"] = text
	text, err = c.Render(lang, contextKey, contextArgs)
	return text, err == nil
}

func (c *Catalog) renderDiagnostic(lang, key string, args map[string]any) (string, error) {
	if args["Element"] == ViewNameTooLong {
		args["Element"] = c.TextOr(lang, "error.view_name_too_long", ViewNameTooLong)
	}
	return c.Render(lang, key, args)
}

func (c *Catalog) renderViewFileDetail(lang, path, detail string) (string, bool) {
	text, err := c.Render(lang, "error.view_file_detail", map[string]any{"Path": path, "Detail": detail})
	return text, err == nil
}
