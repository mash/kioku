package runners

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mash/kioku/prompts"
)

func TestManagedConfigRequiresCompleteSettings(t *testing.T) {
	for mask := 1; mask < 7; mask++ {
		c := Config{}
		if mask&1 != 0 {
			c.MAAgentID = "agent"
		}
		if mask&2 != 0 {
			c.MAEnvironmentID = "env"
		}
		if mask&4 != 0 {
			c.AnthropicAPIKey = "key"
		}
		if _, err := Load(c, nil); err == nil {
			t.Fatal(mask)
		}
	}
}

func TestPromptValidationForSelectedRunner(t *testing.T) {
	sample := loadPrompts(t, map[string]string{prompts.SystemFile: "a"})
	overhead := utf8.RuneCountInString(sample.FileSystem()) - 1
	longestLabel := strings.Repeat("x", 255) + " (" + strings.Repeat("é", 256) + ")"
	jobOverhead := utf8.RuneCountInString("\n\n" + prompts.WikiLanguage(longestLabel) + "\n\n" + prompts.WikiRewrite)
	limit := 100_000 - jobOverhead
	for _, count := range []int{limit, limit + 1, 99_990} {
		rendered := loadPrompts(t, map[string]string{prompts.SystemFile: strings.Repeat("あ", count-overhead)})
		for _, kind := range []string{"", "claudemanaged", "exec"} {
			c := execConfig(t)
			c.Type, c.Prompts = kind, rendered
			c.MAAgentID, c.MAEnvironmentID, c.AnthropicAPIKey = "agent", "env", "key"
			c.BaseURL = "https://kioku.test"
			set, err := Load(c, nil)
			want := ""
			if kind == "exec" {
				want = "prompts: wiki-agent.system.md: missing model (line 1)"
			}
			if (kind == "" || kind == "claudemanaged") && count > limit {
				want = "prompts: wiki-agent.system.md: too long (line 1)"
			}
			if want != "" {
				if err == nil || err.Error() != want {
					t.Fatalf("%s at %d: want %q, got %v", kind, count, want, err)
				}
			} else {
				if err != nil {
					t.Fatal(kind, count, err)
				}
				if err := set.Close(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestExecModelOptionsWarnOnce(t *testing.T) {
	for _, fields := range []string{"", ", effort: high", ", speed: fast", ", inference_geo: us", ", effort: high, speed: fast, inference_geo: us"} {
		t.Run(fields, func(t *testing.T) {
			c := execConfig(t)
			c.Prompts = loadPrompts(t, map[string]string{prompts.SystemFile: "---\nmodel: {id: private-secret" + fields + "}\n---\nprivate-secret"})
			var log bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
			defer slog.SetDefault(old)
			set, err := Load(c, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = set.Close(t.Context()) }()
			want := 0
			if fields != "" {
				want = 1
			}
			if strings.Count(log.String(), "level=WARN") != want || strings.Contains(log.String(), "private-secret") {
				t.Fatal(log.String())
			}
		})
	}
}

func TestPromptLimitCountsWikiInstructionsParagraph(t *testing.T) {
	sample := loadPrompts(t, map[string]string{prompts.SystemFile: "a"})
	paragraphRunes := utf8.RuneCountInString("\n\n" + prompts.WikiInstructionsParagraph)
	oldOverhead := utf8.RuneCountInString(sample.FileSystem()) - 1 - paragraphRunes
	rendered := loadPrompts(t, map[string]string{
		prompts.SystemFile: strings.Repeat("あ", 100000-oldOverhead-paragraphRunes/2),
	})
	count := utf8.RuneCountInString(rendered.FileSystem())
	if count <= 100000 || count-paragraphRunes > 100000 {
		t.Fatalf("fixture must cross limit only with paragraph: %d", count)
	}
	c := execConfig(t)
	c.Type, c.Prompts = "claudemanaged", rendered
	c.MAAgentID, c.MAEnvironmentID, c.AnthropicAPIKey = "agent", "env", "key"
	c.BaseURL = "https://kioku.test"
	set, err := Load(c, nil)
	if err == nil {
		_ = set.Close(t.Context())
		t.Fatal("expected startup failure")
	}
	if want := "prompts: wiki-agent.system.md: too long (line 1)"; err.Error() != want {
		t.Fatalf("want %q, got %v", want, err)
	}
}
