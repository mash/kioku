package server

import (
	"bytes"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/mash/kioku/internal/blob"
	"github.com/mash/kioku/internal/l10n"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/internal/wiki"
	"github.com/mash/kioku/prompts"
)

type pageHeader struct {
	LoggedIn                          bool
	LoginURL                          string
	Namespace                         string
	OtherLanguageURL, AutoLanguageURL string
	OtherLanguage                     string
}

func headerFor(r *http.Request, uid string) pageHeader {
	requestedReturn := r.URL.RequestURI()
	if r.URL.Path == "/" {
		requestedReturn = r.URL.Query().Get("return")
	}
	target, err := authorizeReturn(requestedReturn)
	if err != nil {
		target = "/"
	}
	header := pageHeader{LoggedIn: uid != "", LoginURL: "/?return=" + url.QueryEscape(target)}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && languagePagePattern(r.Pattern) {
		uri := r.URL.RequestURI()
		if returnPath(uri, languagePagePath) == uri {
			header.OtherLanguage = l10n.Japanese
			if requestLanguage(r) == l10n.Japanese {
				header.OtherLanguage = l10n.English
			}
			header.OtherLanguageURL = languageSwitchURL(header.OtherLanguage, uri)
			header.AutoLanguageURL = languageSwitchURL("auto", uri)
		}
	}
	return header
}

func render(w http.ResponseWriter, r *http.Request, title string, data any, page *template.Template, headers ...pageHeader) error {
	return renderStatus(w, r, http.StatusOK, title, data, page, headers...)
}

func renderStatus(w http.ResponseWriter, r *http.Request, status int, title string, data any, page *template.Template, headers ...pageHeader) error {
	var header *pageHeader
	if len(headers) > 0 {
		header = &headers[0]
	}
	// Finish rendering before committing the status, so template failures remain 500s.
	var output bytes.Buffer
	if err := page.Execute(&output, struct {
		Title  string
		Lang   string
		Data   any
		Header *pageHeader
	}{title, requestLanguage(r), data, header}); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Add("Vary", "Accept-Language, Cookie")
	if status == http.StatusNotFound {
		w.Header().Set("Content-Length", strconv.Itoa(output.Len()))
	}
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return nil
	}
	_, err := w.Write(output.Bytes())
	return err
}

func renderMessage(w http.ResponseWriter, r *http.Request, status int, titleKey, messageKey string) error {
	lang := requestLanguage(r)
	return renderStatus(w, r, status, webText(lang, titleKey), struct{ Message string }{webText(lang, messageKey)}, messageTemplate)
}

func renderNotFound(w http.ResponseWriter, r *http.Request, uid string) error {
	header := headerFor(r, uid)
	if r.Pattern == "GET /{org}/{slug}/views/{view}" {
		header.LoginURL = "/"
	}
	return renderStatus(w, r, http.StatusNotFound, webText(requestLanguage(r), "not_found.title"), header, notFoundTemplate, header)
}

// Keep authentication and agent authorization in wrap; only browser page errors
// receive HTML. API error statuses and bodies are unaffected.
func (s *Server) web(fn handler, required bool) http.HandlerFunc {
	return s.wrap(func(w http.ResponseWriter, r *http.Request, uid string) error {
		var err error
		if required && uid == "" {
			err = fail(404, "not found")
		} else {
			err = fn(w, r, uid)
		}
		var problem apiError
		if errors.As(err, &problem) && problem.status == http.StatusNotFound {
			return renderNotFound(w, r, uid)
		}
		return err
	}, false)
}

func (s *Server) home(w http.ResponseWriter, r *http.Request, uid string) error {
	if r.URL.Path != "/" {
		return fail(404, "not found")
	}
	returnPath, err := authorizeReturn(r.URL.Query().Get("return"))
	if err != nil {
		return err
	}
	data := struct {
		Return    string
		LoggedIn  bool
		Projects  []model.Project
		Providers []string
	}{Return: returnPath, LoggedIn: uid != ""}
	for name, p := range s.Config.Providers {
		if p.ClientID != "" {
			data.Providers = append(data.Providers, name)
		}
	}
	sort.Strings(data.Providers)
	if err := s.Store.Read(r.Context(), func(q *store.Queries) error {
		rows, err := q.ProjectsForUser(uid)
		if err != nil {
			return err
		}
		data.Projects, err = projectProjections(q, rows)
		return err
	}); err != nil {
		return err
	}
	sort.Slice(data.Projects, func(i, j int) bool { return data.Projects[i].Name < data.Projects[j].Name })
	return render(w, r, webText(requestLanguage(r), "home.title"), data, homeTemplate, headerFor(r, uid))
}

func (s *Server) projectPage(w http.ResponseWriter, r *http.Request, uid string) error {
	data := struct {
		Project                          model.Project
		Files                            []string
		File, Body                       string
		Markdown                         template.HTML
		Published                        bool
		Selected                         bool
		RawPage                          bool
		CanEdit                          bool
		Views                            []viewPageItem
		ProjectMapRequest, KanbanRequest string
	}{}
	unlock, err := s.storage.lock(r.Context(), r.PathValue("project"))
	if err != nil {
		return err
	}
	defer unlock()
	var key blob.Key
	var rev wikiTree
	err = s.Store.Read(r.Context(), func(q *store.Queries) error {
		p, err := member(q, r.PathValue("project"), uid)
		if err != nil {
			return err
		}
		data.Project = p
		data.CanEdit = p.Members[uid] == "owner"
		if data.CanEdit {
			data.ProjectMapRequest = prompts.ProjectMapRequest
			data.KanbanRequest = prompts.KanbanRequest
		}
		project, err := q.Project(p.ID)
		if err != nil {
			return err
		}
		rev, err = wikiProjection(q, project)
		if err != nil {
			return err
		}
		data.Published = rev.Revision != ""
		for name := range rev.Files {
			if wiki.ValidFile(name) {
				data.Files = append(data.Files, name)
			}
		}
		data.File = r.URL.Query().Get("file")
		if data.File == "" {
			data.File = "wiki/index.md"
		}
		if !wiki.ValidFile(data.File) {
			return fail(404, "file not found")
		}
		row, exists := rev.Files[data.File]
		if !exists && r.URL.Query().Get("file") != "" {
			return fail(404, "file not found")
		}
		if exists {
			data.Selected = true
			key = wikiKey(row)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(data.Files)
	if key != "" {
		body, err := s.wikiFile(r.Context(), rev, data.File)
		if err != nil {
			return err
		}
		data.Body = body
	}
	lang := requestLanguage(r)
	data.RawPage = data.File == "wiki/log.md" || strings.HasPrefix(data.File, "wiki/source-")
	data.Markdown = markdownView(data.Body, data.File, data.Files, lang)
	views, err := s.listViewsLocked(r.Context(), data.Project.ID)
	if err != nil {
		return err
	}
	for _, view := range views {
		data.Views = append(data.Views, makeViewPageItem(lang, view))
	}
	if data.CanEdit {
		w.Header().Set("Content-Security-Policy", pageCSP+projectSettingsCSP)
	}
	w.Header().Set("Referrer-Policy", "same-origin")
	header := headerFor(r, uid)
	header.Namespace = data.Project.Namespace
	return render(w, r, data.Project.Name, data, projectTemplate, header)
}

func (s *Server) invitePage(w http.ResponseWriter, r *http.Request, uid string) error {
	return render(w, r, webText(requestLanguage(r), "invite.title"), struct{ URL string }{s.Config.BaseURL + "/invite/" + r.PathValue("invite")}, inviteTemplate, headerFor(r, uid))
}
