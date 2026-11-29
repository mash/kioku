package server

import (
	"embed"
	"html/template"

	"github.com/mash/kioku/internal/l10n"
)

//go:embed templates/*.html styles/*.css scripts/*.js locales/*.json
var webFiles embed.FS

var (
	webCatalog = loadWebCatalog()
	pageShell  = template.Must(template.New("shell.html").Funcs(template.FuncMap{
		"msg": webText,
		"arg": webArg,
		"countPattern": func(lang string) string {
			return webText(lang, "consent.selected_count", map[string]any{"Selected": "{selected}", "Total": "{total}"})
		},
		"formErrors": webFormErrors,
	}).ParseFS(webFiles, "templates/shell.html", "styles/*.css", "scripts/*.js"))

	homeTemplate             = parseWebPage("home")
	projectTemplate          = parseWebPage("project")
	jobsTemplate             = parseWebPage("jobs")
	viewTemplate             = parseWebPage("view")
	inviteTemplate           = parseWebPage("invite")
	notFoundTemplate         = parseWebPage("not-found")
	signupTemplate           = parseWebPage("signup")
	connectorConsentTemplate = parseWebPage("connector-consent")
	messageTemplate          = parseWebPage("message")
)

func parseWebPage(name string) *template.Template {
	page := template.Must(pageShell.Clone())
	return template.Must(page.ParseFS(webFiles, "templates/"+name+".html"))
}

func loadWebCatalog() *l10n.Catalog {
	c, err := l10n.LoadCatalog(webFiles, "locales")
	if err != nil {
		panic(err)
	}
	return c
}

func webArg(key, value string) map[string]any { return map[string]any{key: value} }

func webText(lang, key string, args ...map[string]any) string {
	var values map[string]any
	if len(args) > 0 {
		values = args[0]
	}
	text, err := webCatalog.Render(lang, key, values)
	if err != nil {
		panic(err)
	}
	return text
}
