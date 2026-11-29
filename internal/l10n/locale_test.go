package l10n

import "testing"

func TestWebLanguageUsesCookieThenWeightedSupportedRanges(t *testing.T) {
	for _, tc := range []struct {
		name, cookie string
		headers      []string
		want         string
	}{
		{"cookie", "en", []string{"ja-JP,en;q=1"}, "en"},
		{"same line", "", []string{"ja-JP,en;q=1"}, "ja"},
		{"multiple lines", "bad", []string{"fr-CA, ja-JP;q=0.500", "en;q=0.5"}, "ja"},
		{"later higher", "", []string{"ja;q=0.499", "EN-us;Q=0.5"}, "en"},
		{"non-exact cookie", "JA", []string{"en"}, "en"},
		{"nonsupported ignored", "", []string{"fr-CA,*,ja;q=0.8"}, "ja"},
		{"not a tag", "", []string{"ja_XX, ja-zzzzz, en;q=0.1"}, "en"},
		{"zero and malformed q", "", []string{"ja;q=0, ja;q=.8, ja;q=1.001, ja;q=0.0001, ja;q=NaN, ja;q=1e0, ja;q=0.8;foo=bar, *"}, "en"},
		{"empty fractional part", "", []string{"ja;q=1."}, "ja"},
		{"precedence across lines", "", []string{"en;q=0.500", "ja;q=0.5"}, "en"},
		{"not inferred from extensions", "", []string{"und-Jpan, x-ja"}, "en"},
		{"no input", "", nil, "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := WebLanguage(tc.cookie, tc.headers); got != tc.want {
				t.Fatalf("WebLanguage = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestSignupStoresFullPreferredTagIndependentlyOfUILanguage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers []string
		want    string
	}{
		{"full tag", []string{"fr-CA,ja;q=0.8"}, "fr-CA"},
		{"wildcard", []string{"*,ja;q=0.8"}, "en"},
		{"C", []string{"C,ja;q=0.8"}, "en"},
		{"POSIX", []string{"POSIX,ja;q=0.8"}, "en"},
		{"invalid leading tag", []string{"fr_CA,ja;q=0.8"}, "en"},
		{"same weight", []string{"en-GB;q=0.5", "ja;q=0.500"}, "en-GB"},
		{"later higher", []string{"ja;q=0.5", "zh-Hant-TW"}, "zh-Hant-TW"},
		{"zero and invalid weights", []string{"*,ja;q=0,fr-CA;q=bogus,en-GB;q=2"}, "en"},
		{"skip invalid weights", []string{"*;q=NaN,pt-BR;q=0,ja;q=0.2"}, "ja"},
		{"full private use", []string{"x-team"}, "x-team"},
		{"no input", nil, "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := SignupTag(tc.headers); got != tc.want {
				t.Fatalf("SignupTag = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestProjectCreateUsesLocalePrecedenceAndKeepsMachineReadableLines(t *testing.T) {
	for _, tc := range []struct{ all, messages, lang, ui, tag string }{
		{"", "", "ja_JP.UTF-8", "ja", "ja-JP"},
		{"", "", "en-GB", "en", "en-GB"},
		{"", "", "ja", "ja", "ja"},
		{"", "ja_JP@modifier", "en", "ja", "ja-JP"},
		{"sr_Latn_RS.UTF-8@latin", "ja", "de", "en", "sr-Latn-RS"},
		{"C.UTF-8", "ja", "", "en", "en"},
		{"", "POSIX", "ja", "en", "en"},
		{"bad!", "ja", "ja", "en", "en"},
		{" ", "", "ja", "en", "en"},
		{"", "", "", "en", "en"},
	} {
		ui, tag := ParseCLILocale(tc.all, tc.messages, tc.lang)
		if ui != tc.ui || tag != tc.tag {
			t.Errorf("ParseCLILocale(%q, %q, %q) = %q, %q; want %q, %q", tc.all, tc.messages, tc.lang, ui, tag, tc.ui, tc.tag)
		}
	}
}
