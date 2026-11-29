package cli

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func fetchTestRunDir(t *testing.T, sourceURL string) string {
	t.Helper()
	a := projectEntryApp(t)
	lock, err := acquireCaptureLock(a.captureLockPath(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir, err := a.prepareCaptureTmp(lock.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.saveCaptureSnapshot(lock.Token, []queueRow{{Date: "2026-11-29", Source: sourceURL, State: queueQueued}}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func fetchTestLines(t *testing.T, transport http.RoundTripper, rawURL, dir, out string) []string {
	t.Helper()
	var stdout bytes.Buffer
	if err := fetchURL(t.Context(), transport, rawURL, dir, out, &stdout); err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
}

func TestCaptureFetchConvertsHTML(t *testing.T) {
	const fixture = `<!doctype html>
<html><head>
<title> Workflow &amp; API
Documentation </title></head>
<body>
<article>DROP_OUTSIDE_ARTICLE</article>
<h1>DROP_OUTSIDE_HEADING</h1>
<main>
<header><h1 id="workflow">Workflow API</h1></header><nav>DROP_NAV</nav>
<p>Some      paragraph text. <a href="../actions">Actions</a>
<a href="#workflow">Overview</a></p>
<ul><li>One item</li><li>Two items</li></ul>
<pre><code class="language-go">func main() {

    run()
}
</code></pre>
<table><tr><th>Method</th><th>Result</th></tr><tr><td>GET</td><td>OK</td></tr></table>
<script>DROP_SCRIPT</script><style>DROP_STYLE</style><noscript>DROP_NOSCRIPT</noscript>
<svg><title>DROP_SVG</title></svg><footer><p>Article footer.</p></footer>
<template>DROP_TEMPLATE</template><iframe>DROP_IFRAME</iframe>
<aside><p>Supplemental details.</p></aside>
<h2><button>返品期限はいつですか？</button></h2><p>30日</p>
<form><label>Field label.</label><select><option>DROP_OPTION</option></select><p>Form context.</p></form>
<p>Last paragraph.</p>
</main>
</body></html>`
	const original = "https://example.com/start.pdf"
	dir := fetchTestRunDir(t, original)
	redirected := 0
	transport := fetchTestTransport(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start.pdf" {
			http.Redirect(w, r, "/docs/rest/workflow?version=1", http.StatusFound)
			return
		}
		redirected++
		w.Header().Set("Content-Type", "Text/HTML; charset=utf-8")
		w.Header().Set("Last-Modified", "Wed, 18 Nov 2026 03:04:05 GMT")
		_, _ = fmt.Fprint(w, fixture)
	})
	for i, extension := range []string{".raw", ".html", ".pdf", ""} {
		base := fmt.Sprintf("input-%d", i)
		out := base + extension
		lines := fetchTestLines(t, transport, original, dir, out)
		wantPath := filepath.Join(dir, base+".md")
		if len(lines) != 4 || lines[0] != wantPath || !strings.HasPrefix(lines[1], "fetched_at: ") ||
			lines[2] != "last_modified: 2026-11-18T03:04:05Z" || lines[3] != "title: Workflow & API Documentation" {
			t.Fatalf("unexpected stdout: %q", lines)
		}
		if _, err := os.Stat(wantPath); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, out)); !os.IsNotExist(err) {
			t.Fatalf("unexpected file at the original --out path: %v", err)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "input-0.md"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(data)
	if !strings.HasPrefix(body, "# Workflow API\n") || strings.Contains(body, "DROP_") || strings.Contains(body, "\n\n\n") {
		t.Fatalf("unexpected content or whitespace in %q", body)
	}
	for _, want := range []string{
		"Some paragraph text.", "[Actions](https://example.com/docs/actions)",
		"[Overview](https://example.com/docs/rest/workflow?version=1#workflow)", "- One item\n- Two items",
		"```go\nfunc main() {\n\n    run()\n}\n```", "| Method | Result |\n|---|---|\n| GET | OK |",
		"## 返品期限はいつですか？\n\n30日",
		"Article footer.", "Supplemental details.", "Field label.", "Form context.", "Last paragraph.",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %q", want, body)
		}
	}
	if redirected != 4 {
		t.Fatalf("got %d redirected requests", redirected)
	}
}

func TestCaptureFetchHTMLFallbackAndCharset(t *testing.T) {
	const origin = "https://example.com/page"
	dir := fetchTestRunDir(t, origin)
	for _, tc := range []struct {
		name, contentType, body, markdown, title string
	}{
		{
			"article", "application/xhtml+xml",
			`<html xmlns="http://www.w3.org/1999/xhtml"><body><aside>Outside article</aside>
<article><header><h1>Article <em>title</em></h1></header><p>Article body</p></article></body></html>`,
			"# Article *title*\n\nArticle body", "Article title",
		},
		{
			"multiple_articles", "text/html",
			`<header>Page header</header><p>Release notes</p>
<article><header><h2>First</h2></header><p>One</p></article>
<article><h2>Second</h2><footer><p>Two</p></footer></article><footer>Page footer</footer>`,
			"Release notes\n\n## First\n\nOne\n\n## Second\n\nTwo", "",
		},
		{
			"base_href", "text/html",
			`<head><base target="_blank"><base href="assets/"><base href="/ignored/"></head><a href="readme">Read</a>`,
			"[Read](https://example.com/assets/readme)", "",
		},
		{"missing_content_type", "", "<!doctype html><h1>Sniffed</h1>", "# Sniffed", "Sniffed"},
		{"heading_with_break", "text/html", "<h1>Release<br>notes</h1>", "# Release notes", "Release notes"},
		{
			"anchor_without_href", "text/html; charset=utf-8",
			`<h2><a id="intro">はじめに</a></h2><p><a href="">Same page</a></p>`,
			"## はじめに\n\n[Same page](https://example.com/page)", "",
		},
		{
			"title_at_limit", "text/html; charset=utf-8",
			"<title>" + strings.Repeat("界", 298) + " \n\t 界</title><p>Body</p>",
			"Body", strings.Repeat("界", 298) + " 界",
		},
		{
			"title_over_limit", "text/html; charset=utf-8",
			"<title>" + strings.Repeat("界", 301) + "</title><h1>Body title</h1>",
			"# Body title", "Body title",
		},
		{
			"heading_over_limit", "text/html; charset=utf-8",
			"<h1>" + strings.Repeat("界", 301) + "</h1>", "# " + strings.Repeat("界", 301), "",
		},
		{
			"title_controls", "text/html; charset=utf-8",
			"<title>Hello\t\x1b[31mworld\x1b[0m\u009b</title><p>Body</p>", "Body", "Hello [31mworld[0m",
		},
		{
			"body", "text/html; charset=windows-1252",
			"<html><head><title> </title></head><body><nav>Outside body content</nav><h1>Caf\xe9</h1><p>Prix: \x80</p></body></html>",
			"# Café\n\nPrix: €", "Café",
		},
		{
			"malformed_utf8", "text/html; charset=utf-8",
			"<h1>Caf\xff</h1><p>Text\xff</p>", "# Caf�\n\nText�", "Caf�",
		},
		{
			"no_title", "text/html",
			"<p>Only text</p>", "Only text", "",
		},
		{"empty", "text/html", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := fetchTestTransport(func(w http.ResponseWriter, r *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				w.WriteHeader(http.StatusOK) // Keep the recorder from filling in a missing Content-Type.
				_, _ = fmt.Fprint(w, tc.body)
			})
			lines := fetchTestLines(t, transport, origin, dir, tc.name+".raw")
			path := filepath.Join(dir, tc.name+".md")
			want := 2
			if tc.title != "" {
				want = 3
			}
			if len(lines) != want || (tc.title != "" && lines[2] != "title: "+tc.title) {
				t.Fatalf("unexpected stdout: %q", lines)
			}
			if lines[0] != path || !strings.HasPrefix(lines[1], "fetched_at: ") {
				t.Fatalf("unexpected stdout: %q", lines)
			}
			data, err := os.ReadFile(path)
			if err != nil || !utf8.Valid(data) || string(data) != tc.markdown {
				t.Fatalf("Markdown = %q, err = %v; want %q", data, err, tc.markdown)
			}
		})
	}
}

func TestCaptureHTMLFlattensOversizedTables(t *testing.T) {
	for _, tc := range []struct{ name, rows, want string }{
		{
			"ragged", `<tr>` + strings.Repeat(`<td colspan="100">Wide</td>`, 4) + `</tr>` +
				strings.Repeat(`<tr><td>Short</td></tr>`, 250),
			"Wide | Wide | Wide | Wide" + strings.Repeat("\n\nShort", 250),
		},
		{
			"rowspan_extension", `<tr><th rowspan="201" colspan="500"><em>Left</em></th><td>Right</td></tr>`,
			"Left | Right",
		},
		{
			"overlapping_rowspans", `<tr><td rowspan="251" colspan="200">Top</td></tr>` +
				`<tr><td rowspan="251" colspan="200">Bottom</td></tr>`, "Top\n\nBottom",
		},
		{
			"nested", `<tr><th>Outer</th></tr><tr><td><table><tr><td rowspan="201" colspan="500">Nested</td>` +
				`<td>Keep</td></tr></table></td></tr>`, "| Outer |\n|---|\n| Nested \\| Keep |",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			markdown, _, err := captureHTMLToMarkdown([]byte("<table>"+tc.rows+"</table>"), "text/html",
				&url.URL{Scheme: "https", Host: "example.com"})
			if err != nil || string(markdown) != tc.want {
				t.Fatalf("unexpected conversion (%d bytes), err = %v", len(markdown), err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("table conversion took %s", elapsed)
			}
		})
	}
}

func TestCaptureHTMLKeepsTableAtCellLimit(t *testing.T) {
	const fixture = `<table><tr><th rowspan="200" colspan="500">Wide</th></tr></table>`
	markdown, _, err := captureHTMLToMarkdown([]byte(fixture), "text/html",
		&url.URL{Scheme: "https", Host: "example.com"})
	if err != nil || !bytes.HasPrefix(markdown, []byte("| Wide |")) || bytes.Count(markdown, []byte("\n")) != 200 {
		t.Fatalf("unexpected conversion (%d bytes), err = %v", len(markdown), err)
	}
}

func TestCaptureFetchLeavesNonHTMLUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name, path, contentType, out, filename, body string
	}{
		{"plain", "/download", "text/plain; charset=windows-1252", "input.raw", "input.txt", "<p>Caf\xe9</p>\r\n"},
		{"json", "/download", "application/json", "input.raw", "input.raw", "{\"value\": \"<html>\"}\n\n"},
		{"html_suffix_only", "/index.html", "text/plain", "input.raw", "input.html", "<h1>Not HTML</h1>"},
		{"specified_extension", "/index.html", "text/markdown", "input.custom", "input.custom", "# Heading\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin := "https://example.com" + tc.path
			dir := fetchTestRunDir(t, origin)
			transport := fetchTestTransport(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				_, _ = fmt.Fprint(w, tc.body)
			})
			lines := fetchTestLines(t, transport, origin, dir, tc.out)
			path := filepath.Join(dir, tc.filename)
			if len(lines) != 2 || lines[0] != path || !strings.HasPrefix(lines[1], "fetched_at: ") {
				t.Fatalf("unexpected stdout: %q", lines)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != tc.body {
				t.Fatalf("file bytes = %q, err = %v; want %q", data, err, tc.body)
			}
		})
	}
}
