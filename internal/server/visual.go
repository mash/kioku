package server

import (
	"bytes"
	"html/template"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/mash/kioku/internal/l10n"
	"github.com/mash/kioku/internal/source"
	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Enable only tables: GFM task lists replace the Markdown marker with an
// input element, which the sanitizer removes along with its checked state.
var wikiMarkdown = goldmark.New(goldmark.WithExtensions(extension.Table))

var wikiHTMLPolicy = func() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowStyles("text-align").MatchingEnum("left", "center", "right").OnElements("th", "td")
	p.AllowAttrs("class").Matching(regexp.MustCompile(`^table-scroll$`)).OnElements("div")
	p.AllowAttrs("tabindex").Matching(regexp.MustCompile(`^0$`)).OnElements("div")
	p.AllowAttrs("role").Matching(regexp.MustCompile(`^region$`)).OnElements("div")
	p.AllowAttrs("aria-label").Matching(regexp.MustCompile("^(" + regexp.QuoteMeta(webText(l10n.English, "wiki.table")) + "|" + regexp.QuoteMeta(webText(l10n.Japanese, "wiki.table")) + ")$")).OnElements("div")
	return p
}()

func markdownView(body, file string, files []string, lang string) template.HTML {
	var b bytes.Buffer
	if err := wikiMarkdown.Convert([]byte(source.StripFrontmatter(body)), &b); err != nil {
		return ""
	}
	safe := wikiHTMLPolicy.SanitizeBytes(b.Bytes())
	root, err := html.Parse(bytes.NewReader(safe))
	if err != nil {
		return ""
	}
	known := map[string]bool{}
	for _, f := range files {
		known[f] = true
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			for i, a := range n.Attr {
				if a.Key == "href" {
					u, err := url.Parse(a.Val)
					if err != nil {
						continue
					}
					if u.Scheme == "" && u.Host == "" && !strings.HasPrefix(u.Path, "/") && u.Path != "" {
						target := path.Clean(path.Join(path.Dir(file), u.Path))
						if known[target] {
							n.Attr[i].Val = "?file=" + url.QueryEscape(target)
							if u.Fragment != "" {
								n.Attr[i].Val += "#" + url.PathEscape(u.Fragment)
							}
						}
					}
				}
			}
			n.Attr = append(n.Attr, html.Attribute{Key: "rel", Val: "noopener noreferrer"})
		}
		for c := n.FirstChild; c != nil; {
			next := c.NextSibling
			walk(c)
			if c.Type == html.ElementNode && c.DataAtom == atom.Table {
				scroll := &html.Node{Type: html.ElementNode, DataAtom: atom.Div, Data: "div", Attr: []html.Attribute{
					{Key: "class", Val: "table-scroll"},
					{Key: "tabindex", Val: "0"},
					{Key: "role", Val: "region"},
					{Key: "aria-label", Val: webText(lang, "wiki.table")},
				}}
				n.InsertBefore(scroll, c)
				n.RemoveChild(c)
				scroll.AppendChild(c)
			}
			c = next
		}
	}
	walk(root)
	b.Reset()
	_ = html.Render(&b, root)
	// Only allow sanitized HTML.
	return template.HTML(wikiHTMLPolicy.Sanitize(b.String()))
}
