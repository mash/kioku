package cli

import "github.com/mash/kioku/internal/model"

func (a *App) fetchProjectList() ([]model.ProjectEntry, error) {
	if a.accountProjects != nil {
		return a.accountProjects, nil
	}
	var list []model.ProjectEntry
	_, err := a.request("GET", "/api/projects", nil, &list)
	return list, err
}

func findProject(list []model.ProjectEntry, namespace string) *model.ProjectEntry {
	for i := range list {
		if list[i].Namespace == namespace {
			return &list[i]
		}
	}
	return nil
}

func (a *App) list() error {
	if len(a.accounts) > 1 {
		return a.aggregateAccounts("/api/projects")
	}
	list, err := a.fetchProjectList()
	if err != nil {
		return err
	}
	if err := a.projectEntryResult(a.updateGeneralFlags(list), "the next project list will refresh the General flag"); err != nil {
		return err
	}
	return a.print(projectRows(list))
}

func projectRows(list []model.ProjectEntry) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		entry := map[string]any{"namespace": p.Namespace, "name": p.Name}
		if p.General {
			entry["general"] = true
		}
		out = append(out, entry)
	}
	return out
}
