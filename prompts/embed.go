// Package prompts loads and validates server prompt templates.
// The CLI embeds the hook fragments it appends to the plugin's own prompts.
package prompts

import (
	"embed"
	"slices"
	"strings"
)

//go:embed wiki-agent.system.md wiki-agent.user.md wiki-agent.default-prompt.md mcp-server.yaml view-agent.system.md
//go:embed view-agent.language.md wiki-agent.language.md wiki-agent.rewrite.md
//go:embed project-map.md kanban.md
//go:embed hook-pull-pending.txt hook-pull-resume.txt hook-select.txt hook-entry-truncated.txt hook-missing-entry.txt
//go:embed hook-pull-failed.txt hook-pull-not-run.txt hook-pull-not-run-status.txt hook-pull-pending-status.txt hook-first-pull.txt
//go:embed hook-pull-failed-status.txt hook-pull-succeeded-status.txt hook-keep-selection.txt hook-cwd-hint.txt hook-trigger-hint.txt hook-pull-running-entry.txt
//go:embed hook-no-description.txt hook-project-hint.txt hook-project-trigger-words.txt hook-project-list-truncated.txt hook-session-context.txt
//go:embed capture-row.txt capture-fetch.txt capture-put.txt capture-result.txt
var defaults embed.FS

// OutputRules is checked against the default system prompt.
//
//go:embed output-rules.txt
var OutputRules string

// DefaultWikiPrompt returns the embedded instructions for organizing a wiki.
func DefaultWikiPrompt() string {
	body, _ := defaults.ReadFile(DefaultPromptFile)
	return string(body)
}

func ViewLanguage(language string) string {
	return "\n\n" + renderLanguage(viewLanguage, language)
}

func WikiJobSuffix(language string, rewrite bool) string {
	suffix := "\n\n" + renderLanguage(wikiLanguage, language)
	if rewrite {
		suffix += "\n\n" + WikiRewrite
	}
	return suffix
}

func renderLanguage(prompt, language string) string {
	return Render(prompt, map[string]string{"language": language})
}

// Render replaces named placeholders in text without expanding the values.
func Render(text string, vars map[string]string) string {
	keys := make([]string, 0, len(vars))
	for key := range vars {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	pairs := make([]string, 0, len(vars)*2)
	for _, key := range keys {
		pairs = append(pairs, "{{"+key+"}}", vars[key])
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

var (
	ViewSystem        = embeddedPrompt("view-agent.system.md")
	viewLanguage      = embeddedPrompt("view-agent.language.md")
	wikiLanguage      = embeddedPrompt("wiki-agent.language.md")
	WikiRewrite       = embeddedPrompt("wiki-agent.rewrite.md")
	ProjectMapRequest = embeddedPrompt("project-map.md")
	KanbanRequest     = embeddedPrompt("kanban.md")
	HookPullPending   = embeddedPrompt("hook-pull-pending.txt")
	HookPullResume    = embeddedPrompt("hook-pull-resume.txt")

	HookSelect              = embeddedPrompt("hook-select.txt")
	HookEntryTruncated      = "\n" + embeddedPrompt("hook-entry-truncated.txt")
	HookMissingEntry        = embeddedPrompt("hook-missing-entry.txt")
	HookPullFailed          = embeddedPrompt("hook-pull-failed.txt")
	HookPullNotRun          = embeddedPrompt("hook-pull-not-run.txt")
	HookPullNotRunStatus    = embeddedPrompt("hook-pull-not-run-status.txt")
	HookPullPendingStatus   = embeddedPrompt("hook-pull-pending-status.txt")
	HookFirstPull           = embeddedPrompt("hook-first-pull.txt")
	HookPullFailedStatus    = embeddedPrompt("hook-pull-failed-status.txt")
	HookPullSucceededStatus = embeddedPrompt("hook-pull-succeeded-status.txt")
	HookKeepSelection       = embeddedPrompt("hook-keep-selection.txt")
	HookCWDHint             = embeddedPrompt("hook-cwd-hint.txt")
	HookTriggerHint         = embeddedPrompt("hook-trigger-hint.txt")
	HookPullRunningEntry    = embeddedPrompt("hook-pull-running-entry.txt")

	HookNoDescription        = embeddedPrompt("hook-no-description.txt")
	HookProjectHint          = embeddedPrompt("hook-project-hint.txt")
	HookProjectTriggerWords  = embeddedPrompt("hook-project-trigger-words.txt")
	HookProjectListTruncated = embeddedPrompt("hook-project-list-truncated.txt")
	HookSessionContext       = embeddedPrompt("hook-session-context.txt")

	CaptureRow    = embeddedPrompt("capture-row.txt")
	CaptureFetch  = embeddedPrompt("capture-fetch.txt")
	CapturePut    = embeddedPrompt("capture-put.txt")
	CaptureResult = embeddedPrompt("capture-result.txt")
)

func embeddedPrompt(name string) string {
	body, err := defaults.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return strings.TrimSpace(string(body))
}

// CaptureRun instructs the background capture session.
//
//go:embed capture-run.txt
var CaptureRun string
