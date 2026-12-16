// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"bytes"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fixture_test.go — a local stand-in for arXiv: the API's Atom answer, the
// HTML full text in LaTeXML's markup and the PDF, each rendered from the
// papers the fixture holds, with a log of every request.

// fxSection is one section of a fixture paper: its heading as LaTeXML prints
// it (number and title), its paragraphs, and its subsections.
type fxSection struct {
	number, title string
	paras         []string
	subs          []fxSection
}

// fxPaper is one paper arXiv holds.
type fxPaper struct {
	id       string // without version: 2606.22417, hep-th/9901001
	version  int
	title    string
	abstract string
	authors  []string
	// affiliations is, per author name, the bodies of the affiliation contacts
	// LaTeXML prints under that author, as HTML.
	affiliations map[string][]string
	categories   []string // the first is the primary
	published    string
	updated      string
	doi          string
	journalRef   string
	comment      string
	license      string
	lead         []string // paragraphs before the first section
	sections     []fxSection
	refs         []string // each reference's HTML, as LaTeXML prints a bibitem's body
	noHTML       bool     // arXiv has no HTML full text: /html answers 404
	htmlStatus   int      // when set, /html answers this status
	notLaTeXML   bool     // /html answers 200 with a page that holds no ltx_document article
	page         string   // when set, /html answers 200 with this page as it is
	pdfPages     [][]string
}

// fxRequest is one request the fixture received, and when it arrived.
type fxRequest struct {
	Path, Query, UserAgent string
	At                     time.Time
}

type fixture struct {
	// path, when set, is the PATH the program runs with: a directory holding
	// the pdftotext a row wants the program to find, or holding nothing.
	path   string
	server *httptest.Server
	mu     sync.Mutex
	papers map[string]*fxPaper
	log    []fxRequest
	// hold, when set, is called with each request once it is logged, and the
	// request is answered when it returns.
	hold func(fxRequest)
}

func newFixture(t *testing.T, papers ...*fxPaper) *fixture {
	t.Helper()
	f := &fixture{papers: map[string]*fxPaper{}}
	for _, p := range papers {
		f.papers[p.id] = p
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

// set replaces the paper held under p.id, as a new version does.
func (f *fixture) set(p *fxPaper) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.papers[p.id] = p
}

// requests returns the requests whose path starts with prefix, in order.
func (f *fixture) requests(prefix string) []fxRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fxRequest
	for _, r := range f.log {
		if strings.HasPrefix(r.Path, prefix) {
			out = append(out, r)
		}
	}
	return out
}

// cutVersion is id with a trailing vN cut.
func cutVersion(id string) string {
	i := strings.LastIndex(id, "v")
	if i <= 0 || i+1 == len(id) {
		return id
	}
	for _, c := range id[i+1:] {
		if c < '0' || c > '9' {
			return id
		}
	}
	return id[:i]
}

func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	req := fxRequest{Path: r.URL.Path, Query: r.URL.RawQuery, UserAgent: r.UserAgent(), At: time.Now()}
	f.log = append(f.log, req)
	hold := f.hold
	f.mu.Unlock()
	if hold != nil {
		hold(req)
	}
	switch {
	case r.URL.Path == "/api/query":
		f.serveAPI(w, r.URL.Query().Get("id_list"))
	case strings.HasPrefix(r.URL.Path, "/html/"):
		id := cutVersion(strings.TrimPrefix(r.URL.Path, "/html/"))
		f.mu.Lock()
		p := f.papers[id]
		f.mu.Unlock()
		switch {
		case p == nil || p.noHTML:
			http.Error(w, "<html><body>No HTML for this paper</body></html>", http.StatusNotFound)
		case p.htmlStatus != 0:
			http.Error(w, "upstream trouble", p.htmlStatus)
		case p.notLaTeXML:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!DOCTYPE html><html><body><p>An interstitial page, not a paper.</p></body></html>"))
		case p.page != "":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(p.page))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(renderHTML(p)))
		}
	case strings.HasPrefix(r.URL.Path, "/pdf/"):
		id := cutVersion(strings.TrimPrefix(r.URL.Path, "/pdf/"))
		f.mu.Lock()
		p := f.papers[id]
		f.mu.Unlock()
		if p == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(minimalPDF(p.pdfPages))
	default:
		http.NotFound(w, r)
	}
}

const atomHead = `<?xml version='1.0' encoding='UTF-8'?>
<feed xmlns:opensearch="http://a9.com/-/spec/opensearch/1.1/" xmlns:arxiv="http://arxiv.org/schemas/atom" xmlns="http://www.w3.org/2005/Atom">
  <id>https://arxiv.org/api/fixture</id>
  <title>arXiv Query</title>
`

// serveAPI answers as export.arxiv.org/api/query does: one entry for a held
// id, totalResults 0 and no entry for an id it does not hold, and HTTP 400
// with an Error entry for a malformed id.
func (f *fixture) serveAPI(w http.ResponseWriter, idList string) {
	w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	id := cutVersion(idList)
	if !strings.ContainsAny(id, "./") {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, "%s  <entry><id>https://arxiv.org/api/errors#incorrect_id_format_for_%s</id><title>Error</title><summary>incorrect id format for %s</summary></entry>\n</feed>\n", atomHead, html.EscapeString(id), html.EscapeString(id))
		return
	}
	f.mu.Lock()
	p := f.papers[id]
	f.mu.Unlock()
	if p == nil {
		fmt.Fprintf(w, "%s  <opensearch:totalResults>0</opensearch:totalResults>\n</feed>\n", atomHead)
		return
	}
	var b strings.Builder
	b.WriteString(atomHead)
	b.WriteString("  <opensearch:totalResults>1</opensearch:totalResults>\n  <entry>\n")
	fmt.Fprintf(&b, "    <id>http://arxiv.org/abs/%sv%d</id>\n", p.id, p.version)
	fmt.Fprintf(&b, "    <title>%s</title>\n    <updated>%s</updated>\n", html.EscapeString(p.title), p.updated)
	fmt.Fprintf(&b, "    <link href=\"https://arxiv.org/abs/%sv%d\" rel=\"alternate\" type=\"text/html\"/>\n", p.id, p.version)
	fmt.Fprintf(&b, "    <link href=\"https://arxiv.org/pdf/%sv%d\" rel=\"related\" type=\"application/pdf\" title=\"pdf\"/>\n", p.id, p.version)
	fmt.Fprintf(&b, "    <summary>  %s\n</summary>\n", html.EscapeString(p.abstract))
	for _, c := range p.categories {
		fmt.Fprintf(&b, "    <category term=%q scheme=\"http://arxiv.org/schemas/atom\"/>\n", c)
	}
	fmt.Fprintf(&b, "    <published>%s</published>\n", p.published)
	if p.comment != "" {
		fmt.Fprintf(&b, "    <arxiv:comment>%s</arxiv:comment>\n", html.EscapeString(p.comment))
	}
	fmt.Fprintf(&b, "    <arxiv:primary_category term=%q/>\n", p.categories[0])
	if p.journalRef != "" {
		fmt.Fprintf(&b, "    <arxiv:journal_ref>%s</arxiv:journal_ref>\n", html.EscapeString(p.journalRef))
	}
	for _, a := range p.authors {
		fmt.Fprintf(&b, "    <author>\n      <name>%s</name>\n    </author>\n", html.EscapeString(a))
	}
	if p.doi != "" {
		fmt.Fprintf(&b, "    <arxiv:doi>%s</arxiv:doi>\n", p.doi)
	}
	b.WriteString("  </entry>\n</feed>\n")
	_, _ = w.Write([]byte(b.String()))
}

// renderHTML prints p as arXiv's HTML full text is marked up: the page
// header with the license link, a table of contents repeating every heading,
// one article of class ltx_document, the title, the authors, the abstract,
// the lead paragraphs, the sections and the bibliography.
func renderHTML(p *fxPaper) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>" + html.EscapeString(p.title) + "</title>\n")
	b.WriteString("<style>.ltx_p{margin:0}</style><script>var notText = 'script text must not be chunked';</script></head><body>\n")
	b.WriteString("<nav class=\"ltx_TOC\"><ol class=\"ltx_toclist\">")
	for _, s := range p.sections {
		fmt.Fprintf(&b, "<li class=\"ltx_tocentry\"><a class=\"ltx_ref\"><span class=\"ltx_text ltx_ref_title\">%s %s</span></a></li>", s.number, html.EscapeString(s.title))
	}
	b.WriteString("</ol></nav>\n<div class=\"ltx_page_main\"><div id=\"infobox\" class=\"infobox\">")
	if p.license != "" {
		fmt.Fprintf(&b, "<a id=\"license-tr\" href=\"https://info.arxiv.org/help/license/index.html#licenses-available\"> License: %s </a>", html.EscapeString(p.license))
	}
	fmt.Fprintf(&b, "<div id=\"watermark-tr\">arXiv:%sv%d</div></div>\n", p.id, p.version)
	b.WriteString("<article class=\"ltx_document ltx_authors_1line\">\n")
	fmt.Fprintf(&b, "<h1 class=\"ltx_title ltx_title_document\">%s</h1>\n<div class=\"ltx_authors\">", html.EscapeString(p.title))
	for _, a := range p.authors {
		fmt.Fprintf(&b, "<span class=\"ltx_creator ltx_role_author\"><span class=\"ltx_personname\">%s</span>", html.EscapeString(a))
		if affs := p.affiliations[a]; len(affs) > 0 {
			b.WriteString("<span class=\"ltx_author_notes\"><span class=\"ltx_author_notes_content\">")
			for _, aff := range affs {
				fmt.Fprintf(&b, " <span class=\"ltx_contact ltx_role_affiliation\"><span class=\"ltx_contact_name\">Affiliation: </span>%s </span>", aff)
			}
			b.WriteString(" <span class=\"ltx_contact ltx_role_email\"><span class=\"ltx_contact_name\">Email: </span><a href=\"mailto:someone@example.org\">someone@example.org</a></span></span></span>")
		}
		b.WriteString("</span>")
	}
	b.WriteString("</div>\n")
	fmt.Fprintf(&b, "<div id=\"abstract1\" class=\"ltx_abstract\"><h6 class=\"ltx_title ltx_title_abstract\">Abstract</h6><p class=\"ltx_p\">%s</p></div>\n", html.EscapeString(p.abstract))
	for i, para := range p.lead {
		fmt.Fprintf(&b, "<div id=\"p%d\" class=\"ltx_para\"><p class=\"ltx_p\">%s</p></div>\n", i+1, para)
	}
	for i, s := range p.sections {
		renderSection(&b, s, fmt.Sprintf("S%d", i+1), 2)
	}
	if len(p.refs) > 0 {
		b.WriteString("<section id=\"bib\" class=\"ltx_bibliography\"><h2 class=\"ltx_title ltx_title_bibliography\">References</h2><ul class=\"ltx_biblist\">\n")
		for i, r := range p.refs {
			fmt.Fprintf(&b, "<li id=\"bib.bib%d\" class=\"ltx_bibitem\"><span class=\"ltx_tag ltx_tag_bibitem\">[%d]</span> <span class=\"ltx_bibblock\">%s</span></li>\n", i+1, i+1, r)
		}
		b.WriteString("</ul></section>\n")
	}
	b.WriteString("</article></div><footer class=\"ltx_page_footer\">Generated by LaTeXML</footer></body></html>\n")
	return b.String()
}

func renderSection(b *strings.Builder, s fxSection, id string, level int) {
	class, tag := "ltx_section", "ltx_tag_section"
	if level > 2 {
		class, tag = "ltx_subsection", "ltx_tag_subsection"
	}
	fmt.Fprintf(b, "<section id=%q class=%q>\n<h%d class=\"ltx_title ltx_title_%s\"><span class=\"ltx_tag %s\">%s </span>%s</h%d>\n", id, class, level, strings.TrimPrefix(class, "ltx_"), tag, s.number, html.EscapeString(s.title), level)
	for i, para := range s.paras {
		fmt.Fprintf(b, "<div id=\"%s.p%d\" class=\"ltx_para\"><p class=\"ltx_p\">%s</p></div>\n", id, i+1, para)
	}
	for i, sub := range s.subs {
		renderSection(b, sub, fmt.Sprintf("%s.SS%d", id, i+1), level+1)
	}
	b.WriteString("</section>\n")
}

// fxMath is an inline formula as LaTeXML prints it: the TeX in alttext, and
// presentation markup whose text content is the glyphs one by one.
func fxMath(tex, glyphs string) string {
	var g strings.Builder
	for _, r := range glyphs {
		fmt.Fprintf(&g, "<mi>%c</mi>", r)
	}
	return fmt.Sprintf("<math class=\"ltx_Math\" alttext=\"%s\" display=\"inline\"><semantics><mrow>%s</mrow><annotation encoding=\"application/x-tex\">%s</annotation></semantics></math>", html.EscapeString(tex), g.String(), html.EscapeString(tex))
}

// minimalPDF builds a well-formed PDF 1.4 file with one page per entry of
// pages, each line of a page shown in Helvetica with its own Tj operator.
func minimalPDF(pages [][]string) []byte {
	var buf bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	buf.WriteString("%PDF-1.4\n")
	kids := make([]string, len(pages))
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 4+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(pages)))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>")
	esc := strings.NewReplacer(`\`, `\\`, `(`, `\(`, `)`, `\)`)
	for i, lines := range pages {
		var s strings.Builder
		s.WriteString("BT\n/F1 11 Tf\n72 720 Td\n14 TL\n")
		for _, l := range lines {
			fmt.Fprintf(&s, "(%s) Tj\nT*\n", esc.Replace(l))
		}
		s.WriteString("ET\n")
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+2*i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", s.Len(), s.String()))
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, o := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return buf.Bytes()
}

// The corpus the rows share.

func paperA() *fxPaper {
	return &fxPaper{
		id: "2606.22417", version: 1,
		title:      "Structural Indexes Inside Coding Agents",
		abstract:   "We study a structural index of a codebase held inside a coding agent.",
		authors:    []string{"Jane Doe", "Ravi K. Patel"},
		categories: []string{"cs.SE", "cs.AI"},
		published:  "2026-06-21T10:00:00Z", updated: "2026-06-21T10:00:00Z",
		comment: "12 pages, 3 figures", license: "CC BY 4.0",
		journalRef: "J. Softw. Eng. Res. 12 (2026) 77-91",
		affiliations: map[string][]string{
			"Jane Doe":      {"Quokka Research"},
			"Ravi K. Patel": {`<sup class="ltx_sup">1</sup>Dept. of Computing, Wombat University, <br class="ltx_break"><sup class="ltx_sup">2</sup>Quokka  Research`},
		},
		sections: []fxSection{
			{number: "1", title: "Introduction", paras: []string{
				"Coding agents interleave models with retrieval over the working repository.",
				"The marmalade conjecture of this introduction is that an index helps, for " + fxMath(`n \le 4`, "n≤4") + " hops.",
			}},
			{number: "2", title: "Method", paras: []string{"The method has two parts."}, subs: []fxSection{
				{number: "2.1", title: "Index Construction", paras: []string{"The quokka pipeline parses every file into a syntax tree."}},
				{number: "2.2", title: "Query Planning", paras: []string{"A planner turns a question into graph reads."}},
			}},
			{number: "3", title: "Results", paras: []string{"The index answered more questions with fewer turns."}},
		},
		refs: []string{
			`A. Vaswani et al. Attention is all you need. arXiv preprint arXiv:1706.03762v7, 2017.`,
			`S. Sen (2026) Is grep all you need? External Links: <a href="https://arxiv.org/abs/2605.15184" class="ltx_ref">Link</a>`,
			`M.R.Gaberdiel and B.Zwiebach, Nucl.Phys. B518 (1998)151, hep-th/9709013, "Exceptional groups from open strings."`,
			`Y. Imamura, Prog.Theor.Phys.101:1155-1164,1999. doi:10.1143/PTP.101.1155`,
			`J. Doe. Structural indexes, the preprint itself. arXiv:2606.22417.`,
		},
	}
}

func paperB() *fxPaper {
	return &fxPaper{
		id: "1706.03762", version: 7,
		title:      "Attention Is All You Need",
		abstract:   "The dominant sequence transduction models are based on recurrent networks.",
		authors:    []string{"Ashish Vaswani", "jane  DOE"},
		categories: []string{"cs.CL", "cs.AI"},
		published:  "2017-06-12T17:57:34Z", updated: "2023-08-02T00:41:18Z",
		comment: "15 pages, 5 figures", license: "arXiv.org perpetual non-exclusive license",
		journalRef: "J.Softw.Eng.Res.3:1-15,2017",
		affiliations: map[string][]string{
			"Ashish Vaswani": {"quokka research"},
			"jane  DOE":      {`<sup class="ltx_sup">*</sup>To whom correspondence should be addressed; E-mail: jane@example.org`},
		},
		sections: []fxSection{
			{number: "1", title: "Introduction", paras: []string{"Recurrent neural networks have been established as state of the art."}},
			{number: "2", title: "Model Architecture", paras: []string{"The Transformer follows an encoder-decoder structure."}},
		},
		refs: []string{
			`J. Doe and R. Patel. Structural indexes inside coding agents. arXiv:2606.22417, 2026.`,
			`S. Sen. Is grep all you need? arXiv:2605.15184v2.`,
		},
	}
}

// paperOld is an old-form id with a journal reference and a DOI.
func paperOld() *fxPaper {
	return &fxPaper{
		id: "hep-th/9901001", version: 3,
		title:      "String Junctions and Their Duals in Heterotic String Theory",
		abstract:   "We give the correspondence between spectra of heterotic string theory and string junctions.",
		authors:    []string{"Yosuke Imamura"},
		categories: []string{"hep-th"},
		published:  "1999-01-01T01:01:10Z", updated: "1999-05-10T04:45:54Z",
		doi: "10.1143/PTP.101.1155", journalRef: "Prog.Theor.Phys.101:1155-1164,1999",
		comment: "13 pages + 4 eps figures", license: "Assumed arXiv.org perpetual non-exclusive license",
		sections: []fxSection{{number: "1", title: "Introduction", paras: []string{"In type IIB string theory, junctions end on seven-branes."}}},
	}
}

// paperFlat has no section at all: its paragraphs sit directly in the article.
func paperFlat() *fxPaper {
	return &fxPaper{
		id: "1207.0580", version: 1,
		title:      "Improving Networks by Preventing Co-adaptation",
		abstract:   "Overfitting is reduced by randomly omitting feature detectors.",
		authors:    []string{"G. E. Hinton"},
		categories: []string{"cs.NE"},
		published:  "2012-07-03T00:00:00Z", updated: "2012-07-03T00:00:00Z",
		lead: []string{"A feedforward network with the wombat property overfits held-out data.", "Dropout prevents complex co-adaptations."},
	}
}

// paperPDFOnly has no HTML full text.
func paperPDFOnly() *fxPaper {
	return &fxPaper{
		id: "2401.00042", version: 2,
		title:      "A Paper Submitted as PDF Only",
		abstract:   "This paper was submitted without TeX source.",
		authors:    []string{"Jane Doe"},
		categories: []string{"econ.GN"},
		published:  "2024-01-01T00:00:00Z", updated: "2024-02-01T00:00:00Z",
		noHTML: true,
		pdfPages: [][]string{
			{"A Paper Submitted as PDF Only", "The first page holds the pangolin argument."},
			{"The second page cites arXiv:1706.03762 and concludes."},
		},
	}
}

// paperCited is the paper both paperA and paperB cite and neither test
// collects first.
func paperCited() *fxPaper {
	return &fxPaper{
		id: "2605.15184", version: 2,
		title:      "Is Grep All You Need",
		abstract:   "We compare text search with structural search inside agents.",
		authors:    []string{"Sana Sen"},
		categories: []string{"cs.SE"},
		published:  "2026-05-14T00:00:00Z", updated: "2026-05-20T00:00:00Z",
		sections: []fxSection{{number: "1", title: "Introduction", paras: []string{"Text search is the numbat baseline."}}},
		refs:     []string{`A. Vaswani et al. Attention is all you need. arXiv:1706.03762.`},
	}
}
