// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A paper whose HTML page is a failed LaTeXML conversion is read from its PDF.
// arXiv:2610.01494v1's page, saved as arXiv served it, holds an article whose
// one block is LaTeXML's mark of a macro it could not convert,
// \addtotheorempreheadhook, and the "[theorem]" the macro left behind. A page
// whose article's one block is LaTeXML's mark itself, with no element around
// it, is read from its PDF as well. A page whose only such mark comes before a
// body that holds none, as the page of a paper with an unconverted preamble
// macro does, is read from its HTML.
func TestAPaperWhosePageIsAFailedConversionIsReadFromItsPDF(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("testdata", "arxiv-html-2610.01494v1.html"))
	if err != nil {
		t.Fatal(err)
	}
	const id = "2610.01494"
	p := &fxPaper{
		id: id, version: 1,
		title:      "A fixture title",
		abstract:   "A fixture abstract.",
		authors:    []string{"A. Author"},
		categories: []string{"cs.LG"},
		published:  "2026-10-01T00:00:00Z", updated: "2026-10-01T00:00:00Z",
		page:     string(page),
		pdfPages: [][]string{{"A fixture title", "The first paragraph of the paper, read from its PDF."}},
	}
	s := newSession(t, p)
	s.f.path = standInPdftotext(t, `printf 'A fixture title\n\nThe first paragraph of the paper,\nread from its PDF.\n\f'`)
	col := s.landed(t, site+"/abs/"+id)
	meta := s.st.nodes[paperID(id)].GetMetadata()
	if meta["body_source"] != "pdf" {
		t.Errorf("paper metadata body_source = %q, want pdf", meta["body_source"])
	}
	for _, c := range nodesOf(col, "chunk") {
		if strings.Contains(c.GetContent(), "addtotheorempreheadhook") {
			t.Errorf("the chunk %s holds the failed conversion's error output: %q", c.GetId(), c.GetContent())
		}
	}
	if c := chunkWith(t, col, "The first paragraph of the paper"); c.GetMetadata()["heading_path"] != "page 1" {
		t.Errorf("the chunk of the PDF's first page has heading path %q, want page 1", c.GetMetadata()["heading_path"])
	}
	if want := "from pdf, since its HTML full text holds no body of the paper"; !strings.Contains(col.IncompleteReason, want) {
		t.Errorf("the collection's reason %q does not say %q", col.IncompleteReason, want)
	}
	if got := meta["license"]; got != "CC BY-NC-SA 4.0" {
		t.Errorf("paper metadata license = %q, want the page's CC BY-NC-SA 4.0", got)
	}

	// The mark as the article's own child, the block itself rather than an
	// element the block holds.
	const bare = "2610.01495"
	b := &fxPaper{
		id: bare, version: 1,
		title:      "A fixture title",
		abstract:   "A fixture abstract.",
		authors:    []string{"A. Author"},
		categories: []string{"cs.LG"},
		published:  "2026-10-01T00:00:00Z", updated: "2026-10-01T00:00:00Z",
		page:     `<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>A fixture title</title></head><body><div class="ltx_page_main"><article class="ltx_document"><span class="ltx_ERROR undefined">\addtotheorempreheadhook</span></article></div></body></html>`,
		pdfPages: [][]string{{"A fixture title", "Text of the PDF."}},
	}
	sb := newSession(t, b)
	sb.f.path = standInPdftotext(t, `printf 'A fixture title\n\nText of the PDF.\n\f'`)
	colBare := sb.landed(t, site+"/abs/"+bare)
	if got := sb.st.nodes[paperID(bare)].GetMetadata()["body_source"]; got != "pdf" {
		t.Errorf("a page whose article's one block is the ltx_ERROR element: body_source = %q, want pdf", got)
	}
	chunkWith(t, colBare, "Text of the PDF.")

	// A conversion error before a body that holds none leaves the page's body
	// read from the HTML.
	const kept = "2610.09999"
	q := &fxPaper{
		id: kept, version: 1,
		title:      "A fixture title",
		abstract:   "A fixture abstract.",
		authors:    []string{"A. Author"},
		categories: []string{"cs.LG"},
		published:  "2026-10-01T00:00:00Z", updated: "2026-10-01T00:00:00Z",
		lead:     []string{`<span class="ltx_ERROR undefined">\addtotheorempreheadhook</span>[theorem]`},
		sections: []fxSection{{number: "1", title: "Introduction", paras: []string{"The body of a page whose conversion went on past a preamble macro."}}},
		pdfPages: [][]string{{"A fixture title", "Text of the PDF."}},
	}
	sk := newSession(t, q)
	sk.f.path = standInPdftotext(t, `printf 'A fixture title\n\nText of the PDF.\n\f'`)
	colKept := sk.landed(t, site+"/abs/"+kept)
	if got := sk.st.nodes[paperID(kept)].GetMetadata()["body_source"]; got != "html" {
		t.Errorf("a page with a conversion error before its body: body_source = %q, want html", got)
	}
	chunkWith(t, colKept, "The body of a page whose conversion went on")
	if n := len(sk.f.requests("/pdf/")); n != 0 {
		t.Errorf("a page with a conversion error before its body: the run requested the PDF %d times", n)
	}
}
