package source

import (
	"errors"
	"strings"
	"testing"
)

func TestFrontmatterRejectsTrailingYAML(t *testing.T) {
	input := "---\nsource_url: kioku:local\nupdated_at: 2026-11-28T00:00:00Z\n...\ntitle: Keep me\n---\nBody\n"
	if content, err := Frontmatter(input); err == nil {
		t.Fatalf("accepted and discarded frontmatter after YAML end marker: %v", content)
	}
}

func TestFileProvenance(t *testing.T) {
	const updated = "2026-11-07T18:00:00+09:00"
	valid := "---\nsource_url: https://example.com/doc\nupdated_at: " + updated + "\n---\nEvidence"
	for _, tc := range []struct {
		name, content, errorKey string
	}{
		{"frontmatter", valid, ""},
		{"tagged scalar", strings.ReplaceAll(valid, updated, `!custom "`+updated+`"`), ""},
		{"quoted", strings.ReplaceAll(valid, updated, `"`+updated+`"`), ""},
		{"crlf", strings.ReplaceAll(valid, "\n", "\r\n"), ""},
		{"utc", strings.ReplaceAll(valid, updated, "2026-11-07T09:00:00Z"), ""},
		{"lowercase utc", strings.ReplaceAll(valid, updated, "2026-11-07t09:00:00z"), ""},
		{"lowercase offset", strings.ReplaceAll(valid, updated, "2026-11-07t18:00:00+09:00"), ""},
		{"maximum offset", strings.ReplaceAll(valid, updated, "2026-11-07T18:00:00+23:59"), ""},
		{"negative offset", strings.ReplaceAll(valid, updated, "2026-11-07T03:30:00-05:30"), ""},
		{"fraction", strings.ReplaceAll(valid, updated, "2026-11-07T18:00:00.123+09:00"), ""},
		{"zero time", strings.ReplaceAll(valid, updated, "0001-01-01T00:00:00Z"), ""},
		{"closing at eof", strings.TrimSuffix(valid, "\nEvidence"), ""},
		{"crlf closing at eof", strings.ReplaceAll(strings.TrimSuffix(valid, "\nEvidence"), "\n", "\r\n"), ""},
		{"bare cr closing at eof", strings.TrimSuffix(valid, "\nEvidence") + "\r", "frontmatter"},
		{"body is not yaml", valid + "\n[invalid yaml", ""},
		{"missing frontmatter", "Evidence", "frontmatter"},
		{"not at top", "Evidence\n" + valid, "frontmatter"},
		{"leading blank line", "\n" + valid, "frontmatter"},
		{"bom", "\ufeff" + valid, "frontmatter"},
		{"empty frontmatter before provenance", "---\n" + valid, "source_url"},
		{"unclosed", strings.TrimSuffix(valid, "---\nEvidence"), "frontmatter"},
		{"missing source_url", strings.ReplaceAll(valid, "source_url: https://example.com/doc\n", ""), "source_url"},
		{"empty source_url", strings.ReplaceAll(valid, "https://example.com/doc", `""`), "source_url"},
		{"null source_url", strings.ReplaceAll(valid, "https://example.com/doc", "null"), "source_url"},
		{"boolean source_url", strings.ReplaceAll(valid, "https://example.com/doc", "true"), "source_url"},
		{"timestamp source_url", strings.ReplaceAll(valid, "https://example.com/doc", updated), "source_url"},
		{"relative", strings.ReplaceAll(valid, "https://example.com/doc", "/doc"), "source_url"},
		{"credentials", strings.ReplaceAll(valid, "https://example.com/doc", "https://user:pass@example.com/doc"), "source_url"},
		{"http", strings.ReplaceAll(valid, "https:", "http:"), "source_url"},
		{"missing updated_at", strings.ReplaceAll(valid, "updated_at: "+updated+"\n", ""), "updated_at"},
		{"empty updated_at", strings.ReplaceAll(valid, updated, `""`), "updated_at"},
		{"null updated_at", strings.ReplaceAll(valid, updated, "null"), "updated_at"},
		{"invalid updated_at", strings.ReplaceAll(valid, updated, "yesterday"), "updated_at"},
		{"offset required", strings.ReplaceAll(valid, updated, "2026-11-07T18:00:00"), "updated_at"},
		{"date only", strings.ReplaceAll(valid, updated, "2026-11-07"), "updated_at"},
		{"invalid calendar date", strings.ReplaceAll(valid, updated, "2026-02-30T18:00:00+09:00"), "updated_at"},
		{"single digit hour", strings.ReplaceAll(valid, updated, "2026-11-07T8:00:00+09:00"), "updated_at"},
		{"comma fraction", strings.ReplaceAll(valid, updated, "2026-11-07T18:00:00,123+09:00"), "updated_at"},
		{"offset hour overflow", strings.ReplaceAll(valid, updated, "2026-11-07T18:00:00+24:00"), "updated_at"},
		{"offset minute overflow", strings.ReplaceAll(valid, updated, "2026-11-07T18:00:00+09:60"), "updated_at"},
		{"boolean updated_at", strings.ReplaceAll(valid, updated, "true"), "updated_at"},
		{"mapping updated_at", strings.ReplaceAll(valid, updated, "{value: now}"), "updated_at"},
		{"injected updated_at", strings.ReplaceAll(valid, updated, `"2026-11-07T18:00:00+09:00\nremove: true"`), "updated_at"},
		{"numeric updated_at", strings.ReplaceAll(valid, updated, "123"), "updated_at"},
		{"list updated_at", strings.ReplaceAll(valid, updated, "["+updated+"]"), "updated_at"},
		{"duplicate updated_at", strings.ReplaceAll(valid, "updated_at: ", "updated_at: "+updated+"\nupdated_at: "), "frontmatter"},
		{"duplicate source_url", strings.ReplaceAll(valid, "source_url: ", "source_url: https://example.com/other\nsource_url: "), "frontmatter"},
		{"sequence frontmatter", "---\n- source_url: https://example.com/doc\n---\nEvidence", "frontmatter"},
		{"duplicate other key", strings.ReplaceAll(valid, "source_url:", "title: first\ntitle: second\nsource_url:"), "frontmatter"},
		{"invalid yaml", "---\nsource_url: [\n---\nEvidence", "frontmatter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fm, err := Frontmatter(tc.content)
			var key string
			if err == nil {
				key, err = FrontmatterSourceURL(fm)
			}
			if err == nil && ValidateSourceURL(key) != nil {
				err = errors.New("source_url")
			}
			if err == nil {
				value := frontmatterValue(fm, "updated_at")
				if value == nil {
					err = errors.New("updated_at")
				} else {
					_, err = Timestamp(value.Value)
				}
			}
			if tc.errorKey != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errorKey) {
					t.Fatalf("error = %v, want key %s", err, tc.errorKey)
				}
				return
			}
			if err != nil || key != "https://example.com/doc" {
				t.Fatalf("document = %+v, error = %v", key, err)
			}
		})
	}
}

func TestSourceIdentity(t *testing.T) {
	for _, key := range []string{"https://127.0.0.1:8443/private", "kioku:local/" + strings.Repeat("a", 64)} {
		if err := ValidateSourceURL(key); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"kioku:local", "kioku:local/short", "http://example.org", "https://user:pass@example.org"} {
		if ValidateSourceURL(key) == nil {
			t.Fatal(key)
		}
	}
}
