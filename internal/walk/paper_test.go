// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient"
	"github.com/fulminate-io/knowledge-contrib/common/collectorclient/collectortest"
	knowledgev1 "github.com/fulminate-io/knowledge-contrib/common/collectorclient/knowledge/v1"

	"github.com/fulminate-io/knowledge-collector-arxiv/internal/walk"
)

// paper_test.go — the collector program run on one paper: what one run
// lands, the paper's summary, the link forms it takes and refuses, and its
// declaration. Every row but the declaration's runs the collector program
// (program_test.go) against the fixture arXiv (fixture_test.go) and a
// recording collector service.

const site = "https://arxiv.org"

func paperID(id string) string { return "paper:arxiv:" + id }

// chunkID is the id of chunk n of paper A (2606.22417), the one paper whose
// chunks the rows name by id.
func chunkID(n int) string { return fmt.Sprintf("%s#%04d", paperID("2606.22417"), n) }

func nodesOf(col collectortest.Collection, typ string) []*knowledgev1.CollectorNode {
	var out []*knowledgev1.CollectorNode
	for _, n := range col.Nodes {
		if n.GetType() == typ {
			out = append(out, n)
		}
	}
	return out
}

func edgesOf(col collectortest.Collection, from, typ string) []string {
	var out []string
	for _, e := range col.Edges {
		if e.GetFromId() == from && e.GetType() == typ {
			out = append(out, e.GetToId())
		}
	}
	return out
}

// chunkWith returns the one chunk of col whose content holds phrase.
func chunkWith(t *testing.T, col collectortest.Collection, phrase string) *knowledgev1.CollectorNode {
	t.Helper()
	var found []*knowledgev1.CollectorNode
	for _, n := range nodesOf(col, "chunk") {
		if strings.Contains(n.GetContent(), phrase) {
			found = append(found, n)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d chunks hold the phrase %q, want exactly one", len(found), phrase)
	}
	return found[0]
}

// One run registers the papers graph type and sends one
// paper node carrying what arXiv gives, its chunks under it, and a summary on
// every node.
func TestOneRunLandsThePaperItsChunksAndItsMetadata(t *testing.T) {
	s := newSession(t, paperOld())
	col := s.landed(t, site+"/abs/hep-th/9901001")

	regs := s.svc.Registrations()
	if len(regs) != 1 || regs[0].GetGraphType() != graphType {
		t.Fatalf("registrations = %v, want one of graph type %s", regs, graphType)
	}
	v := regs[0].GetSettings().GetVocabulary()
	for _, want := range []string{"paper", "chunk", "author", "subject"} {
		if !slices.Contains(v.GetNodeTypes(), want) {
			t.Errorf("the registration's node types %v lack %q", v.GetNodeTypes(), want)
		}
	}
	for _, want := range []string{"HAS_CHUNK", "NEXT", "AUTHORED_BY", "IN_SUBJECT", "PRIMARY_SUBJECT", "CITES"} {
		if !slices.Contains(v.GetEdgeTypes(), want) {
			t.Errorf("the registration's edge types %v lack %q", v.GetEdgeTypes(), want)
		}
	}
	if col.GraphType != graphType || col.GraphName != graphName {
		t.Errorf("the collection is of %s/%s, want %s/%s", col.GraphType, col.GraphName, graphType, graphName)
	}
	papers := nodesOf(col, "paper")
	if len(papers) != 1 || papers[0].GetId() != paperID("hep-th/9901001") {
		t.Fatalf("paper nodes = %v, want the one node %s", papers, paperID("hep-th/9901001"))
	}
	p := papers[0]
	if p.GetSymbolName() != paperOld().title {
		t.Errorf("the paper's name is %q, want its title", p.GetSymbolName())
	}
	if !strings.Contains(p.GetContent(), "correspondence between spectra of heterotic string theory") {
		t.Errorf("the paper's content does not hold its abstract: %q", p.GetContent())
	}
	for key, want := range map[string]string{
		"arxiv_id": "hep-th/9901001", "version": "3", "authors": "Yosuke Imamura",
		"primary_category": "hep-th", "categories": "hep-th",
		"published": "1999-01-01T01:01:10Z", "updated": "1999-05-10T04:45:54Z", "year": "1999",
		"doi": "10.1143/PTP.101.1155", "journal_ref": "Prog.Theor.Phys.101:1155-1164,1999",
		"comment": "13 pages + 4 eps figures", "license": "Assumed arXiv.org perpetual non-exclusive license",
		"link": "https://arxiv.org/abs/hep-th/9901001v3", "body_source": "html",
	} {
		if got := p.GetMetadata()[key]; got != want {
			t.Errorf("paper metadata %s = %q, want %q", key, got, want)
		}
	}
	if len(nodesOf(col, "chunk")) == 0 {
		t.Error("the collection holds no chunk node")
	}
	for _, n := range col.Nodes {
		if strings.TrimSpace(n.GetSummary()) == "" {
			t.Errorf("node %s (%s) carries no summary", n.GetId(), n.GetType())
		}
	}
	api := s.f.requests("/api/query")
	if len(api) != 1 || api[0].Query != "id_list=hep-th%2F9901001" && api[0].Query != "id_list=hep-th/9901001" {
		t.Errorf("API requests = %+v, want one for id_list=hep-th/9901001", api)
	}
	if h := s.f.requests("/html/"); len(h) != 1 || h[0].Path != "/html/hep-th/9901001v3" {
		t.Errorf("HTML requests = %+v, want one for the version the API answered, /html/hep-th/9901001v3", h)
	}
	for _, r := range s.f.requests("/") {
		if !strings.HasPrefix(r.UserAgent, "knowledge-collector-arxiv") {
			t.Errorf("the request %s carried the user agent %q, want one starting knowledge-collector-arxiv", r.Path, r.UserAgent)
		}
	}
}

// A paper's summary names its title, its first three authors and "et al."
// when it has more, its year, its versioned id and its primary category.
func TestAPaperSummaryNamesItsFirstThreeAuthors(t *testing.T) {
	p := paperA()
	p.authors = []string{"Jane Doe", "Ravi K. Patel", "Ashish Vaswani", "Noam Shazeer", "Niki Parmar"}
	s := newSession(t, p)
	col := s.landed(t, site+"/abs/2606.22417")
	want := "Structural Indexes Inside Coding Agents. Jane Doe, Ravi K. Patel, Ashish Vaswani, et al. (2026). arXiv:2606.22417v1 [cs.SE]"
	if got := nodesOf(col, "paper")[0].GetSummary(); got != want {
		t.Errorf("the summary of a paper of five authors is %q, want %q", got, want)
	}
}

// Every arXiv link form names its paper.
func TestEveryLinkFormNamesTheSamePaper(t *testing.T) {
	for _, row := range []struct{ url, id, asked string }{
		{site + "/abs/2606.22417", "2606.22417", "2606.22417"},
		{site + "/abs/2606.22417v1", "2606.22417", "2606.22417v1"},
		{site + "/pdf/2606.22417", "2606.22417", "2606.22417"},
		{site + "/pdf/2606.22417v1.pdf", "2606.22417", "2606.22417v1"},
		{site + "/html/2606.22417v1", "2606.22417", "2606.22417v1"},
		{"http://www.arxiv.org/abs/2606.22417", "2606.22417", "2606.22417"},
		{"https://export.arxiv.org/abs/2606.22417", "2606.22417", "2606.22417"},
		{"https://arXiv.org/abs/2606.22417", "2606.22417", "2606.22417"},
		{site + "/abs/2606.22417?context=cs.SE#section", "2606.22417", "2606.22417"},
		{site + "/abs/hep-th/9901001v3", "hep-th/9901001", "hep-th/9901001v3"},
		{site + "/pdf/hep-th/9901001", "hep-th/9901001", "hep-th/9901001"},
		{site + "/html/hep-th/9901001", "hep-th/9901001", "hep-th/9901001"},
	} {
		t.Run(row.url, func(t *testing.T) {
			s := newSession(t, paperA(), paperOld())
			col := s.landed(t, row.url)
			var papers []*knowledgev1.CollectorNode
			for _, n := range nodesOf(col, "paper") {
				if n.GetMetadata()["stub"] != "true" {
					papers = append(papers, n)
				}
			}
			if len(papers) != 1 || papers[0].GetId() != paperID(row.id) {
				t.Fatalf("paper nodes = %v, want the one node %s", papers, paperID(row.id))
			}
			api := s.f.requests("/api/query")
			if len(api) != 1 || strings.ReplaceAll(api[0].Query, "%2F", "/") != "id_list="+row.asked {
				t.Errorf("API requests = %+v, want one for id_list=%s", api, row.asked)
			}
		})
	}
}

// A link that is not an arXiv paper link, and an id arXiv
// does not hold, end the run non-zero naming it, with no collection finished.
func TestALinkThatNamesNoArxivPaperIsRefusedWithNothingWritten(t *testing.T) {
	for _, row := range []struct {
		url, names string
		asksArxiv  bool
	}{
		{url: "", names: "url"},
		{url: "   ", names: "url"},
		{url: "https://example.com/abs/2606.22417", names: "example.com"},
		{url: "https://arxiv.org.example.com/abs/2606.22417", names: "arxiv.org.example.com"},
		{url: "ftp://arxiv.org/abs/2606.22417", names: "ftp"},
		{url: site + "/list/cs.AI/recent", names: "/list/cs.AI/recent"},
		{url: site + "/abs/", names: "/abs/"},
		{url: site + "/abs/notanid", names: "notanid"},
		{url: site + "/abs/2606.224", names: "2606.224"},
		{url: site + "/abs/2606.99999", names: "2606.99999", asksArxiv: true},
	} {
		t.Run(row.url, func(t *testing.T) {
			s := newSession(t, paperA())
			got := s.collect(t, row.url)
			if got.code != 1 {
				t.Errorf("the run exited %d, want 1; stderr: %s", got.code, got.stderr)
			}
			if !strings.Contains(got.stderr, row.names) {
				t.Errorf("the refusal does not name %q: %s", row.names, got.stderr)
			}
			if got.col != nil && got.col.Finished {
				t.Errorf("the refused run finished a collection of %d nodes", len(got.col.Nodes))
			}
			if n, api := len(s.f.requests("/")), len(s.f.requests("/api/query")); (n > 0) != row.asksArxiv || n != api {
				t.Errorf("the run made %d requests to arXiv, %d of them to its API; asks arXiv = %v, and only its API, since an id it does not hold has no full text", n, api, row.asksArxiv)
			}
		})
	}
}

// The declaration suggests embedding, embeds paper and chunk text only,
// lists the vocabulary and asks for the papers already in the graph, as the
// context of the graph type the run collects into.
func TestTheDeclarationSuggestsEmbeddingAndAsksForThePapersGraph(t *testing.T) {
	d := walk.Collector{}.Describe()
	if d.Behavior.Embeddable == nil || !*d.Behavior.Embeddable || d.Behavior.Syncable == nil || !*d.Behavior.Syncable {
		t.Errorf("the declared behavior is %+v, want embeddable and syncable both true", d.Behavior)
	}
	for _, typ := range []string{"affiliation", "author", "subject", "venue"} {
		o, ok := d.NodeTypeOverrides[typ]
		if !ok || o.Embeddable == nil || *o.Embeddable {
			t.Errorf("node type %s has the override %+v, want embeddable false: only paper and chunk text is embedded", typ, o)
		}
	}
	if got := slices.Sorted(slices.Values(d.NodeTypes)); !slices.Equal(got, []string{"affiliation", "author", "chunk", "paper", "subject", "venue"}) {
		t.Errorf("declared node types = %v", got)
	}
	if got := slices.Sorted(slices.Values(d.EdgeTypes)); !slices.Equal(got, []string{"AFFILIATED_WITH", "AUTHORED_BY", "CITES", "HAS_CHUNK", "IN_SUBJECT", "NEXT", "PRIMARY_SUBJECT", "PUBLISHED_IN"}) {
		t.Errorf("declared edge types = %v", got)
	}
	own, ok := d.Context[collectorclient.FamilyOwn]
	if !ok || len(d.Context) != 1 || !slices.Equal(own.NodeTypes, []string{"paper"}) || !slices.Contains(own.NodeFields, "id") || !slices.Contains(own.MetadataKeys, "chunks") || len(own.EdgeFields) != 0 {
		t.Errorf("the declared context is %+v, want, under FamilyOwn alone, the paper nodes of the run's own graph type with id and the chunks key, and no edges", d.Context)
	}
}
