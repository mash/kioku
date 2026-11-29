package l10n

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"text/template"
	"text/template/parse"
)

type catalogEntry struct {
	text *template.Template
	args map[string]bool
}

// Catalog holds an immutable pair of Japanese and English dictionaries.
type Catalog struct {
	messages map[string]map[string]catalogEntry
}

//go:embed locales/*.json
var diagnosticFiles embed.FS

var diagnosticCatalog = MustLoadCatalog(diagnosticFiles, "locales")

// MustLoadCatalog loads a catalog or panics if it is invalid.
func MustLoadCatalog(files fs.FS, dir string) *Catalog {
	c, err := LoadCatalog(files, dir)
	if err != nil {
		panic(err)
	}
	return c
}

// LoadCatalog reads en.json and ja.json from dir in files, including an embed.FS.
// Each JSON object maps keys to plain text with optional named {{.Argument}} placeholders.
func LoadCatalog(files fs.FS, dir string) (*Catalog, error) {
	c := &Catalog{messages: make(map[string]map[string]catalogEntry)}
	for _, lang := range []string{English, Japanese} {
		name := path.Join(dir, lang+".json")
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return nil, err
		}
		c.messages[lang], err = parseDictionary(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// Validate checks that both dictionaries contain the same keys and named arguments.
func (c *Catalog) Validate() error {
	en, ja := c.messages[English], c.messages[Japanese]
	for _, key := range slices.Sorted(maps.Keys(en)) {
		other, ok := ja[key]
		if !ok {
			return fmt.Errorf("ja dictionary is missing key %q", key)
		}
		if !maps.Equal(en[key].args, other.args) {
			return fmt.Errorf("dictionary arguments differ for key %q", key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(ja)) {
		if _, ok := en[key]; !ok {
			return fmt.Errorf("en dictionary is missing key %q", key)
		}
	}
	return nil
}

// Render substitutes named arguments in an application message or a shared diagnostic.
func (c *Catalog) Render(lang, key string, args map[string]any) (string, error) {
	entry, ok := c.messages[lang][key]
	if !ok {
		entry, ok = diagnosticCatalog.messages[lang][key]
	}
	if !ok {
		return "", fmt.Errorf("missing dictionary entry %s/%s", lang, key)
	}
	var out strings.Builder
	if err := entry.text.Execute(&out, args); err != nil {
		return "", err
	}
	return out.String(), nil
}

// MustRender renders a message or panics on error.
func (c *Catalog) MustRender(lang, key string, args map[string]any) string {
	text, err := c.Render(lang, key, args)
	if err != nil {
		panic(err)
	}
	return text
}

// TextOr renders a message without arguments or returns fallback on error.
func (c *Catalog) TextOr(lang, key, fallback string) string {
	text, err := c.Render(lang, key, nil)
	if err != nil {
		return fallback
	}
	return text
}

func parseDictionary(data []byte) (map[string]catalogEntry, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("dictionary must be a JSON object")
	}
	result := make(map[string]catalogEntry)
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok || key == "" {
			return nil, errors.New("dictionary key must be a nonempty string")
		}
		if _, exists := result[key]; exists {
			return nil, fmt.Errorf("duplicate dictionary key %q", key)
		}
		var value *string
		if err := d.Decode(&value); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if value == nil {
			return nil, fmt.Errorf("dictionary entry %q must be a string", key)
		}
		entry, err := parseEntry(key, *value)
		if err != nil {
			return nil, err
		}
		result[key] = entry
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after dictionary")
	}
	return result, nil
}

func parseEntry(key, raw string) (catalogEntry, error) {
	t, err := template.New(key).Option("missingkey=error").Parse(raw)
	if err != nil {
		return catalogEntry{}, err
	}
	if len(t.Templates()) != 1 {
		return catalogEntry{}, fmt.Errorf("dictionary entry %q cannot define templates", key)
	}
	args := make(map[string]bool)
	for _, node := range t.Root.Nodes {
		switch n := node.(type) {
		case *parse.TextNode:
			continue
		case *parse.ActionNode:
			p := n.Pipe
			if len(p.Decl) == 0 && len(p.Cmds) == 1 && len(p.Cmds[0].Args) == 1 {
				if field, ok := p.Cmds[0].Args[0].(*parse.FieldNode); ok && len(field.Ident) == 1 {
					args[field.Ident[0]] = true
					continue
				}
			}
		}
		return catalogEntry{}, fmt.Errorf("dictionary entry %q only supports named placeholders", key)
	}
	return catalogEntry{text: t, args: args}, nil
}
