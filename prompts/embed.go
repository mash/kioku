// Package prompts loads and validates server prompt templates.
// The CLI embeds the hook fragments it appends to the plugin's own prompts.
package prompts

import (
	"embed"
	"strings"
)

//go:embed wiki-agent.system.md wiki-agent.user.md wiki-agent.default-prompt.md mcp-server.yaml view-agent.system.md
//go:embed view-agent.language.md wiki-agent.language.md wiki-agent.rewrite.md hook-pull-pending.txt hook-pull-resume.txt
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

func ViewSystem() string {
	return viewSystem
}

func ViewLanguage(language string) string {
	return strings.ReplaceAll(viewLanguage, "{{language}}", language)
}

func WikiLanguage(language string) string {
	return strings.ReplaceAll(wikiLanguage, "{{language}}", language)
}

func WikiRewrite() string {
	return wikiRewrite
}

var (
	viewSystem      = embeddedPrompt("view-agent.system.md")
	viewLanguage    = embeddedPrompt("view-agent.language.md")
	wikiLanguage    = embeddedPrompt("wiki-agent.language.md")
	wikiRewrite     = embeddedPrompt("wiki-agent.rewrite.md")
	HookPullPending = embeddedPrompt("hook-pull-pending.txt")
	HookPullResume  = embeddedPrompt("hook-pull-resume.txt")
)

func embeddedPrompt(name string) string {
	body, _ := defaults.ReadFile(name)
	return strings.TrimSpace(string(body))
}

// CaptureRun instructs the background capture session.
//
//go:embed capture-run.txt
var CaptureRun string
