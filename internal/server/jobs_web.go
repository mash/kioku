package server

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/mash/kioku/internal/model"
	"github.com/mash/kioku/internal/store"
)

func (s *Server) jobsPage(w http.ResponseWriter, r *http.Request, uid string) error {
	data := struct {
		Namespace, MaxBudget string
		Recent               []model.Job
	}{MaxBudget: fmt.Sprintf("%.2f", float64(s.Config.AgentMaxSessionCents)/100)}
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
			j.Error = strings.ReplaceAll(j.Error, project.ID, "[project]")
			data.Recent = append(data.Recent, j)
		}
		return nil
	}); err != nil {
		return err
	}
	w.Header().Set("Referrer-Policy", "same-origin")
	header := headerFor(r, uid)
	header.Namespace = data.Namespace
	return render(w, "生成ジョブ", data, jobsTemplate, header)
}
