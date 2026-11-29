package l10n

import (
	"testing"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

func TestXTextRawParseAndEnglishTagName(t *testing.T) {
	for _, tc := range []struct {
		raw, tag, name string
		invalid        bool
	}{
		{"EN-gb", "en-GB", "British English", false},
		{"sl-rozaj", "sl-rozaj", "Slovenian", false},
		{"de-DE-u-co-phonebk-x-team", "de-DE-u-co-phonebk-x-team", "German (Germany)", false},
		{"en-Abcd-GB", "en-GB", "British English", true},
		{"en_GB", "en-GB", "British English", false},
		{"sl-rozaj-rozaj", "sl-rozaj", "Slovenian", false},
		{"en-a-test-a-more", "en-a-test-a-more", "English", false},
		{"zh-cmn-Hans-CN", "cmn-Hans-CN", "Simplified Chinese (China)", false},
		{"en-GB-oed", "en-GB-oxendict", "British English", false},
		{"x-team", "x-team", "Unknown language", false},
		{"und", "und", "Unknown language", false},
		{"qaa", "qaa", "", false},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			tag, err := language.Raw.Parse(tc.raw)
			if tag.String() != tc.tag || (err != nil) != tc.invalid {
				t.Fatalf("Raw.Parse(%q) = %q, %v; want %q, invalid %t", tc.raw, tag, err, tc.tag, tc.invalid)
			}
			if name := display.English.Tags().Name(tag); name != tc.name {
				t.Errorf("display name = %q; want %q", name, tc.name)
			}
		})
	}
}
