// SPDX-License-Identifier: Apache-2.0

// Package paperhtml reads arXiv's HTML full text, which LaTeXML writes: the
// body's text as blocks under their section headings, the license, the
// references and the authors' affiliations.
package paperhtml

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

// Block is the text of one element of the body, whitespace folded, under the
// headings of the sections that hold it, outermost first. A block directly in
// the article, outside every section, has the heading path ["Body"].
type Block struct {
	HeadingPath []string
	Text        string
}

// Document is what Parse reads from one page: the license the page names
// (empty when it names none), the body's blocks in document order, one string
// per reference of the bibliography (its text, then the address of each of
// its links), and every affiliation candidate the authors' contacts give, in
// document order.
type Document struct {
	License      string
	Blocks       []Block
	References   []string
	Affiliations []string
	// failedBlocks counts the blocks that hold a conversion error.
	failedBlocks int
}

// conversionError is the class LaTeXML gives the element it writes in place
// of a construct it could not convert.
const conversionError = "ltx_ERROR"

// skippedClasses mark elements whose text is not body text. The authors and
// the bibliography are read for affiliations and references instead.
var skippedClasses = []string{"ltx_title_document", "ltx_authors", "ltx_abstract", "ltx_bibliography", "ltx_TOC", "ltx_pagination"}

// skippedTags are elements whose content is never text.
var skippedTags = []string{"script", "style", "svg"}

// sectionClasses mark the elements that open a heading level.
var sectionClasses = []string{"ltx_section", "ltx_appendix", "ltx_subsection", "ltx_subsubsection", "ltx_paragraph", "ltx_subparagraph"}

// includedPDF matches the text LaTeXML writes in place of a PDF the source
// includes with pdfpages: "See pages <pages> of <file>".
var includedPDF = regexp.MustCompile(`^See pages .+ of \S+$`)

// Parse reads doc, a page of UTF-8 HTML. The body is the first article
// element of class ltx_document; a page with none is an error. When every
// block of the body holds an element of class ltx_ERROR, as the page of a
// failed conversion does, the Document holds no block.
func Parse(doc []byte) (Document, error) {
	root, err := html.Parse(bytes.NewReader(doc))
	if err != nil {
		return Document{}, fmt.Errorf("parsing the page: %w", err)
	}
	article := find(root, func(n *html.Node) bool { return n.Data == "article" && hasClass(n, "ltx_document") })
	if article == nil {
		return Document{}, errors.New("the page holds no article of class ltx_document, which is how LaTeXML writes a paper's full text")
	}
	var d Document
	if license := find(root, func(n *html.Node) bool { return attr(n, "id") == "license-tr" }); license != nil {
		d.License = strings.TrimSpace(strings.TrimPrefix(text(license), "License:"))
	}
	d.container(article, nil, nil)
	if d.failedBlocks == len(d.Blocks) {
		d.Blocks = nil
	}
	return d, nil
}

// container reads the children of n, an article or a section, whose heading
// is the child heading and whose blocks have the heading path path (["Body"]
// when path is empty).
func (d *Document) container(n *html.Node, path []string, heading *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c == heading:
		case c.Type == html.ElementNode && hasClass(c, "ltx_authors"):
			d.affiliations(c)
		case c.Type == html.ElementNode && hasClass(c, "ltx_bibliography"):
			d.references(c)
		case c.Type == html.ElementNode && isSection(c):
			d.section(c, path)
		case c.Type == html.ElementNode || c.Type == html.TextNode:
			d.block(c, path)
		}
	}
}

// section reads s, a section element under the heading path path.
func (d *Document) section(s *html.Node, path []string) {
	heading := firstChild(s, func(n *html.Node) bool { return hasClass(n, "ltx_title") })
	inner := path
	if heading != nil {
		if title := text(heading); title != "" {
			inner = append(slices.Clip(path), title)
		}
	}
	d.container(s, inner, heading)
}

// block adds the text of n as a block under path, when it has any and is not
// LaTeXML's stand-in for an included PDF (includedPDF), and counts it in
// failedBlocks when n is or holds an element of class ltx_ERROR.
func (d *Document) block(n *html.Node, path []string) {
	t := text(n)
	if t == "" || includedPDF.MatchString(t) {
		return
	}
	if len(path) == 0 {
		path = []string{"Body"}
	}
	d.Blocks = append(d.Blocks, Block{HeadingPath: path, Text: t})
	isError := func(m *html.Node) bool { return hasClass(m, conversionError) }
	if isError(n) || find(n, isError) != nil {
		d.failedBlocks++
	}
}

// references adds one string per element of class ltx_bibitem in bib.
func (d *Document) references(bib *html.Node) {
	each(bib, func(n *html.Node) bool { return hasClass(n, "ltx_bibitem") }, func(item *html.Node) {
		parts := []string{text(item)}
		each(item, func(n *html.Node) bool { return n.Data == "a" && attr(n, "href") != "" }, func(a *html.Node) {
			parts = append(parts, attr(a, "href"))
		})
		d.References = append(d.References, strings.Join(parts, " "))
	})
}

// affiliations adds the candidates of every affiliation contact in authors.
func (d *Document) affiliations(authors *html.Node) {
	isAffiliation := func(n *html.Node) bool { return hasClass(n, "ltx_contact") && hasClass(n, "ltx_role_affiliation") }
	each(authors, isAffiliation, func(contact *html.Node) {
		var c candidates
		c.read(contact)
		for _, line := range append(c.lines, c.current.String()) {
			for part := range strings.SplitSeq(line, ";") {
				if p := fold(part); p != "" {
					d.Affiliations = append(d.Affiliations, p)
				}
			}
		}
	})
}

// candidates gathers the lines of one affiliation contact: its text, without
// its contact name, its sup elements and its elements of class
// ltx_font_typewriter, cut at each br element.
type candidates struct {
	lines   []string
	current strings.Builder
}

func (c *candidates) read(n *html.Node) {
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		switch {
		case ch.Type == html.TextNode:
			c.current.WriteString(ch.Data)
		case ch.Type != html.ElementNode, ch.Data == "sup", hasClass(ch, "ltx_contact_name"), hasClass(ch, "ltx_font_typewriter"):
		case ch.Data == "br":
			c.lines = append(c.lines, c.current.String())
			c.current.Reset()
		default:
			c.read(ch)
		}
	}
}

// text is the text of n with whitespace runs folded to one space: its text
// nodes in order, the alttext of each math element in place of the math's own
// text, and nothing of a skipped element.
func text(n *html.Node) string {
	var b strings.Builder
	writeText(&b, n)
	return fold(b.String())
}

func writeText(b *strings.Builder, n *html.Node) {
	switch {
	case n.Type == html.TextNode:
		b.WriteString(n.Data)
	case n.Type != html.ElementNode || isSkipped(n):
	case n.Data == "math":
		b.WriteString(attr(n, "alttext"))
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			writeText(b, c)
		}
	}
}

// isSkipped reports whether n's text is not body text.
func isSkipped(n *html.Node) bool {
	if slices.Contains(skippedTags, n.Data) {
		return true
	}
	return slices.ContainsFunc(skippedClasses, func(class string) bool { return hasClass(n, class) })
}

// isSection reports whether n opens a heading level.
func isSection(n *html.Node) bool {
	return n.Data == "section" && slices.ContainsFunc(sectionClasses, func(class string) bool { return hasClass(n, class) })
}

// find is the first element under root, in document order, that match
// accepts; nil when there is none.
func find(root *html.Node, match func(*html.Node) bool) *html.Node {
	for n := range root.Descendants() {
		if n.Type == html.ElementNode && match(n) {
			return n
		}
	}
	return nil
}

// each calls do with every element under root, in document order, that match
// accepts, and does not look inside one it called do with.
func each(root *html.Node, match func(*html.Node) bool, do func(*html.Node)) {
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		if match(c) {
			do(c)
			continue
		}
		each(c, match, do)
	}
}

// firstChild is n's first child element that match accepts; nil when none.
func firstChild(n *html.Node, match func(*html.Node) bool) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && match(c) {
			return c
		}
	}
	return nil
}

// hasClass reports whether n's class attribute lists class.
func hasClass(n *html.Node, class string) bool {
	for c := range strings.FieldsSeq(attr(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}

// attr is the value of n's attribute key, empty when n has none.
func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// fold is s with each whitespace run folded to one space and the ends trimmed.
func fold(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
