package cli

import (
	"bytes"
	"iter"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/html/charset"
)

func captureHTMLToMarkdown(data []byte, contentType string, responseURL *url.URL) ([]byte, string, error) {
	if len(data) == 0 {
		return nil, "", nil
	}
	reader, err := charset.NewReader(bytes.NewReader(data), contentType)
	if err != nil {
		return nil, "", err
	}
	doc, err := html.Parse(reader)
	if err != nil {
		return nil, "", err
	}
	root := captureHTMLRoot(doc)
	linkBase := captureHTMLBase(doc, responseURL)
	pruneCaptureHTML(root, false)

	var title string
	if head := firstCaptureElement(doc, atom.Head); head != nil {
		title = captureElementTitle(firstCaptureElement(head, atom.Title))
	}
	if title == "" {
		title = captureElementTitle(firstCaptureElement(root, atom.H1))
	}
	boundCaptureHTMLTables(root)

	// The base plugin collapses layout whitespace without modifying code block indentation.
	conv := converter.NewConverter(converter.WithPlugins(
		base.NewBasePlugin(),
		commonmark.NewCommonmarkPlugin(),
		table.NewTablePlugin(
			table.WithCellPaddingBehavior(table.CellPaddingBehaviorMinimal),
			table.WithHeaderPromotion(true),
			table.WithNewlineBehavior(table.NewlineBehaviorPreserve),
		),
	))
	markdown, err := conv.ConvertNode(root, converter.WithDomain(linkBase.String()))
	return bytes.ToValidUTF8(markdown, []byte("\uFFFD")), title, err
}

func captureHTMLRoot(doc *html.Node) *html.Node {
	if main := firstCaptureElement(doc, atom.Main); main != nil {
		return main
	}
	var article *html.Node
	for node := range doc.Descendants() {
		if node.Type == html.ElementNode && node.DataAtom == atom.Article {
			if article != nil {
				article = nil
				break
			}
			article = node
		}
	}
	if article != nil {
		return article
	}
	if body := firstCaptureElement(doc, atom.Body); body != nil {
		return body
	}
	return doc
}

func captureHTMLBase(doc *html.Node, responseURL *url.URL) *url.URL {
	for node := range doc.Descendants() {
		if node.Type == html.ElementNode && node.DataAtom == atom.Base {
			for _, attr := range node.Attr {
				if attr.Key == "href" {
					if base, err := responseURL.Parse(strings.TrimSpace(attr.Val)); err == nil {
						return base
					}
					return responseURL
				}
			}
		}
	}
	return responseURL
}

func pruneCaptureHTML(parent *html.Node, inContent bool) {
	inContent = inContent || parent.DataAtom == atom.Main || parent.DataAtom == atom.Article
	for node := parent.FirstChild; node != nil; {
		next := node.NextSibling
		switch node.DataAtom {
		case atom.Script, atom.Style, atom.Noscript, atom.Svg, atom.Nav,
			atom.Template, atom.Iframe, atom.Input, atom.Select, atom.Textarea:
			parent.RemoveChild(node)
		case atom.A, atom.Button:
			pruneCaptureHTML(node, inContent)
			if node.DataAtom == atom.A {
				hasHref := false
				for _, attr := range node.Attr {
					if attr.Key == "href" {
						hasHref = true
						break
					}
				}
				if hasHref {
					break
				}
			}
			for child := node.FirstChild; child != nil; child = node.FirstChild {
				node.RemoveChild(child)
				parent.InsertBefore(child, node)
			}
			parent.RemoveChild(node)
		case atom.Header, atom.Footer:
			if !inContent {
				parent.RemoveChild(node)
				break
			}
			fallthrough
		default:
			pruneCaptureHTML(node, inContent)
		}
		node = next
	}
}

const maxCaptureTableCells = 100000

func boundCaptureHTMLTables(parent *html.Node) {
	for node := parent.FirstChild; node != nil; {
		next := node.NextSibling
		boundCaptureHTMLTables(node)
		if node.DataAtom == atom.Table {
			rows, headerIndex := captureTableRows(node)
			if captureTableTooLarge(rows, headerIndex) {
				for _, row := range rows {
					var cells []string
					for cell := range captureTableCells(row) {
						cells = append(cells, strings.TrimSpace(captureElementText(cell, "")))
					}
					p := &html.Node{Type: html.ElementNode, DataAtom: atom.P, Data: "p"}
					p.AppendChild(&html.Node{Type: html.TextNode, Data: strings.Join(cells, " | ")})
					parent.InsertBefore(p, node)
				}
				parent.RemoveChild(node)
			}
		}
		node = next
	}
}

func captureTableRows(table *html.Node) ([]*html.Node, int) {
	var rows []*html.Node
	headerIndex, seenHead := -1, false
	for child := range table.ChildNodes() {
		switch child.DataAtom {
		case atom.Tr:
			rows = append(rows, child)
		case atom.Thead, atom.Tbody, atom.Tfoot:
			for row := range child.ChildNodes() {
				if row.DataAtom == atom.Tr {
					if child.DataAtom == atom.Thead && !seenHead && headerIndex < 0 {
						headerIndex = len(rows)
					}
					rows = append(rows, row)
				}
			}
			seenHead = seenHead || child.DataAtom == atom.Thead
		}
	}
	if headerIndex < 0 {
		for i, row := range rows {
			for cell := range row.ChildNodes() {
				if cell.DataAtom == atom.Th {
					return rows, i
				}
			}
		}
	}
	return rows, max(0, headerIndex)
}

func captureTableCells(row *html.Node) iter.Seq[*html.Node] {
	return func(yield func(*html.Node) bool) {
		for cell := range row.ChildNodes() {
			if (cell.DataAtom == atom.Td || cell.DataAtom == atom.Th) && !yield(cell) {
				return
			}
		}
	}
}

func captureTableTooLarge(rows []*html.Node, headerIndex int) bool {
	height, width, occupied := len(rows), 0, 0
	hasRowspan := false
	for i := range rows {
		columns := 0
		for cell := range captureTableCells(captureTableRow(rows, headerIndex, i)) {
			rowspan, colspan := captureTableSpan(cell, "rowspan"), captureTableSpan(cell, "colspan")
			if colspan > (maxCaptureTableCells-occupied)/rowspan {
				return true
			}
			occupied += rowspan * colspan
			columns += colspan
			height = max(height, i+rowspan)
			width = max(width, columns)
			if width > maxCaptureTableCells/height {
				return true
			}
			hasRowspan = hasRowspan || rowspan > 1
		}
	}
	if !hasRowspan {
		return false
	}

	// The plugin applies rowspans from bottom to top, inserting cells into later
	// rows. Track only their widths, not the grid or individual insertions.
	widths := make([]int, height)
	for i := len(rows) - 1; i >= 0; i-- {
		column := 0
		for cell := range captureTableCells(captureTableRow(rows, headerIndex, i)) {
			rowspan, colspan := captureTableSpan(cell, "rowspan"), captureTableSpan(cell, "colspan")
			widths[i] += colspan
			for y := i + 1; y < i+rowspan; y++ {
				widths[y] = max(widths[y], column) + colspan
				if widths[y] > maxCaptureTableCells/height {
					return true
				}
			}
			column++
		}
	}
	return false
}

func captureTableRow(rows []*html.Node, headerIndex, i int) *html.Node {
	// The plugin moves its chosen header to the front before expanding spans.
	if i == 0 {
		return rows[headerIndex]
	}
	if i <= headerIndex {
		return rows[i-1]
	}
	return rows[i]
}

func captureTableSpan(cell *html.Node, key string) int {
	for _, attr := range cell.Attr {
		if attr.Key == key {
			if span, err := strconv.Atoi(attr.Val); err == nil && span > 0 {
				return min(span, maxCaptureTableCells+1)
			}
			break
		}
	}
	return 1
}

func firstCaptureElement(root *html.Node, tag atom.Atom) *html.Node {
	for node := range root.Descendants() {
		if node.Type == html.ElementNode && node.DataAtom == tag {
			return node
		}
	}
	return nil
}

func captureElementTitle(node *html.Node) string {
	if node == nil {
		return ""
	}
	// Keep untrusted page text on one stdout line.
	title := strings.Join(strings.Fields(strings.ToValidUTF8(captureElementText(node, " "), "\uFFFD")), " ")
	title = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, title))
	if utf8.RuneCountInString(title) > 300 {
		return ""
	}
	return title
}

func captureElementText(node *html.Node, lineBreak string) string {
	var text strings.Builder
	for child := range node.Descendants() {
		if child.Type == html.TextNode {
			text.WriteString(child.Data)
		} else if child.Type == html.ElementNode && child.DataAtom == atom.Br {
			text.WriteString(lineBreak)
		}
	}
	return text.String()
}
