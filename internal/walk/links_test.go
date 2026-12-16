// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"slices"
	"strings"
	"testing"
)

// links_test.go — the rows about what one paper's collection leaves of the
// others: survival, authors, subjects, citations and stubs.

// Every collection is finished incomplete with a reason, so collecting
// later papers leaves every node and edge of the first in place.
func TestCollectingLaterPapersLeavesTheFirstInPlace(t *testing.T) {
	s := newSession(t, paperA(), paperB(), paperOld())
	first := s.landed(t, site+"/abs/2606.22417")
	if first.Complete || strings.TrimSpace(first.IncompleteReason) == "" {
		t.Fatalf("the collection finished complete=%v with reason %q; a one-paper collection is incomplete with a reason, or the service removes every other paper", first.Complete, first.IncompleteReason)
	}
	for _, url := range []string{site + "/abs/hep-th/9901001", site + "/abs/1706.03762"} {
		if col := s.landed(t, url); col.Complete {
			t.Fatalf("the collection of %s finished complete", url)
		}
	}
	for _, n := range slices.Concat(nodesOf(first, "paper"), nodesOf(first, "chunk")) {
		if n.GetMetadata()["stub"] == "true" {
			continue // a stub is replaced by its paper when that paper is collected (TestTwoPapersCitingAnUncollectedPaperMeetAtItsStubInEitherOrder).
		}
		kept := s.st.nodes[n.GetId()]
		if kept == nil || kept.GetContent() != n.GetContent() {
			t.Errorf("after two more papers, %s is gone or changed", n.GetId())
		}
		for _, typ := range []string{"HAS_CHUNK", "NEXT", "AUTHORED_BY", "IN_SUBJECT", "PRIMARY_SUBJECT", "CITES"} {
			want := edgesOf(first, n.GetId(), typ)
			var got []string
			for _, e := range s.st.out[n.GetId()] {
				if e.GetType() == typ {
					got = append(got, e.GetToId())
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("after two more papers, %s holds %s edges to %v, want %v", n.GetId(), typ, got, want)
			}
		}
	}
	if got := s.st.collected(); len(got) != 3 {
		t.Errorf("the graph holds the papers %v, want three", got)
	}
}

// Two papers sharing an author meet at one author node, in either order,
// the name compared with case and whitespace folded.
func TestTwoPapersSharingAnAuthorMeetAtOneAuthorNodeInEitherOrder(t *testing.T) {
	a, b := paperID("2606.22417"), paperID("1706.03762")
	for _, order := range [][]string{{"2606.22417", "1706.03762"}, {"1706.03762", "2606.22417"}} {
		t.Run(strings.Join(order, " then "), func(t *testing.T) {
			s := newSession(t, paperA(), paperB())
			for _, id := range order {
				col := s.landed(t, site+"/abs/"+id)
				for _, e := range col.Edges {
					if strings.HasPrefix(e.GetFromId(), "author:") || strings.HasPrefix(e.GetFromId(), "subject:") {
						t.Fatalf("the edge %s -[%s]-> %s starts at a shared node; a shared node sent again loses the edges it held", e.GetFromId(), e.GetType(), e.GetToId())
					}
				}
			}
			const jane = "author:jane doe"
			if got := s.st.ofType("author"); !slices.Equal(got, []string{"author:ashish vaswani", jane, "author:ravi k. patel"}) {
				t.Errorf("author nodes = %v, want one per distinct folded name", got)
			}
			for _, p := range []string{a, b} {
				if !slices.Contains(s.st.from(p, "AUTHORED_BY"), jane) {
					t.Errorf("%s has no AUTHORED_BY edge to %s", p, jane)
				}
			}
			if got := s.st.into(jane, "AUTHORED_BY"); !slices.Equal(got, []string{b, a}) {
				t.Errorf("the papers reaching %s are %v, want both %v", jane, got, []string{b, a})
			}
			if s.st.nodes[jane].GetMetadata()["name"] == "" || s.st.nodes[jane].GetSymbolName() == "" {
				t.Errorf("the author node carries no name: %v", s.st.nodes[jane])
			}
		})
	}
}

// Each category is a subject node shared by its papers, the primary
// category marked by its own edge and on the paper.
func TestSubjectsAreSharedNodesWithThePrimaryMarked(t *testing.T) {
	a, b := paperID("2606.22417"), paperID("1706.03762")
	s := newSession(t, paperA(), paperB())
	s.landed(t, site+"/abs/2606.22417")
	s.landed(t, site+"/abs/1706.03762")
	if got := s.st.ofType("subject"); !slices.Equal(got, []string{"subject:cs.AI", "subject:cs.CL", "subject:cs.SE"}) {
		t.Errorf("subject nodes = %v, want one per category", got)
	}
	if got := s.st.into("subject:cs.AI", "IN_SUBJECT"); !slices.Equal(got, []string{b, a}) {
		t.Errorf("the papers in cs.AI are %v, want both", got)
	}
	if got := s.st.from(a, "IN_SUBJECT"); !slices.Equal(got, []string{"subject:cs.AI", "subject:cs.SE"}) {
		t.Errorf("%s is in the subjects %v, want cs.AI and cs.SE", a, got)
	}
	if got := s.st.from(a, "PRIMARY_SUBJECT"); !slices.Equal(got, []string{"subject:cs.SE"}) {
		t.Errorf("%s has the primary subjects %v, want cs.SE alone", a, got)
	}
	if got := s.st.from(b, "PRIMARY_SUBJECT"); !slices.Equal(got, []string{"subject:cs.CL"}) {
		t.Errorf("%s has the primary subjects %v, want cs.CL alone", b, got)
	}
	if got := s.st.nodes[a].GetMetadata()["primary_category"]; got != "cs.SE" {
		t.Errorf("paper metadata primary_category = %q, want cs.SE", got)
	}
}

// A citation by arXiv id reaches the cited paper whichever was collected
// first, and every cited arXiv id is kept on the citing paper.
func TestACitationReachesTheCitedPaperWhicheverCameFirst(t *testing.T) {
	a, b := paperID("2606.22417"), paperID("1706.03762")
	for _, order := range [][]string{{"2606.22417", "1706.03762"}, {"1706.03762", "2606.22417"}} {
		t.Run(strings.Join(order, " then "), func(t *testing.T) {
			s := newSession(t, paperA(), paperB())
			for _, id := range order {
				s.landed(t, site+"/abs/"+id)
			}
			if got := s.st.from(a, "CITES"); !slices.Contains(got, b) {
				t.Errorf("%s reaches %v over CITES, want %s among them", a, got, b)
			}
			if got := s.st.from(b, "CITES"); !slices.Contains(got, a) {
				t.Errorf("%s reaches %v over CITES, want %s among them", b, got, a)
			}
			for _, id := range []string{a, b} {
				if n := s.st.nodes[id]; n.GetMetadata()["stub"] != "" || n.GetContent() == "" || len(s.st.from(id, "HAS_CHUNK")) == 0 {
					t.Errorf("%s is %q with stub=%q and the chunks %v after both papers were collected; the paper collected first must not be put back to a stub by the second", id, n.GetSymbolName(), n.GetMetadata()["stub"], s.st.from(id, "HAS_CHUNK"))
				}
			}
		})
	}
	s := newSession(t, paperA())
	col := s.landed(t, site+"/abs/2606.22417")
	want := []string{paperID("1706.03762"), paperID("2605.15184"), paperID("hep-th/9709013")}
	if got := edgesOf(col, a, "CITES"); !slices.Equal(got, want) {
		t.Errorf("the paper's CITES edges reach %v, want %v: one per cited arXiv id, its version cut, the paper itself and DOIs left out", got, want)
	}
	if got := nodesOf(col, "paper")[0].GetMetadata()["references"]; got != "1706.03762 2605.15184 hep-th/9709013" {
		t.Errorf("paper metadata references = %q, want the cited arXiv ids in order of appearance", got)
	}

	// A reference naming one paper as text and again as a link cites it once.
	twice := paperA()
	twice.refs = []string{`A. Vaswani et al. Attention is all you need. arXiv:1706.03762v7. External Links: <a href="https://arxiv.org/abs/1706.03762v7" class="ltx_ref">Link</a>`}
	st := newSession(t, twice)
	if got := edgesOf(st.landed(t, site+"/abs/2606.22417"), a, "CITES"); !slices.Equal(got, []string{b}) {
		t.Errorf("a reference giving %s as text and as a link made the CITES edges %v, want the one to %s", b, got, b)
	}
}

// Two collected papers that cite the same paper nobody has collected meet
// at one stub paper node for it, in whichever order they were collected; when
// that paper is collected the stub becomes the paper and both citations still
// reach it; and a citing paper collected again does not put it back to a stub.
func TestTwoPapersCitingAnUncollectedPaperMeetAtItsStubInEitherOrder(t *testing.T) {
	a, b, x := paperID("2606.22417"), paperID("1706.03762"), paperID("2605.15184")
	for _, order := range [][]string{{"2606.22417", "1706.03762"}, {"1706.03762", "2606.22417"}} {
		t.Run(strings.Join(order, " then "), func(t *testing.T) {
			s := newSession(t, paperA(), paperB(), paperCited())
			for _, id := range order {
				s.landed(t, site+"/abs/"+id)
			}
			stub := s.st.nodes[x]
			if stub == nil || stub.GetType() != "paper" || stub.GetMetadata()["stub"] != "true" || strings.TrimSpace(stub.GetSummary()) == "" {
				t.Fatalf("the cited, uncollected paper's node is %v, want a paper node with stub=true and a summary", stub)
			}
			if got := s.st.into(x, "CITES"); !slices.Equal(got, []string{b, a}) {
				t.Errorf("the stub is cited by %v, want both collected papers %v", got, []string{b, a})
			}
			if got := s.st.collected(); !slices.Equal(got, []string{b, a}) {
				t.Errorf("the collected papers are %v, want the two; a stub is not a collected paper", got)
			}
			if got := s.st.stubs(); !slices.Contains(got, x) || slices.Contains(got, a) || slices.Contains(got, b) {
				t.Errorf("the stubs are %v, want %s among them and neither collected paper", got, x)
			}
			if len(s.st.out[x]) != 0 {
				t.Errorf("the stub holds the edges %v; a stub holds no edge of its own", s.st.out[x])
			}

			// The cited paper is collected: the stub becomes the paper.
			s.landed(t, site+"/abs/2605.15184")
			real := s.st.nodes[x]
			if real.GetMetadata()["stub"] != "" || real.GetSymbolName() != "Is Grep All You Need" || len(s.st.from(x, "HAS_CHUNK")) != 1 {
				t.Fatalf("after it was collected the cited paper is %q with stub=%q and the chunks %v", real.GetSymbolName(), real.GetMetadata()["stub"], s.st.from(x, "HAS_CHUNK"))
			}
			if got := s.st.into(x, "CITES"); !slices.Equal(got, []string{b, a}) {
				t.Errorf("once collected, the paper is cited by %v, want %v still", got, []string{b, a})
			}

			// A citing paper collected again leaves the collected paper as it is.
			col := s.landed(t, site+"/abs/"+order[0])
			for _, n := range nodesOf(col, "paper") {
				if n.GetId() == x {
					t.Errorf("collecting %s again sent a node for the collected paper %s", order[0], x)
				}
			}
			if after := s.st.nodes[x]; after.GetSymbolName() != "Is Grep All You Need" || len(s.st.from(x, "HAS_CHUNK")) != 1 || len(s.st.from(x, "CITES")) != 1 {
				t.Errorf("after %s was collected again the cited paper is %q with the chunks %v and the citations %v", order[0], after.GetSymbolName(), s.st.from(x, "HAS_CHUNK"), s.st.from(x, "CITES"))
			}
		})
	}
}

// An old-form id written with its subject class, as papers of 1998
// to 2007 cite one (math.GT/0309136), names the paper arXiv files without it
// (math/0309136), as a link and as a citation, so the citing paper reaches
// the paper and no node is made for the other spelling.
func TestAnOldIDWithItsSubjectClassNamesThePaperArxivFilesWithoutIt(t *testing.T) {
	a, m := paperID("2606.22417"), paperID("math/0309136")
	cited := paperOld()
	cited.id, cited.categories = "math/0309136", []string{"math.AG"}
	citing := paperA()
	citing.refs = []string{`R. Bezrukavnikov. Regular points in affine Springer fibers. arXiv:math.GT/0309136.`}
	s := newSession(t, cited, citing)
	if got := edgesOf(s.landed(t, site+"/abs/2606.22417"), a, "CITES"); !slices.Equal(got, []string{m}) {
		t.Errorf("the citation arXiv:math.GT/0309136 made the CITES edges %v, want the one to %s", got, m)
	}
	col := s.landed(t, site+"/abs/math.GT/0309136")
	if papers := nodesOf(col, "paper"); len(papers) != 1 || papers[0].GetId() != m {
		t.Errorf("the link https://arxiv.org/abs/math.GT/0309136 sent the paper nodes %v, want the one node %s", papers, m)
	}
	if api := s.f.requests("/api/query"); len(api) != 2 || strings.ReplaceAll(api[1].Query, "%2F", "/") != "id_list=math/0309136" {
		t.Errorf("API requests = %+v, want the second for id_list=math/0309136", api)
	}
	if got := s.st.into(m, "CITES"); !slices.Equal(got, []string{a}) || s.st.nodes[paperID("math.GT/0309136")] != nil {
		t.Errorf("%s is cited by %v, want %s; and no node may be made for math.GT/0309136", m, got, a)
	}
}
