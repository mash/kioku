package cli

import (
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mash/kioku/prompts"
)

const contextLimit = 10000

func kiokuCommand(exe, server string) string {
	exe = shellQuote(exe)
	if server != "" && server != defaultServer {
		exe += " --server " + shellQuote(server)
	}
	return exe
}

func shellQuote(value string) string {
	if strings.ContainsAny(value, " \t\r\n'\"\\$`;&|<>()*?[]{}!#~") {
		value = "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
	}
	return value
}

func templateVars(exe, server, ns, p string) map[string]string {
	return map[string]string{"kioku": kiokuCommand(exe, server), "kioku_default": kiokuCommand(exe, defaultServer), "p_arg": shellQuote(p), "server": server, "namespace": ns, "p": p, "wiki": filepath.Join(p, "wiki") + string(filepath.Separator)}
}

func projectKey(p projectEntry) string { return p.Server + "\x00" + p.Namespace }

type projectHint struct {
	text    string
	trigger bool
}

func renderProjectList(kioku string, ps []projectEntry, hints map[string][]projectHint, limit int) string {
	var lines []string
	for _, matched := range []bool{true, false} {
		for _, p := range ps {
			hs := hints[projectKey(p)]
			triggerHit := false
			for _, hint := range hs {
				triggerHit = triggerHit || hint.trigger
			}
			if triggerHit != matched {
				continue
			}
			description := strings.NewReplacer("\r", " ", "\n", " ").Replace(p.Description)
			if p.General {
				description = "General"
			} else if description == "" {
				description = prompts.HookNoDescription
			}
			line := "- " + p.Namespace
			if p.Server != "" && p.Server != defaultServer {
				line += " [server: " + p.Server + "]"
			}
			line += ": " + description
			for _, hint := range hs {
				line += " " + prompts.Render(prompts.HookProjectHint, map[string]string{"hint": hint.text})
			}
			if hints == nil && len(p.Triggers) > 0 {
				line += " " + prompts.Render(prompts.HookProjectTriggerWords, map[string]string{"words": strings.Join(p.Triggers, ", ")})
			}
			lines = append(lines, line)
		}
	}
	result := strings.Join(lines, "\n")
	if limit <= 0 || utf8.RuneCountInString(result) <= limit {
		return result
	}
	for n := len(lines) - 1; n >= 0; n-- {
		tail := prompts.Render(prompts.HookProjectListTruncated, map[string]string{"count": strconv.Itoa(len(lines) - n), "kioku": kioku})
		result = strings.Join(append(append([]string{}, lines[:n]...), tail), "\n")
		if utf8.RuneCountInString(result) <= limit {
			return result
		}
	}
	return ""
}
