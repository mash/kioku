package server

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"time"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

// The Kioku settings script runs in the parent page. Generated content is
// rendered in a sandboxed frame with its own stricter policy.
var viewSettingsCSP = "; connect-src 'self'; script-src " + scriptHash("view-settings.js")
var projectSettingsCSP = viewSettingsCSP + " " + scriptHash("wiki-language.js")

// The consent page script only filters and toggles its checkboxes; it needs no connections.
// Its select-all checkbox toggles the listed projects and reads "Select these" while a search narrows the list.
// Keep comments out of scripts/*.js: html/template strips them, which breaks the hash.
var connectorConsentCSP = "; script-src " + scriptHash("connector-consent.js")

func scriptHash(name string) string {
	script, err := webFiles.ReadFile("scripts/" + name)
	if err != nil {
		panic(err)
	}
	digest := sha256.Sum256(script)
	return "'sha256-" + base64.StdEncoding.EncodeToString(digest[:]) + "'"
}

type viewPageItem struct {
	Slug, Title, Status, Error string
	GeneratedAt                *time.Time
	RawError                   bool
}

func webStatus(lang, prefix, status string) string {
	text, err := webCatalog.Render(lang, prefix+status, nil)
	if err != nil {
		return status
	}
	return text
}

func makeViewPageItem(lang string, v viewDefinition) viewPageItem {
	text, localized := webCatalog.LocalizedDiagnostic(lang, v.Error)
	return viewPageItem{
		Slug: v.Slug, Title: v.Title, Status: webStatus(lang, "view.status.", v.Status),
		Error: text, GeneratedAt: v.GeneratedAt, RawError: text != "" && !localized,
	}
}

func (s *Server) viewPage(w http.ResponseWriter, r *http.Request, uid string) error {
	ctx := r.Context()
	lang := requestLanguage(r)
	resolve := func() (p model.Project, rev wikiTree, err error) {
		err = s.Store.Read(ctx, func(q *store.Queries) error {
			var err error
			p, err = namespaceProject(q, r.PathValue("org"), r.PathValue("slug"), uid)
			if err != nil {
				return err
			}
			row, err := q.Project(p.ID)
			if err != nil {
				return err
			}
			rev, err = wikiProjection(q, row)
			return err
		})
		return p, rev, err
	}
	p, _, err := resolve()
	if err != nil {
		return err
	}
	unlock, err := s.storage.lock(ctx, p.ID)
	if err != nil {
		return err
	}
	defer unlock()
	current, rev, err := resolve()
	if err != nil {
		return err
	}
	if current.ID != p.ID {
		return fail(404, "project not found")
	}
	v, err := s.viewBySlugLocked(ctx, current.ID, r.PathValue("view"))
	if err != nil {
		return err
	}
	isWiki := v.Slug == wikiViewSlug
	data := struct {
		Namespace, API, Document, Prompt      string
		OutputLanguage                        string
		SettingsVersion                       string
		View                                  viewPageItem
		CanEdit, WikiUpdated, Pending, IsWiki bool
		Citations                             []viewCitation
	}{
		Namespace: p.Namespace, API: "/api/projects/" + p.Namespace + "/views/" + v.Slug,
		View: makeViewPageItem(lang, v), CanEdit: current.Members[uid] == "owner",
		Pending: v.Status == "pending", IsWiki: isWiki,
	}
	if data.CanEdit {
		data.Prompt = v.Prompt
		data.SettingsVersion = viewSettingsVersion(v)
	}
	if !isWiki {
		body, err := s.readViewBundleLocked(ctx, p.ID, v)
		if err != nil && !isNotFoundView(err) {
			return err
		}
		if err == nil {
			bundle, err := readViewBundle(body)
			if err != nil {
				return err
			}
			data.Document = bundle.Document()
			data.OutputLanguage = bundle.language
			if updated := viewHasNewWiki(v, current); updated != nil {
				data.WikiUpdated = *updated
			}
			for _, citation := range bundle.Citations() {
				if _, exists := rev.Files[citation.Path]; exists {
					data.Citations = append(data.Citations, citation)
				}
			}
		}
	}
	policy := pageCSP + "; img-src data:"
	if data.CanEdit {
		w.Header().Set("Referrer-Policy", "same-origin")
		policy += viewSettingsCSP
	}
	w.Header().Set("Content-Security-Policy", policy)
	return render(w, r, v.Title, data, viewTemplate, headerFor(r, uid))
}
