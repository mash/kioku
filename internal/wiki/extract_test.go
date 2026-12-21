package wiki

import (
	"strings"
	"testing"
)

func TestExtractionPagesOwnsSessionIdentity(t *testing.T) {
	doc := "---\nsource_url: https://example.org/doc\nfetched_at: 2026-01-02T03:04:05Z\n---\ntext"
	input := map[string]string{
		"wiki/session.md":    "---\nsession_id: wrong\n---\n[doc](./document-2.md#heading)",
		"wiki/document-1.md": doc, "wiki/document-2.md": doc,
	}
	pages, err := ExtractionPages(input, "chat")
	if err != nil || len(pages) != 2 {
		t.Fatal(pages, err)
	}
	body := pages[Origin{Session: "chat"}.Path()]
	if !strings.Contains(body, "#heading)") || strings.Contains(body, "wrong") || strings.Contains(body, "document-2.md") {
		t.Fatal(body)
	}
	if err = ValidateStage(pages, nil, "chat"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]string{
		{"wiki/session.md": "[missing](document-7.md)"},
		{"wiki/document-1.md": doc, "wiki/document-2.md": doc + "different"},
		{"wiki/document-1.md": "---\nsession_id: chat\n---\nbody"},
		{"wiki/document-1.md": strings.Replace(doc, "/doc", "/doc?token=private", 1)},
		{"wiki/index.md": doc},
	} {
		if _, err := ExtractionPages(bad, "chat"); err == nil {
			t.Fatal("accepted invalid source", bad)
		}
	}
}
