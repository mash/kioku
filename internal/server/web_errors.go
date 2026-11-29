package server

import (
	"encoding/json"

	"github.com/mash/kioku/internal/l10n"
)

var formErrorKeys = map[string]string{
	"owner permission required":          "error.owner_required",
	"title and prompt must contain text": "error.view_title_prompt",
	"invalid view slug":                  "error.invalid_view_slug",
	"view slug is already in use":        "error.view_slug_taken",
	"provide title or prompt with text":  "error.view_title_or_prompt",
	"view settings must contain text":    "error.invalid_view_settings",
	"the wiki view cannot be deleted":    "error.wiki_view_delete",
	"view not found":                     "error.view_not_found",
}

func buildWebFormErrors(lang string) string {
	translations := make(map[string]string, len(formErrorKeys))
	for reason, key := range formErrorKeys {
		translations[reason] = webText(lang, key)
	}
	for _, reason := range []string{
		l10n.InvalidJSON, l10n.TrailingJSON, l10n.InternalServerError, l10n.ViewSettingsChanged,
		l10n.InvalidWikiLanguage, l10n.ProjectOwnerRequired, l10n.ProjectNotFound, l10n.ProjectDeleting, l10n.LoginRequired,
	} {
		key, _ := l10n.DiagnosticKey(reason)
		switch reason {
		case l10n.ProjectDeleting:
			key = "form.project_deleting"
		case l10n.LoginRequired:
			key = "form.login_required"
		}
		translations[reason] = webText(lang, key)
	}
	b, err := json.Marshal(translations)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func webDiagnostic(lang, reason string) (text string, raw bool) {
	text, localized := webCatalog.LocalizedDiagnostic(lang, reason)
	return text, text != "" && !localized
}
