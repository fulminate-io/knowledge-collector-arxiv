// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient"

	"github.com/fulminate-io/knowledge-collector-arxiv/internal/arxivapi"
)

// The node and edge types of a papers graph.
const (
	typePaper       = "paper"
	typeChunk       = "chunk"
	typeAuthor      = "author"
	typeSubject     = "subject"
	typeVenue       = "venue"
	typeAffiliation = "affiliation"

	edgeHasChunk       = "HAS_CHUNK"
	edgeNext           = "NEXT"
	edgeAuthoredBy     = "AUTHORED_BY"
	edgeInSubject      = "IN_SUBJECT"
	edgePrimarySubject = "PRIMARY_SUBJECT"
	edgeCites          = "CITES"
	edgePublishedIn    = "PUBLISHED_IN"
	edgeAffiliatedWith = "AFFILIATED_WITH"
)

// absRoot is the root of every link a node carries.
const absRoot = "https://arxiv.org/abs/"

// read is what one run read of one paper: its API entry, where its body came
// from ("html" or "pdf") and, for "pdf", why, the license its page names, its
// chunks, the arXiv ids it cites and its affiliations.
type read struct {
	entry        arxivapi.Entry
	source       string
	pdfBecause   string
	license      string
	chunks       []chunk
	cited        []string
	affiliations []named
}

// paperNodeID is the id of the paper node of the arXiv identifier base.
func paperNodeID(base string) string { return "paper:arxiv:" + base }

// affiliationNodeID is the id of the affiliation node of the key key.
func affiliationNodeID(key string) string { return "affiliation:" + key }

// chunkNodeID is the id of chunk k of the paper whose node id is paper.
func chunkNodeID(paper string, k int) string { return fmt.Sprintf("%s#%04d", paper, k) }

// graph gathers a result's nodes, each id once in the order first added, and
// its edges.
type graph struct {
	nodes map[string]collectorclient.Node
	order []string
	edges []collectorclient.Edge
}

// add adds n and reports true, or reports false when a node of n's id is
// already there.
func (g *graph) add(n collectorclient.Node) bool {
	if _, ok := g.nodes[n.ID]; ok {
		return false
	}
	g.nodes[n.ID] = n
	g.order = append(g.order, n.ID)
	return true
}

func (g *graph) edge(from, to, typ string) {
	g.edges = append(g.edges, collectorclient.Edge{FromID: from, ToID: to, Type: typ})
}

// build is the graph of r: the paper, its chunks, authors, subjects, venue
// and affiliations, and a stub for each paper it cites whose node id held
// does not hold. Every edge starts at the paper or at a chunk.
func build(r read, held map[string]bool) *graph {
	g := &graph{nodes: map[string]collectorclient.Node{}}
	e := r.entry
	pid := paperNodeID(e.ID.Base)
	g.add(paperNode(r))
	for k, c := range r.chunks {
		cid := chunkNodeID(pid, k+1)
		g.add(collectorclient.Node{
			ID: cid, Type: typeChunk, SymbolName: c.headingPath, Content: c.text,
			Summary:  fmt.Sprintf("%s: %s (chunk %d of %d)", e.Title, c.headingPath, k+1, len(r.chunks)),
			Metadata: map[string]string{"paper": pid, "heading_path": c.headingPath, "position": strconv.Itoa(k + 1), "body_source": r.source},
		})
		g.edge(pid, cid, edgeHasChunk)
		if k > 0 {
			g.edge(chunkNodeID(pid, k), cid, edgeNext)
		}
	}
	for _, name := range e.Authors {
		id := "author:" + authorKey(name)
		if g.add(collectorclient.Node{ID: id, Type: typeAuthor, SymbolName: name, Summary: "Author " + name + ", matched by name as arXiv gives it", Metadata: map[string]string{"name": name}}) {
			g.edge(pid, id, edgeAuthoredBy)
		}
	}
	g.subjects(pid, e)
	if v := venueOf(e.JournalRef); v.key != "" {
		id := "venue:" + v.key
		g.add(collectorclient.Node{ID: id, Type: typeVenue, SymbolName: v.name, Summary: "Venue " + v.name + ", matched by the folded text of arXiv's journal reference", Metadata: map[string]string{"name": v.name}})
		g.edge(pid, id, edgePublishedIn)
	}
	for _, a := range r.affiliations {
		id := affiliationNodeID(a.key)
		g.add(collectorclient.Node{ID: id, Type: typeAffiliation, SymbolName: a.name, Summary: "Affiliation " + a.name + ", as the paper's HTML names it", Metadata: map[string]string{"name": a.name}})
		g.edge(pid, id, edgeAffiliatedWith)
	}
	for _, c := range r.cited {
		id := paperNodeID(c)
		g.edge(pid, id, edgeCites)
		if !held[id] {
			g.add(collectorclient.Node{
				ID: id, Type: typePaper, SymbolName: "arXiv:" + c,
				Summary:  "arXiv:" + c + ", cited by a collected paper and not collected itself",
				Metadata: map[string]string{"arxiv_id": c, "stub": "true", "link": absRoot + c},
			})
		}
	}
	return g
}

// subjects adds a subject node for each category of e, its primary among
// them, with an IN_SUBJECT edge to each and a PRIMARY_SUBJECT edge to the
// primary's.
func (g *graph) subjects(pid string, e arxivapi.Entry) {
	for _, term := range e.Categories {
		id := "subject:" + term
		if g.add(collectorclient.Node{ID: id, Type: typeSubject, SymbolName: term, Summary: "arXiv category " + term, Metadata: map[string]string{"term": term}}) {
			g.edge(pid, id, edgeInSubject)
		}
	}
	if e.Primary != "" {
		g.edge(pid, "subject:"+e.Primary, edgePrimarySubject)
	}
}

// paperNode is the paper node of r. Its metadata holds a key only when the
// key has a value.
func paperNode(r read) collectorclient.Node {
	e := r.entry
	link := absRoot + e.ID.String()
	names := make([]string, len(r.affiliations))
	for i, a := range r.affiliations {
		names[i] = a.name
	}
	meta := map[string]string{
		"arxiv_id": e.ID.Base, "version": strconv.Itoa(e.ID.Version),
		"authors": strings.Join(e.Authors, "; "), "primary_category": e.Primary, "categories": strings.Join(e.Categories, " "),
		"published": e.Published, "updated": e.Updated, "year": year(e.Published),
		"doi": e.DOI, "journal_ref": e.JournalRef, "venue": venueOf(e.JournalRef).name,
		"affiliations": strings.Join(names, "; "), "comment": e.Comment, "license": r.license,
		"link": link, "body_source": r.source, "chunks": strconv.Itoa(len(r.chunks)), "references": strings.Join(r.cited, " "),
	}
	for k, v := range meta {
		if v == "" {
			delete(meta, k)
		}
	}
	return collectorclient.Node{
		ID: paperNodeID(e.ID.Base), Type: typePaper, SymbolName: e.Title, FilePath: link, Content: e.Abstract,
		Summary: paperSummary(e), Metadata: meta,
	}
}

// paperSummary is "<title>. <authors> (<year>). arXiv:<id> [<primary>]", the
// authors being the first three and "et al." when there are more; a part with
// nothing in it is left out.
func paperSummary(e arxivapi.Entry) string {
	authors := e.Authors
	if len(authors) > 3 {
		authors = append(authors[:3:3], "et al.")
	}
	byline := strings.Join(authors, ", ")
	if y := year(e.Published); y != "" {
		byline = strings.TrimSpace(byline + " (" + y + ")")
	}
	ref := "arXiv:" + e.ID.String()
	if e.Primary != "" {
		ref += " [" + e.Primary + "]"
	}
	var parts []string
	for _, p := range []string{e.Title, byline, ref} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ". ")
}

// year is the first four characters of an API timestamp, empty when it is
// shorter.
func year(published string) string {
	if len(published) < 4 {
		return ""
	}
	return published[:4]
}

// result is the graph's nodes in the order added and its edges. A node whose
// text is not valid UTF-8, which the service refuses, is an error.
func (g *graph) result(paper string) ([]collectorclient.Node, []collectorclient.Edge, error) {
	nodes := make([]collectorclient.Node, 0, len(g.order))
	for _, id := range g.order {
		n := g.nodes[id]
		if field := invalidText(n); field != "" {
			return nil, nil, fmt.Errorf("arXiv's answer for arXiv:%s holds bytes that are not UTF-8, in the %s of the %s node %q", paper, field, n.Type, strings.ToValidUTF8(n.ID, "\uFFFD"))
		}
		nodes = append(nodes, n)
	}
	return nodes, g.edges, nil
}

// invalidText names the first text field of n that is not valid UTF-8, empty
// when every one is.
func invalidText(n collectorclient.Node) string {
	for _, f := range []struct{ name, text string }{{"id", n.ID}, {"name", n.SymbolName}, {"file path", n.FilePath}, {"content", n.Content}, {"summary", n.Summary}} {
		if !utf8.ValidString(f.text) {
			return f.name
		}
	}
	for k, v := range n.Metadata {
		if !utf8.ValidString(v) {
			return "metadata " + k
		}
	}
	return ""
}
