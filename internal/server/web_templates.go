package server

import (
	"embed"
	"html/template"
)

//go:embed templates/*.html styles/*.css scripts/*.js
var webFiles embed.FS

var (
	pageShell = template.Must(template.ParseFS(webFiles, "templates/shell.html", "styles/*.css", "scripts/*.js"))

	homeTemplate              = parseWebPage("home")
	projectTemplate           = parseWebPage("project")
	jobsTemplate              = parseWebPage("jobs")
	viewTemplate              = parseWebPage("view")
	inviteTemplate            = parseWebPage("invite")
	notFoundTemplate          = parseWebPage("not-found")
	generationStartedTemplate = parseWebPage("generation-started")
	signupTemplate            = parseWebPage("signup")
	connectorConsentTemplate  = parseWebPage("connector-consent")
	messageTemplate           = parseWebPage("message")
)

func parseWebPage(name string) *template.Template {
	page := template.Must(pageShell.Clone())
	return template.Must(page.ParseFS(webFiles, "templates/"+name+".html"))
}
