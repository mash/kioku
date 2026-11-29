package l10n

import (
	"cmp"
	"strings"
)

const (
	English  = "en"
	Japanese = "ja"
)

// WebLanguage chooses the Web UI language from an exact cookie or the weighted header lines.
func WebLanguage(cookie string, headers []string) string {
	if cookie == Japanese || cookie == English {
		return cookie
	}
	best := bestLanguageRange(headers, func(raw string) string {
		tag, err := NormalizeTag(raw)
		if err != nil {
			return ""
		}
		base, _, _ := strings.Cut(tag, "-")
		if base == Japanese || base == English {
			return base
		}
		return ""
	})
	if best == "" {
		return English
	}
	return best
}

// SignupTag chooses General's tag from the winning range, without considering the UI cookie.
// An invalid or wildcard winner falls back to English, not to the next range.
func SignupTag(headers []string) string {
	best := bestLanguageRange(headers, nil)
	if tag, err := NormalizeTag(best); err == nil {
		return tag
	}
	return English
}

// ParseCLILocale returns the UI language and the full tag for a new project's Wiki.
func ParseCLILocale(lcAll, lcMessages, lang string) (ui, tag string) {
	locale := cmp.Or(lcAll, lcMessages, lang)
	if end := strings.IndexAny(locale, ".@"); end >= 0 {
		locale = locale[:end]
	}
	tag, err := NormalizeTag(strings.ReplaceAll(locale, "_", "-"))
	if err != nil {
		return English, English
	}
	base, _, _ := strings.Cut(tag, "-")
	if base == Japanese {
		return Japanese, tag
	}
	return English, tag
}

func bestLanguageRange(headers []string, filter func(string) string) string {
	best, weight := "", 0
	for _, line := range headers {
		for item := range strings.SplitSeq(line, ",") {
			raw, param, hasParam := strings.Cut(item, ";")
			raw = strings.Trim(raw, " \t")
			if raw == "" {
				continue
			}
			q := 1000
			if hasParam {
				q = parseQuality(strings.Trim(param, " \t"))
			}
			if q <= weight {
				continue
			}
			if filter != nil {
				raw = filter(raw)
				if raw == "" {
					continue
				}
			}
			best, weight = raw, q
		}
	}
	return best
}

func parseQuality(param string) int {
	key, number, ok := strings.Cut(param, "=")
	if !ok || !strings.EqualFold(key, "q") {
		return 0
	}
	integer, fraction, _ := strings.Cut(number, ".")
	if (integer != "0" && integer != "1") || len(fraction) > 3 {
		return 0
	}
	q := int(integer[0]-'0') * 1000
	factor := 100
	for i := range len(fraction) {
		digit := fraction[i]
		if digit < '0' || digit > '9' {
			return 0
		}
		q += int(digit-'0') * factor
		factor /= 10
	}
	if q > 1000 {
		return 0
	}
	return q
}
