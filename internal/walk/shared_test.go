// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"slices"
	"strings"
	"testing"

	knowledgev1 "github.com/fulminate-io/knowledge-contrib/common/collectorclient/knowledge/v1"
)

// shared_test.go — the rows about venues, affiliations and collecting a paper
// again.

// Two papers whose journal references name one venue, written two ways,
// meet at one venue node in whichever order they were collected, and a paper
// with no journal reference has no venue.
func TestTwoPapersInOneVenueMeetAtOneVenueNodeInEitherOrder(t *testing.T) {
	a, b := paperID("2606.22417"), paperID("1706.03762")
	const venue = "venue:j softw eng res"
	for _, order := range [][]string{{"2606.22417", "1706.03762"}, {"1706.03762", "2606.22417"}} {
		t.Run(strings.Join(order, " then "), func(t *testing.T) {
			s := newSession(t, paperA(), paperB(), paperFlat())
			for _, id := range order {
				s.landed(t, site+"/abs/"+id)
			}
			if got := s.st.ofType("venue"); !slices.Equal(got, []string{venue}) {
				t.Fatalf("the venue nodes are %v, want the one %s for \"J. Softw. Eng. Res. 12 (2026) 77-91\" and \"J.Softw.Eng.Res.3:1-15,2017\"", got, venue)
			}
			if got := s.st.into(venue, "PUBLISHED_IN"); !slices.Equal(got, []string{b, a}) {
				t.Errorf("the venue is reached from %v, want both papers", got)
			}
			if len(s.st.out[venue]) != 0 {
				t.Errorf("the venue node holds the edges %v; the paper holds the edge", s.st.out[venue])
			}
			if v := s.st.nodes[venue]; strings.TrimSpace(v.GetSummary()) == "" || v.GetSymbolName() == "" {
				t.Errorf("the venue node has the name %q and the summary %q", v.GetSymbolName(), v.GetSummary())
			}
			if got := s.st.nodes[a].GetMetadata()["journal_ref"]; got != "J. Softw. Eng. Res. 12 (2026) 77-91" {
				t.Errorf("paper metadata journal_ref = %q, want arXiv's text whole", got)
			}
			col := s.landed(t, site+"/abs/1207.0580")
			if got := nodesOf(col, "venue"); len(got) != 0 {
				t.Errorf("a paper with no journal reference sent the venue nodes %v", got)
			}
			if got := s.st.into(venue, "PUBLISHED_IN"); !slices.Equal(got, []string{b, a}) {
				t.Errorf("after a third paper the venue is reached from %v, want both papers still", got)
			}
		})
	}
	s := newSession(t, paperOld())
	s.landed(t, site+"/abs/hep-th/9901001")
	if got := s.st.ofType("venue"); !slices.Equal(got, []string{"venue:prog theor phys"}) {
		t.Errorf("\"Prog.Theor.Phys.101:1155-1164,1999\" gave the venue nodes %v, want venue:prog theor phys", got)
	}
	if got := s.st.nodes[paperID("hep-th/9901001")].GetMetadata()["venue"]; got != "Prog Theor Phys" {
		t.Errorf("paper metadata venue = %q, want the venue's name Prog Theor Phys", got)
	}

	// A reference that opens with a number keeps every token as the venue.
	w := paperFlat()
	w.journalRef = "2026 Workshop on Indexes"
	sw := newSession(t, w)
	sw.landed(t, site+"/abs/1207.0580")
	if got := sw.st.ofType("venue"); !slices.Equal(got, []string{"venue:2026 workshop on indexes"}) {
		t.Errorf("\"2026 Workshop on Indexes\" gave the venue nodes %v, want venue:2026 workshop on indexes", got)
	}
}

// Two papers whose HTML names one institution meet at one affiliation
// node in whichever order they were collected; an address line of several
// institutions gives one node each, an e-mail or correspondence line gives
// none, and a paper read from its PDF has none.
func TestTwoPapersSharingAnAffiliationMeetAtOneAffiliationNodeInEitherOrder(t *testing.T) {
	a, b := paperID("2606.22417"), paperID("1706.03762")
	const quokka, wombat = "affiliation:quokka research", "affiliation:dept. of computing, wombat university"
	for _, order := range [][]string{{"2606.22417", "1706.03762"}, {"1706.03762", "2606.22417"}} {
		t.Run(strings.Join(order, " then "), func(t *testing.T) {
			s := newSession(t, paperA(), paperB())
			for _, id := range order {
				s.landed(t, site+"/abs/"+id)
			}
			if got := s.st.ofType("affiliation"); !slices.Equal(got, []string{wombat, quokka}) {
				t.Fatalf("the affiliation nodes are %v, want %v: no node for an e-mail or a correspondence line", got, []string{wombat, quokka})
			}
			if got := s.st.into(quokka, "AFFILIATED_WITH"); !slices.Equal(got, []string{b, a}) {
				t.Errorf("%s is reached from %v, want both papers", quokka, got)
			}
			if got := s.st.into(wombat, "AFFILIATED_WITH"); !slices.Equal(got, []string{a}) {
				t.Errorf("%s is reached from %v, want paper A alone", wombat, got)
			}
			if len(s.st.out[quokka]) != 0 {
				t.Errorf("the affiliation node holds the edges %v; the paper holds the edge", s.st.out[quokka])
			}
			if n := s.st.nodes[quokka]; strings.TrimSpace(n.GetSummary()) == "" {
				t.Errorf("the affiliation node carries no summary")
			}
		})
	}
	s := newSession(t, paperPDFOnly())
	s.f.path = standInPdftotext(t, `printf 'A page of a paper from Wombat University.\n\f'`)
	col := s.landed(t, site+"/abs/2401.00042")
	if got := nodesOf(col, "affiliation"); len(got) != 0 {
		t.Errorf("a paper read from its PDF sent the affiliation nodes %v", got)
	}

	// One contact naming two institutions, split at ";", gives a node each; an
	// address line holding no letter and one holding a bare e-mail address give
	// none; and an institution two authors share is one affiliation of the paper.
	two := paperA()
	two.affiliations["Jane Doe"] = []string{"Numbat Lab; Quokka Research"}
	two.affiliations["Ravi K. Patel"][0] += `<br class="ltx_break">2600<br class="ltx_break">ravi.patel@wombat.example`
	s2 := newSession(t, two)
	s2.landed(t, site+"/abs/2606.22417")
	if got, want := s2.st.from(a, "AFFILIATED_WITH"), []string{wombat, "affiliation:numbat lab", quokka}; !slices.Equal(got, want) {
		t.Errorf("the contacts \"Numbat Lab; Quokka Research\" and Ravi's two lines gave the affiliations %v, want %v", got, want)
	}
	if got := s2.st.nodes[a].GetMetadata()["affiliations"]; got != "Numbat Lab; Quokka Research; Dept. of Computing, Wombat University" {
		t.Errorf("paper metadata affiliations = %q, want each affiliation once, in the page's order", got)
	}
}

// The affiliation contacts of arXiv:1607.06450v1's author block, one
// "University of Toronto" per author and Hinton's second contact "and Google
// Inc.", give the affiliations University of Toronto and Google Inc: an
// affiliation's name carries no joining word from the author block.
func TestAnAffiliationsNameCarriesNoJoiningWordFromTheAuthorBlock(t *testing.T) {
	const id = "1607.06450"
	p := &fxPaper{
		id: id, version: 1,
		title:      "Layer Normalization",
		abstract:   "A fixture abstract.",
		authors:    []string{"Jimmy Lei Ba", "Jamie Ryan Kiros", "Geoffrey E. Hinton"},
		categories: []string{"stat.ML", "cs.LG"},
		published:  "2016-07-21T00:00:00Z", updated: "2016-07-21T00:00:00Z",
		affiliations: map[string][]string{
			"Jimmy Lei Ba":       {"University of Toronto\n"},
			"Jamie Ryan Kiros":   {"University of Toronto\n"},
			"Geoffrey E. Hinton": {"University of Toronto\n", "and Google Inc.\n"},
		},
		sections: []fxSection{{number: "1", title: "Introduction", paras: []string{"A fixture paragraph."}}},
	}
	s := newSession(t, p)
	s.landed(t, site+"/abs/"+id)
	const toronto, google = "affiliation:university of toronto", "affiliation:google inc"
	if got := s.st.from(paperID(id), "AFFILIATED_WITH"); !slices.Equal(got, []string{google, toronto}) {
		t.Fatalf("the author block of arXiv:%sv1 gave the affiliations %v, want %v", id, got, []string{google, toronto})
	}
	if got := s.st.nodes[google].GetSymbolName(); got != "Google Inc" {
		t.Errorf("the affiliation node %s is named %q, want Google Inc", google, got)
	}
	if got := s.st.nodes[paperID(id)].GetMetadata()["affiliations"]; got != "University of Toronto; Google Inc" {
		t.Errorf("paper metadata affiliations = %q, want University of Toronto; Google Inc", got)
	}
}

// The affiliation contact of arXiv:1907.11692v1's author block, "Facebook AI"
// followed by the start of the authors' e-mail addresses in typewriter font,
// gives the affiliation Facebook AI: an affiliation's name carries no e-mail
// text from the author block.
func TestAnAffiliationsNameCarriesNoEmailTextFromTheAuthorBlock(t *testing.T) {
	const id = "1907.11692"
	p := &fxPaper{
		id: id, version: 1,
		title:      "RoBERTa: A Robustly Optimized BERT Pretraining Approach",
		abstract:   "A fixture abstract.",
		authors:    []string{"Yinhan Liu", "Myle Ott"},
		categories: []string{"cs.CL"},
		published:  "2019-07-26T00:00:00Z", updated: "2019-07-26T00:00:00Z",
		affiliations: map[string][]string{
			"Yinhan Liu": {` Facebook AI<span id="id2" class="ltx_text ltx_font_typewriter">{yinhanliu,myleott,naman,jingfeidu,</span>` + "\n"},
		},
		sections: []fxSection{{number: "1", title: "Introduction", paras: []string{"A fixture paragraph."}}},
	}
	s := newSession(t, p)
	s.landed(t, site+"/abs/"+id)
	const facebook = "affiliation:facebook ai"
	if got := s.st.from(paperID(id), "AFFILIATED_WITH"); !slices.Equal(got, []string{facebook}) {
		t.Fatalf("the author block of arXiv:%sv1 gave the affiliations %v, want %v", id, got, []string{facebook})
	}
	if got := s.st.nodes[facebook].GetSymbolName(); got != "Facebook AI" {
		t.Errorf("the affiliation node %s is named %q, want Facebook AI", facebook, got)
	}
	if got := s.st.nodes[paperID(id)].GetMetadata()["affiliations"]; got != "Facebook AI" {
		t.Errorf("paper metadata affiliations = %q, want Facebook AI", got)
	}
}

// Collecting a paper again keeps one paper node, overwrites its chunks in
// place and removes the chunks past the new version's end from the graph.
func TestRecollectingAPaperKeepsOnlyTheChunksOfTheVersionJustCollected(t *testing.T) {
	id := "2606.22417"
	s := newSession(t, paperA(), paperB())
	s.landed(t, site+"/abs/1706.03762")
	first := s.landed(t, site+"/abs/"+id)
	if got := s.st.from(paperID(id), "HAS_CHUNK"); len(got) != 5 {
		t.Fatalf("version 1 has the chunks %v, want 5", got)
	}
	if len(first.RemoveNodeIDs) != 0 {
		t.Errorf("the first collection of the paper named the removals %v, want none", first.RemoveNodeIDs)
	}

	v2 := paperA()
	v2.version, v2.updated = 2, "2026-07-01T00:00:00Z"
	v2.sections = []fxSection{
		{number: "1", title: "Introduction", paras: []string{"The second version opens with the axolotl claim."}},
		{number: "2", title: "Results", paras: []string{"The second version ends here."}},
	}
	s.f.set(v2)
	col := s.landed(t, site+"/abs/"+id)
	if got := s.st.collected(); !slices.Equal(got, []string{paperID("1706.03762"), paperID(id)}) {
		t.Fatalf("after the second version the collected papers are %v, want the two", got)
	}
	if got := s.st.nodes[paperID(id)].GetMetadata()["version"]; got != "2" {
		t.Errorf("paper metadata version = %q, want 2", got)
	}
	if got := col.RemoveNodeIDs; !slices.Equal(got, []string{chunkID(3), chunkID(4), chunkID(5)}) {
		t.Errorf("the second collection named the removals %v, want chunks 3 to 5 of the earlier version", got)
	}
	var mine []string
	for _, cid := range s.st.ofType("chunk") {
		if strings.HasPrefix(cid, paperID(id)+"#") {
			mine = append(mine, cid)
		}
	}
	if !slices.Equal(mine, []string{chunkID(1), chunkID(2)}) {
		t.Errorf("the paper's chunks in the graph are %v, want the two of version 2: no chunk of the earlier version remains", mine)
	}
	if got := s.st.from(paperID(id), "HAS_CHUNK"); !slices.Equal(got, []string{chunkID(1), chunkID(2)}) {
		t.Errorf("the paper reaches the chunks %v, want the two of version 2", got)
	}
	if !strings.Contains(s.st.nodes[chunkID(1)].GetContent(), "axolotl claim") {
		t.Errorf("chunk 1 was not overwritten: %q", s.st.nodes[chunkID(1)].GetContent())
	}
	for cid, c := range s.st.nodes {
		for _, old := range []string{"quokka pipeline", "marmalade conjecture", "planner turns a question", "fewer turns"} {
			if strings.Contains(c.GetContent(), old) {
				t.Errorf("node %s still holds version 1's text %q", cid, old)
			}
		}
	}
	if got := s.st.from(paperID("1706.03762"), "HAS_CHUNK"); len(got) != 2 {
		t.Errorf("the other paper's chunks are %v after the re-collect, want its 2", got)
	}
	if col.Complete {
		t.Errorf("the re-collect finished complete, which removes every other paper")
	}

	// A longer third version lands its chunks at the removed positions.
	v3 := paperA()
	v3.version = 3
	v3.sections = append(v2.sections,
		fxSection{number: "3", title: "Discussion", paras: []string{"A third section."}},
		fxSection{number: "4", title: "Limits", paras: []string{"A fourth section."}})
	s.f.set(v3)
	col = s.landed(t, site+"/abs/"+id)
	if len(col.RemoveNodeIDs) != 0 {
		t.Errorf("the longer third version named the removals %v, want none", col.RemoveNodeIDs)
	}
	if got := s.st.from(paperID(id), "HAS_CHUNK"); len(got) != 4 {
		t.Errorf("version 3 reaches the chunks %v, want 4", got)
	}
	if c := s.st.nodes[chunkID(3)]; c == nil || !strings.Contains(c.GetContent(), "A third section") {
		t.Errorf("chunk 3 of version 3 is %v", c)
	}
	if c := s.st.nodes[chunkID(5)]; c != nil {
		t.Errorf("chunk 5 is in the graph as %q; version 3 has four chunks", c.GetContent())
	}
}

// The earlier chunk count and the papers held are read from the
// graph being collected into, and from the node of the paper being collected,
// when the client also holds another papers graph.
func TestOnlyThisGraphsOwnPaperNodesAreRead(t *testing.T) {
	id := "2606.22417"
	s := newSession(t, paperA())
	node := func(paper, chunks string) *knowledgev1.CollectorContextNode {
		n := &knowledgev1.CollectorContextNode{Id: paperID(paper), Type: "paper"}
		if chunks != "" {
			n.Metadata = map[string]string{"chunks": chunks}
		}
		return n
	}
	s.svc.Context = map[string]*knowledgev1.CollectorContextFamily{graphType: {Graphs: []*knowledgev1.CollectorContextGraph{
		{GraphName: "elsewhere", Nodes: []*knowledgev1.CollectorContextNode{node(id, "9"), node("2605.15184", "")}},
		{GraphName: graphName, Nodes: []*knowledgev1.CollectorContextNode{node("1706.03762", "9")}},
	}}}
	got := runProgram(t, s.f, s.svc, `{"url":`+quote(site+"/abs/"+id)+`}`)
	cols := s.svc.Collections()
	if got.code != 0 || len(cols) != 1 || !cols[0].Finished {
		t.Fatalf("the run exited %d with %d collections: %s", got.code, len(cols), got.stderr)
	}
	if ids := cols[0].RemoveNodeIDs; len(ids) != 0 {
		t.Errorf("the collection named the removals %v, want none: neither another graph's count nor another paper's is this paper's", ids)
	}
	var stubs []string
	for _, n := range nodesOf(cols[0], "paper") {
		if n.GetMetadata()["stub"] == "true" {
			stubs = append(stubs, n.GetId())
		}
	}
	if want := []string{paperID("2605.15184"), paperID("hep-th/9709013")}; !slices.Equal(stubs, want) {
		t.Errorf("the collection sent the stubs %v, want %v: a paper held only by another graph is not held by this one", stubs, want)
	}
}
