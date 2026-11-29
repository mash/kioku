package server

import (
	"encoding/json"

	"github.com/mash/kioku/internal/l10n"
)

const (
	ownerPermissionRequired = "owner permission required"
	viewTitlePromptRequired = "title and prompt must contain text"
	invalidViewSlug         = "invalid view slug"
	viewSlugTaken           = "view slug is already in use"
	viewTitleOrPromptNeeded = "provide title or prompt with text"
	invalidViewSettings     = "view settings must contain text"
	wikiViewDeleteDenied    = "the wiki view cannot be deleted"
	viewNotFound            = "view not found"
)

var formErrorKeys = map[string]string{
	ownerPermissionRequired: "error.owner_required",
	viewTitlePromptRequired: "error.view_title_prompt",
	invalidViewSlug:         "error.invalid_view_slug",
	viewSlugTaken:           "error.view_slug_taken",
	viewTitleOrPromptNeeded: "error.view_title_or_prompt",
	invalidViewSettings:     "error.invalid_view_settings",
	wikiViewDeleteDenied:    "error.wiki_view_delete",
	viewNotFound:            "error.view_not_found",
	l10n.ProjectDeleting:    "form.project_deleting",
	l10n.LoginRequired:      "form.login_required",
}

func buildWebFormErrors(lang string) string {
	translations := make(map[string]string, len(formErrorKeys))
	for reason, key := range formErrorKeys {
		translations[reason] = webText(lang, key)
	}
	for _, reason := range []string{
		l10n.InvalidJSON, l10n.TrailingJSON, l10n.InternalServerError, l10n.ViewSettingsChanged,
		l10n.InvalidWikiLanguage, l10n.ProjectOwnerRequired, l10n.ProjectNotFound,
	} {
		translations[reason] = webCatalog.Diagnostic(lang, reason)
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
