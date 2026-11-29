package l10n

import (
	"embed"
	"testing"
	"testing/fstest"
)

//go:embed testdata/*.json
var testCatalogFS embed.FS

func TestCatalogLoadsBothLanguagesAndChecksTranslationArguments(t *testing.T) {
	catalog, err := LoadCatalog(testCatalogFS, "testdata")
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		lang, key string
		args      map[string]any
		want      string
	}{
		{"en", "hello", nil, "Hello"},
		{"ja", "hello", nil, "こんにちは"},
		{"en", "reordered", map[string]any{"Path": "index.html", "Reason": 42}, "index.html: 42"},
		{"ja", "reordered", map[string]any{"Path": "index.html", "Reason": "raw {{.Path}}"}, "raw {{.Path}}（index.html）"},
	} {
		got, err := catalog.Render(tc.lang, tc.key, tc.args)
		if err != nil || got != tc.want {
			t.Errorf("Render(%q, %q) = %q, %v; want %q", tc.lang, tc.key, got, err, tc.want)
		}
	}
	for _, key := range []string{"missing", "reordered"} {
		if _, err := catalog.Render("ja", key, nil); err == nil {
			t.Errorf("Render(%q) must report missing key or argument", key)
		}
	}
	for _, tc := range []struct {
		name, en, ja string
	}{
		{"missing key", `{"k":"en"}`, `{}`},
		{"different keys", `{"k":"en"}`, `{"other":"ja"}`},
		{"different placeholders", `{"k":"{{.A}}"}`, `{"k":"{{.B}}"}`},
		{"placeholder omitted", `{"k":"{{.A}}"}`, `{"k":"ja"}`},
		{"null string", `{"k":null}`, `{"k":"ja"}`},
		{"duplicate key", `{"k":"en","k":"other"}`, `{"k":"ja"}`},
		{"invalid JSON", `{"k":"en"}{}`, `{"k":"ja"}`},
		{"invalid template", `{"k":"{{.A"}`, `{"k":"ja"}`},
		{"not a named argument", `{"k":"{{if .A}}en{{end}}"}`, `{"k":"{{if .A}}ja{{end}}"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := fstest.MapFS{
				"locales/en.json": {Data: []byte(tc.en)},
				"locales/ja.json": {Data: []byte(tc.ja)},
			}
			if _, err := LoadCatalog(files, "locales"); err == nil {
				t.Fatal("LoadCatalog succeeded for invalid dictionaries")
			}
		})
	}
}
