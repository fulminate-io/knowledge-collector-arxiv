// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient/collectortest"
)

// The bounds of the store on what it indexes, over which the knowledge client
// refuses a collection: a node's id and type together, and an edge's from id,
// to id, type and evidence together, in bytes.
const (
	maxNodeIDAndTypeBytes = 2673
	maxEdgeKeyBytes       = 2640
)

// arXiv:2206.04615v3 sets its author list, 450 names separated by commas, as
// the one affiliation contact of its author block. Its page, saved as arXiv
// served it and cut after its first section's opening paragraphs, with the 451
// author names arXiv's API gives for it, collects with no affiliation, and
// every node and edge of the collection is within what the store indexes. A
// contact that names two of a paper's authors is no affiliation either, on a
// page read for its body and on one read from the PDF because it holds none,
// and a contact that names one author which is an institution, as
// arXiv:2303.08774 lists OpenAI among its authors, stays an affiliation.
func TestAPaperWhoseAuthorListIsSetAsItsAffiliationCollectsWithNoSuchAffiliation(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("testdata", "arxiv-html-2206.04615v3-authors.html"))
	if err != nil {
		t.Fatal(err)
	}
	names, err := os.ReadFile(filepath.Join("testdata", "arxiv-api-2206.04615v3-authors.txt"))
	if err != nil {
		t.Fatal(err)
	}
	const id = "2206.04615"
	p := &fxPaper{
		id: id, version: 3,
		title:      "Beyond the Imitation Game: Quantifying and extrapolating the capabilities of language models",
		abstract:   "A fixture abstract.",
		authors:    strings.Split(strings.TrimSpace(string(names)), "\n"),
		categories: []string{"cs.CL", "cs.AI", "cs.CY", "cs.LG", "stat.ML"},
		published:  "2022-06-09T17:05:34Z", updated: "2023-06-12T17:51:15Z",
		page: string(page),
	}
	s := newSession(t, p)
	col := s.landed(t, site+"/abs/"+id)
	for _, n := range nodesOf(col, "affiliation") {
		t.Errorf("the collection holds the affiliation %.80q, from an author block that names no institution", n.GetSymbolName())
	}
	if got := s.st.nodes[paperID(id)].GetMetadata()["affiliations"]; got != "" {
		t.Errorf("paper metadata affiliations = %.80q, want none", got)
	}
	for _, over := range overStoreBounds(col) {
		t.Error(over)
	}
	if got := len(s.st.from(paperID(id), "AUTHORED_BY")); got != 451 {
		t.Errorf("the paper reaches %d authors, want the 451 arXiv's API names", got)
	}
	if c := chunkWith(t, col, "Generative language models have as their core capability"); c.GetMetadata()["body_source"] != "html" {
		t.Errorf("the chunk of the first section has body_source %q, want html", c.GetMetadata()["body_source"])
	}

	const listed = "2303.08774"
	q := &fxPaper{
		id: listed, version: 1,
		title:      "A fixture title",
		abstract:   "A fixture abstract.",
		authors:    []string{"OpenAI", "Josh Achiam", "Steven Adler"},
		categories: []string{"cs.CL"},
		published:  "2023-03-15T00:00:00Z", updated: "2023-03-15T00:00:00Z",
		affiliations: map[string][]string{
			"Josh Achiam":  {"OpenAI\n"},
			"Steven Adler": {"Josh Achiam, Steven Adler\n"},
		},
		sections: []fxSection{{number: "1", title: "Introduction", paras: []string{"A fixture paragraph."}}},
	}
	sq := newSession(t, q)
	sq.landed(t, site+"/abs/"+listed)
	if got, want := sq.st.from(paperID(listed), "AFFILIATED_WITH"), []string{"affiliation:openai"}; !slices.Equal(got, want) {
		t.Errorf("the contacts OpenAI and \"Josh Achiam, Steven Adler\" gave the affiliations %q, want %q", got, want)
	}

	// A paper read from its PDF because its page holds no body keeps the
	// page's affiliations by the same rule.
	const noBody = "2303.09999"
	b := &fxPaper{
		id: noBody, version: 1,
		title:      "A fixture title",
		abstract:   "A fixture abstract.",
		authors:    []string{"Jane Doe", "John Roe"},
		categories: []string{"cs.CL"},
		published:  "2023-03-15T00:00:00Z", updated: "2023-03-15T00:00:00Z",
		affiliations: map[string][]string{
			"Jane Doe": {"Jane Doe, John Roe\n"},
			"John Roe": {"Quokka Research\n"},
		},
		lead:     []string{`See pages 1-last of <a href="https://main.pdf" title="" class="ltx_ref">main.pdf</a>`},
		pdfPages: [][]string{{"A fixture title", "Text of the PDF."}},
	}
	sb := newSession(t, b)
	sb.f.path = standInPdftotext(t, `printf 'A fixture title\n\nText of the PDF.\n\f'`)
	sb.landed(t, site+"/abs/"+noBody)
	if got := sb.st.nodes[paperID(noBody)].GetMetadata()["body_source"]; got != "pdf" {
		t.Errorf("a page holding no body: body_source = %q, want pdf", got)
	}
	if got, want := sb.st.from(paperID(noBody), "AFFILIATED_WITH"), []string{"affiliation:quokka research"}; !slices.Equal(got, want) {
		t.Errorf("a page holding no body, with the contacts \"Jane Doe, John Roe\" and Quokka Research, gave the affiliations %q, want %q", got, want)
	}
}

// overStoreBounds describes each node of col whose id and type, and each edge
// whose from id, to id, type and evidence, hold more bytes than the store
// indexes.
func overStoreBounds(col collectortest.Collection) []string {
	var over []string
	for _, n := range col.Nodes {
		if size := len(n.GetId()) + len(n.GetType()); size > maxNodeIDAndTypeBytes {
			over = append(over, fmt.Sprintf("the node %.80q of type %s has %d bytes of id and type, over the %d the store indexes", n.GetId(), n.GetType(), size, maxNodeIDAndTypeBytes))
		}
	}
	for _, e := range col.Edges {
		if size := len(e.GetFromId()) + len(e.GetToId()) + len(e.GetType()) + len(e.GetEvidence()); size > maxEdgeKeyBytes {
			over = append(over, fmt.Sprintf("the %s edge from %.60q to %.60q has %d bytes of key, over the %d the store indexes", e.GetType(), e.GetFromId(), e.GetToId(), size, maxEdgeKeyBytes))
		}
	}
	return over
}

// A paper whose author block holds one affiliation contact of 60 institutions
// separated by commas, with no line break and no ";", 4,018 bytes that name
// none of its authors, collects: the contact is left out, as an affiliation
// whose AFFILIATED_WITH edge would hold more bytes than the store indexes,
// every node and edge of the collection is within the store's bounds, and the
// paper's other affiliation is kept.
func TestAnAffiliationLongerThanTheStoreIndexesIsLeftOutAndThePaperCollects(t *testing.T) {
	institutions := make([]string, 60)
	for i := range institutions {
		institutions[i] = fmt.Sprintf("Department of Marsupial Studies %02d, University of Wombat Research", i+1)
	}
	long := strings.Join(institutions, ", ")
	const id = "2607.00060"
	p := &fxPaper{
		id: id, version: 1,
		title:      "A fixture title",
		abstract:   "A fixture abstract.",
		authors:    []string{"Jane Doe", "John Roe"},
		categories: []string{"hep-ex"},
		published:  "2026-07-01T00:00:00Z", updated: "2026-07-01T00:00:00Z",
		affiliations: map[string][]string{
			"Jane Doe": {long + "\n"},
			"John Roe": {"Quokka Research\n"},
		},
		sections: []fxSection{{number: "1", title: "Introduction", paras: []string{"A fixture paragraph."}}},
	}
	s := newSession(t, p)
	col := s.landed(t, site+"/abs/"+id)
	for _, over := range overStoreBounds(col) {
		t.Error(over)
	}
	if got, want := s.st.from(paperID(id), "AFFILIATED_WITH"), []string{"affiliation:quokka research"}; !slices.Equal(got, want) {
		t.Errorf("the contacts of %d bytes and Quokka Research gave the affiliations %.120q, want %q", len(long), got, want)
	}
	if got := s.st.nodes[paperID(id)].GetMetadata()["affiliations"]; got != "Quokka Research" {
		t.Errorf("paper metadata affiliations = %.120q, want Quokka Research", got)
	}
}

// An institution whose name holds two of the paper's author names, one of
// them only inside its words, is kept: with the authors Hai Jiao and Jiao
// Tong, the contact "Shanghai Jiao Tong University" holds "hai jiao" inside
// "Shanghai Jiao", and with the author Chang Gu as well, the contact "Chang
// Gung University and Shanghai Jiao Tong University" holds "chang gu" inside
// "Chang Gung"; each is one affiliation. The contact "Chang Gung and Chang Gu
// and Wei Zhang", whose "chang gu" first comes inside "Chang Gung" and then as
// whole words, names two authors and is no affiliation.
func TestAnInstitutionHoldingAuthorNamesInsideItsWordsStaysAnAffiliation(t *testing.T) {
	const id = "2607.00061"
	p := &fxPaper{
		id: id, version: 1,
		title:      "A fixture title",
		abstract:   "A fixture abstract.",
		authors:    []string{"Hai Jiao", "Jiao Tong", "Chang Gu", "Wei Zhang"},
		categories: []string{"cs.CL"},
		published:  "2026-07-01T00:00:00Z", updated: "2026-07-01T00:00:00Z",
		affiliations: map[string][]string{
			"Hai Jiao":  {"Shanghai Jiao Tong University\n"},
			"Chang Gu":  {"Chang Gung University and Shanghai Jiao Tong University\n"},
			"Wei Zhang": {"Chang Gung and Chang Gu and Wei Zhang\n"},
		},
		sections: []fxSection{{number: "1", title: "Introduction", paras: []string{"A fixture paragraph."}}},
	}
	s := newSession(t, p)
	s.landed(t, site+"/abs/"+id)
	want := []string{"affiliation:chang gung university and shanghai jiao tong university", "affiliation:shanghai jiao tong university"}
	if got := s.st.from(paperID(id), "AFFILIATED_WITH"); !slices.Equal(got, want) {
		t.Errorf("the authors Hai Jiao, Jiao Tong, Chang Gu and Wei Zhang with the contacts Shanghai Jiao Tong University, \"Chang Gung University and Shanghai Jiao Tong University\" and \"Chang Gung and Chang Gu and Wei Zhang\" gave the affiliations %q, want %q", got, want)
	}
}
