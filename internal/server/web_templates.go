package server

import (
	"embed"
	"html/template"

	"github.com/mash/kioku/internal/l10n"
)

//go:embed templates/*.html styles/*.css scripts/*.js locales/*.json
var webFiles embed.FS

var (
	webCatalog = l10n.MustLoadCatalog(webFiles, "locales")
	webAssets  = loadWebLocaleAssets()
	pageShell  = template.Must(template.New("shell.html").Funcs(template.FuncMap{
		"msg":          webText,
		"arg":          webArg,
		"countPattern": func(lang string) string { return webAssets[lang].countPattern },
		"formErrors":   func(lang string) string { return webAssets[lang].formErrors },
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

type webLocaleAssets struct {
	countPattern, formErrors string
}

func loadWebLocaleAssets() map[string]webLocaleAssets {
	assets := make(map[string]webLocaleAssets, 2)
	for _, lang := range []string{l10n.English, l10n.Japanese} {
		assets[lang] = webLocaleAssets{
			countPattern: webText(lang, "consent.selected_count", map[string]any{"Selected": "{selected}", "Total": "{total}"}),
			formErrors:   buildWebFormErrors(lang),
		}
	}
	return assets
}

func parseWebPage(name string) *template.Template {
	page := template.Must(pageShell.Clone())
	return template.Must(page.ParseFS(webFiles, "templates/"+name+".html"))
}

func webArg(key, value string) map[string]any { return map[string]any{key: value} }

func webStatus(lang, prefix, status string) string {
	return webCatalog.TextOr(lang, prefix+".status."+status, status)
}

func webText(lang, key string, args ...map[string]any) string {
	var values map[string]any
	if len(args) > 0 {
		values = args[0]
	}
	return webCatalog.MustRender(lang, key, values)
}
