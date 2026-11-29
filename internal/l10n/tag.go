package l10n

import (
	"errors"
	"strings"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

var errInvalidTag = errors.New("invalid BCP 47 language tag")

// NormalizeTag validates a BCP 47 tag and normalizes its casing without dropping subtags.
func NormalizeTag(input string) (string, error) {
	for _, c := range input {
		switch {
		case c == '-', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		default:
			return "", errInvalidTag
		}
	}

	lower := strings.ToLower(input)
	parts := strings.Split(lower, "-")
	var variants, extensions map[string]bool
	inExtension := false
	for i, part := range parts[1:] {
		if parts[0] == "x" {
			break
		}
		if len(part) == 1 {
			if part == "x" {
				break
			}
			if extensions[part] {
				return "", errInvalidTag
			}
			if extensions == nil {
				extensions = make(map[string]bool)
			}
			extensions[part] = true
			inExtension = true
		}
		if inExtension || part == "" {
			continue
		}
		switch {
		case len(part) >= 5 || len(part) == 4 && part[0] >= '0' && part[0] <= '9':
			if variants[part] {
				return "", errInvalidTag
			}
			if variants == nil {
				variants = make(map[string]bool)
			}
			variants[part] = true
		case len(part) == 4:
			parts[i+1] = strings.ToUpper(part[:1]) + part[1:]
		case len(part) == 2:
			parts[i+1] = strings.ToUpper(part)
		}
	}
	// Raw.Parse can rewrite grandfathered tags and strip extlangs even without an error.
	if _, err := language.Raw.Parse(input); err != nil {
		return "", errInvalidTag
	}
	return strings.Join(parts, "-"), nil
}

// EnglishLanguageLabel pairs a normalized tag with its English display name, if known.
func EnglishLanguageLabel(tag string) string {
	base, _, _ := strings.Cut(tag, "-")
	if base == "x" || base == "und" {
		return tag
	}
	parsed, err := language.Raw.Parse(tag)
	if err != nil {
		return tag
	}
	if name := display.English.Tags().Name(parsed); name != "" && name != "Unknown language" {
		return tag + " (" + name + ")"
	}
	return tag
}
