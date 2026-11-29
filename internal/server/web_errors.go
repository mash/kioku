package server

import (
	"encoding/json"

	"github.com/mash/kioku/internal/l10n"
)

var formErrorKeys = map[string]string{
	l10n.InvalidJSON:                     "error.invalid_json",
	l10n.TrailingJSON:                    "error.trailing_json",
	l10n.InternalServerError:             "error.internal_server",
	l10n.ViewSettingsChanged:             "error.view_settings_changed",
	l10n.InvalidWikiLanguage:             "error.invalid_wiki_language",
	l10n.ProjectOwnerRequired:            "error.project_owner_required",
	"owner permission required":          "error.owner_required",
	"title and prompt must contain text": "error.view_title_prompt",
	"invalid view slug":                  "error.invalid_view_slug",
	"view slug is already in use":        "error.view_slug_taken",
	"provide title or prompt with text":  "error.view_title_or_prompt",
	"view settings must contain text":    "error.invalid_view_settings",
	"the wiki view cannot be deleted":    "error.wiki_view_delete",
	"view not found":                     "error.view_not_found",
	"project not found":                  "error.project_not_found",
	"project deletion is in progress":    "error.project_deleting",
	"login required":                     "error.login_required",
}

func webFormErrors(lang string) (string, error) {
	translations := make(map[string]string, len(formErrorKeys))
	for reason, key := range formErrorKeys {
		translations[reason] = webText(lang, key)
	}
	b, err := json.Marshal(translations)
	return string(b), err
}
