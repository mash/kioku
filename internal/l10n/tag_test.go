package l10n

import (
	"testing"
)

func TestNormalizeTagPreservesValidSubtagsAndRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"EN-gb", "en-GB"}, {"sr-latn-rs", "sr-Latn-RS"}, {"sl-rozaj", "sl-rozaj"},
		{"de-DE-u-co-phonebk-x-team", "de-DE-u-co-phonebk-x-team"}, {"x-TEAM", "x-team"}, {"und", "und"},
		{"ZH-cmn-hans-cn", "zh-cmn-Hans-CN"}, {"EN-gb-oed", "en-GB-oed"},
		{"ja-Jpan-JP", "ja-Jpan-JP"}, {"iw-IL", "iw-IL"}, {"de-x-a-a-1901-1901", "de-x-a-a-1901-1901"},
		{"en-GB-oxendict", "en-GB-oxendict"}, {"en-a-test-b-more", "en-a-test-b-more"},
		{"es-419", "es-419"}, {"en-1901", "en-1901"}, {"sgn-be-fr", "sgn-BE-FR"},
		{"", ""}, {" ", ""}, {" en-GB", ""}, {"en-GB ", ""}, {"en-JP\t", ""}, {"en_ GB", ""}, {"en_GB", ""},
		{"en--GB", ""}, {"en-", ""}, {"x", ""}, {"en-x", ""}, {"*", ""}, {"C", ""}, {"POSIX", ""}, {"ja-!", ""}, {"en-Zzzz-QQQQQ", ""},
		{"ja-Abcd-JP", ""}, {"en-zzzzz", ""}, {"sl-rozaj-ROZAJ", ""}, {"en-1901-1901", ""},
		{"en-a-test-A-next", ""}, {"de-u-co-phonebk-U-ca-gregory", ""}, {"en-u", ""},
		{"en-Latn-USA", ""}, {"en-US-Latn", ""}, {"en-Latn-U1", ""},
		{"sl-rozaj-SI", ""}, {"en-a-x-team", ""}, {"en-x-abcdefghi", ""}, {"x-team-", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := NormalizeTag(tc.input)
			if got != tc.want || (err == nil) != (tc.want != "") {
				t.Fatalf("NormalizeTag(%q) = %q, %v; want %q", tc.input, got, err, tc.want)
			}
		})
	}
}

func TestEnglishLanguageLabel(t *testing.T) {
	for tag, want := range map[string]string{"en-GB": "en-GB (British English)", "x-team": "x-team", "qaa": "qaa", "und": "und"} {
		if got := EnglishLanguageLabel(tag); got != want {
			t.Errorf("EnglishLanguageLabel(%q) = %q; want %q", tag, got, want)
		}
	}
}
