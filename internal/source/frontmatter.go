package source

import (
	"errors"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

var errFrontmatter = errors.New("frontmatter missing or invalid: require a top YAML mapping with unique keys")

// Frontmatter reads only the first YAML mapping delimited by complete --- lines.
// Empty blocks and closing delimiters at EOF are valid. Duplicate keys are not.
func Frontmatter(content string) (*yaml.Node, error) {
	block, _, ok := splitFrontmatter(content)
	if !ok {
		return nil, errFrontmatter
	}
	if strings.TrimSpace(block) == "" {
		return &yaml.Node{Kind: yaml.MappingNode}, nil
	}
	decoder := yaml.NewDecoder(strings.NewReader(block))
	var root yaml.Node
	if err := decoder.Decode(&root); err != nil || len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return nil, errFrontmatter
	}
	mapping := root.Content[0]
	seen := make(map[string]bool)
	for i := 0; i < len(mapping.Content); i += 2 {
		key := mapping.Content[i]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || seen[key.Value] {
			return nil, errFrontmatter
		}
		seen[key.Value] = true
	}
	if decoder.Decode(new(yaml.Node)) != io.EOF {
		return nil, errFrontmatter
	}
	return mapping, nil
}

// StripFrontmatter returns content without its leading --- delimited block.
// Content without a complete block is returned unchanged.
func StripFrontmatter(content string) string {
	_, body, _ := splitFrontmatter(content)
	return body
}

func splitFrontmatter(content string) (string, string, bool) {
	opening, rest, found := strings.Cut(content, "\n")
	if !found || strings.TrimSuffix(opening, "\r") != "---" {
		return "", content, false
	}
	start := len(content) - len(rest)
	for offset := start; offset < len(content); {
		line, remaining, hasNewline := strings.Cut(content[offset:], "\n")
		if line == "---" || (hasNewline && line == "---\r") {
			return content[start:offset], remaining, true
		}
		if !hasNewline {
			break
		}
		offset = len(content) - len(remaining)
	}
	return "", content, false
}

// frontmatterValue returns the node for key, or nil when key is absent.
func frontmatterValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping != nil {
		for i := 0; i < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == key {
				return mapping.Content[i+1]
			}
		}
	}
	return nil
}

// FrontmatterSourceURL reads the source identity from a parsed frontmatter mapping.
func FrontmatterSourceURL(mapping *yaml.Node) (string, error) {
	value := frontmatterValue(mapping, "source_url")
	if value != nil && value.Kind == yaml.ScalarNode && value.Tag == "!!str" && value.Value != "" {
		return value.Value, nil
	}
	return "", errors.New("source_url must be a nonempty string in YAML frontmatter")
}
