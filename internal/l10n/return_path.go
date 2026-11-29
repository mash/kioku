package l10n

import (
	"net/url"
	"strings"
	"unicode"
)

// ReturnPath checks a local path and query. allowed classifies the decoded path.
// A valid return preserves the original request URI, including the raw query.
func ReturnPath(raw string, allowed func(path string) bool) string {
	if allowed == nil || !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, " #") || unsafeReturnText(raw) {
		return "/"
	}
	u, err := url.Parse(raw)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil || u.Opaque != "" || unsafeReturnText(u.Path) {
		return "/"
	}
	if !strings.HasPrefix(u.Path, "/") || strings.Contains(u.Path, "//") ||
		strings.Count(u.Path, "/") != strings.Count(u.EscapedPath(), "/") {
		return "/"
	}
	for part := range strings.SplitSeq(u.Path, "/") {
		if part == "." || part == ".." {
			return "/"
		}
	}
	query, err := url.QueryUnescape(u.RawQuery)
	if err != nil || unsafeReturnText(query) || !allowed(u.Path) {
		return "/"
	}
	return raw
}

func unsafeReturnText(value string) bool {
	return strings.ContainsRune(value, '\\') || strings.ContainsFunc(value, unicode.IsControl)
}
