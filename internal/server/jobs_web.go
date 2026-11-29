package server

import (
	"net/http"
	"strings"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

func (s *Server) jobsPage(w http.ResponseWriter, r *http.Request, uid string) error {
	lang := requestLanguage(r)
	data := struct {
		Namespace string
		Recent    []model.Job
	}{}
	if err := s.Store.Read(r.Context(), func(q *store.Queries) error {
		project, err := namespaceProject(q, r.PathValue("org"), r.PathValue("slug"), uid)
		if err != nil {
			return err
		}
		data.Namespace = project.Namespace
		rows, err := q.RecentGenerationJobs(project.ID, 5)
		if err != nil {
			return err
		}
		for _, j := range jobProjections(rows) {
			j.Error = webCatalog.Diagnostic(lang, strings.ReplaceAll(j.Error, project.ID, "[project]"))
			j.Status = webStatus(lang, "job.status.", j.Status)
			data.Recent = append(data.Recent, j)
		}
		return nil
	}); err != nil {
		return err
	}
	w.Header().Set("Referrer-Policy", "same-origin")
	header := headerFor(r, uid)
	header.Namespace = data.Namespace
	return render(w, r, webText(lang, "jobs.title"), data, jobsTemplate, header)
}
