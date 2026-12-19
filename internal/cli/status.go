package cli

import "errors"

func (a *App) status() error {
	if err := a.ensureProject(); err != nil {
		return err
	}
	result := map[string]any{"namespace": a.Config.Namespace, "server": a.Config.Server}
	serverError := func(err error) error {
		result["server_error"] = err.Error()
		return errors.Join(err, a.print(result))
	}
	if err := a.selectCredential(false); err != nil {
		return serverError(err)
	}
	projects, err := a.fetchProjectList()
	if err != nil {
		return serverError(err)
	}
	p := findProject(projects, a.Config.Namespace)
	if p == nil {
		return serverError(errors.New("project no longer accessible"))
	}
	result["source_revision"] = p.SourceRevision
	result["analysis_pending"] = p.AnalysisPending
	if !p.NextGenerateAt.IsZero() {
		result["next_generate_at"] = p.NextGenerateAt
	}
	result["inbox_count"] = p.InboxCount
	result["remote_revision"] = p.Revision
	result["wiki_updated_at"] = p.WikiUpdatedAt
	return a.print(result)
}
