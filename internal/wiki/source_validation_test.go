package wiki

import (
	"fmt"
	"strings"
	"testing"
)

func document(key string) string {
	return "---\nsource_url: " + key + "\nfetched_at: 2026-03-02T10:00:00Z\n---\nBody"
}

func BenchmarkValidateStage(b *testing.B) {
	pages := map[string]string{}
	for i := range 512 {
		key := fmt.Sprintf("https://example.com/%d", i)
		if i%2 == 0 {
			key = fmt.Sprintf("kioku:local/%064x", i)
		}
		pages[Origin{URL: key}.Path()] = document(key)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := ValidateStage(pages, pages, "abc"); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSourceValidationRules(t *testing.T) {
	const key = "https://example.com/a?lang=ja"
	path := Origin{URL: key}.Path()
	session := Origin{Session: "abc"}.Path()
	if session != "wiki/source-session-ba7816bf8f01cfea.md" || !strings.HasPrefix(path, "wiki/source-example-com-a-") || strings.Contains(path, "lang") {
		t.Fatal(session, path)
	}
	sessionPage := "---\nsession_id: abc\n---\nDecision"
	pages := map[string]string{path: document(key), session: sessionPage}
	if err := ValidateStage(pages, map[string]string{path: "---\nsource_url: " + key + "\n---\nlegacy"}, "abc"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateStage(pages, map[string]string{path: document("https://example.com/other")}, "abc"); err == nil {
		t.Fatal("identity collision")
	}
	for _, bad := range []map[string]string{
		{path: "no metadata"}, {path: document(key), "wiki/source-copy.md": document(key)},
		{session: strings.Replace(sessionPage, "abc", "def", 1)},
		{session: sessionPage + " [missing](source-missing.md)"},
		{path: strings.Replace(document(key), "2026-03-02T10:00:00Z", "today", 1)},
		{"wiki/analysis-demo.md": sessionPage},
	} {
		if ValidateStage(bad, nil, "abc") == nil {
			t.Fatal(bad)
		}
	}
	if _, err := ReadOrigin(document("https://example.com/a?sig=private"), "abc"); err == nil {
		t.Fatal("signed URL accepted")
	}
	analysis := map[string]string{"wiki/index.md": "index", "wiki/log.md": "log", "wiki/overview.md": "overview", "wiki/analysis-release.md": "[decision](" + strings.TrimPrefix(session, "wiki/") + ")"}
	if err := ValidateStage(analysis, pages, ""); err != nil {
		t.Fatal(err)
	}
	analysis[session] = sessionPage
	if ValidateStage(analysis, pages, "") == nil {
		t.Fatal("analysis may not write sources")
	}
	for _, body := range []string{"---\nsource_url: 123\n---\n", "---\nsource_url: a\nsource_url: b\n---\n", "---\nsource_url: [a]\n---\n"} {
		if _, err := SourceURL(body); err == nil {
			t.Fatal(body)
		}
	}
}

func TestSourceURLFrontmatterBoundaries(t *testing.T) {
	const metadata = "source_url: https://example.com/a\n"
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"closing at eof", "---\n" + metadata + "---", true},
		{"crlf", strings.ReplaceAll("---\n"+metadata+"---\nBody", "\n", "\r\n"), true},
		{"empty block before metadata", "---\n---\n" + metadata + "---\nBody", false},
		{"duplicate other key", "---\n" + metadata + "title: first\ntitle: second\n---\nBody", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, err := SourceURL(tc.body)
			if (err == nil) != tc.valid || (tc.valid && url != "https://example.com/a") {
				t.Fatalf("SourceURL = %q, %v; valid = %v", url, err, tc.valid)
			}
		})
	}
}

func TestLocalSourceNames(t *testing.T) {
	key := "kioku:local/" + strings.Repeat("1", 64)
	path := Origin{URL: key}.Path()
	pages := map[string]string{path: document(key)}
	if err := ValidateStage(pages, pages, "abc"); err != nil {
		t.Fatal(err)
	}
	if ValidateStage(map[string]string{"wiki/source-note.md": document(key)}, nil, "abc") == nil {
		t.Fatal("unstable local source name")
	}
}
