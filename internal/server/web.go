package server

import (
	"bytes"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"sort"
	"strconv"

	"github.com/mash/kioku/internal/blob"
	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
	"github.com/mash/kioku/internal/wiki"
)

type pageHeader struct {
	LoggedIn  bool
	LoginURL  string
	Namespace string
}

func headerFor(r *http.Request, uid string) pageHeader {
	returnPath := r.URL.RequestURI()
	if r.URL.Path == "/" {
		returnPath = r.URL.Query().Get("return")
	}
	target, err := authorizeReturn(returnPath)
	if err != nil {
		target = "/"
	}
	return pageHeader{LoggedIn: uid != "", LoginURL: "/?return=" + url.QueryEscape(target)}
}

func render(w http.ResponseWriter, title string, data any, page *template.Template, headers ...pageHeader) error {
	return renderStatus(w, 0, title, data, page, headers...)
}

func renderStatus(w http.ResponseWriter, status int, title string, data any, page *template.Template, headers ...pageHeader) error {
	var header *pageHeader
	if len(headers) > 0 {
		header = &headers[0]
	}
	// Finish rendering before committing the status, so template failures remain 500s.
	var output bytes.Buffer
	if err := page.Execute(&output, struct {
		Title  string
		Data   any
		Header *pageHeader
	}{title, data, header}); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status == http.StatusNotFound {
		w.Header().Set("Content-Length", strconv.Itoa(output.Len()))
	}
	if status != 0 {
		w.WriteHeader(status)
	}
	_, err := w.Write(output.Bytes())
	return err
}

func renderNotFound(w http.ResponseWriter, r *http.Request, uid string) error {
	header := headerFor(r, uid)
	if r.Pattern == "GET /{org}/{slug}/views/{view}" {
		header.LoginURL = "/"
	}
	return renderStatus(w, http.StatusNotFound, "ページが見つかりません", header, notFoundTemplate, header)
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
	return render(w, "Projects", data, homeTemplate, headerFor(r, uid))
}

func (s *Server) projectPage(w http.ResponseWriter, r *http.Request, uid string) error {
	data := struct {
		Project    model.Project
		Files      []string
		File, Body string
		Markdown   template.HTML
		Published  bool
		Selected   bool
		CanEdit    bool
		Views      []viewPageItem
		Presets    []viewPreset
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
		data.Presets = projectViewPresets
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
	data.Markdown = markdownView(data.Body, data.File, data.Files)
	views, err := s.listViewsLocked(r.Context(), data.Project.ID)
	if err != nil {
		return err
	}
	for _, view := range views {
		data.Views = append(data.Views, makeViewPageItem(view))
	}
	if data.CanEdit {
		w.Header().Set("Content-Security-Policy", pageCSP+viewSettingsCSP)
	}
	w.Header().Set("Referrer-Policy", "same-origin")
	header := headerFor(r, uid)
	header.Namespace = data.Project.Namespace
	return render(w, data.Project.Name, data, projectTemplate, header)
}

func (s *Server) invitePage(w http.ResponseWriter, r *http.Request, uid string) error {
	return render(w, "Invitation", struct{ URL string }{s.Config.BaseURL + "/invite/" + r.PathValue("invite")}, inviteTemplate, headerFor(r, uid))
}
