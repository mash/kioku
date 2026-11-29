package server

import (
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/mash/kioku/internal/l10n"
)

const languageCookie = "kioku_lang"

func requestLanguage(r *http.Request) string {
	var value string
	if cookie, err := r.Cookie(languageCookie); err == nil {
		value = cookie.Value
	}
	return l10n.WebLanguage(value, r.Header.Values("Accept-Language"))
}

// returnPath checks a local path and query. allowed classifies the decoded path.
// A valid return preserves the original request URI, including the raw query.
func returnPath(raw string, allowed func(path string) bool) string {
	if !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, " #") || unsafeReturnText(raw) {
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

func languagePagePath(path string) bool {
	for _, reserved := range []string{
		"/invite", "/auth", "/oauth", "/settings/language", "/api", "/mcp",
		"/.well-known", "/webhooks", "/assets", "/metrics", "/healthz",
	} {
		if path == reserved || strings.HasPrefix(path, reserved+"/") {
			return false
		}
	}
	return true
}

func languagePagePattern(pattern string) bool {
	switch pattern {
	case "GET /", "GET /{org}/{slug}", "GET /{org}/{slug}/jobs", "GET /{org}/{slug}/views/{view}":
		return true
	default:
		return false
	}
}

func (s *Server) languageSwitchTarget(path string) bool {
	if !languagePagePath(path) {
		return false
	}
	_, pattern := s.mux.Handler(&http.Request{Method: http.MethodGet, URL: &url.URL{Path: path}})
	return languagePagePattern(pattern)
}

func languageSwitchURL(lang, target string) string {
	return "/settings/language?" + url.Values{"lang": {lang}, "return": {target}}.Encode()
}

func (s *Server) switchLanguage(w http.ResponseWriter, r *http.Request) {
	choice := r.URL.Query().Get("lang")
	if choice != l10n.Japanese && choice != l10n.English && choice != "auto" {
		if err := renderMessage(w, r, http.StatusBadRequest, "language.title", "language.invalid"); err != nil {
			writeError(w, err)
		}
		return
	}
	target := returnPath(r.URL.Query().Get("return"), s.languageSwitchTarget)
	if r.Method == http.MethodGet {
		age := 365 * 24 * 60 * 60
		if choice == "auto" {
			choice, age = "", -1
		}
		http.SetCookie(w, &http.Cookie{
			Name: languageCookie, Value: choice, Path: "/", MaxAge: age, HttpOnly: true,
			SameSite: http.SameSiteLaxMode, Secure: strings.HasPrefix(s.Config.BaseURL, "https://"),
		})
	}
	w.Header().Set("Location", target)
	w.WriteHeader(http.StatusSeeOther)
}
