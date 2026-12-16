// SPDX-License-Identifier: Apache-2.0

// Package walk collects one arXiv paper, named by its link, into a papers
// graph: the paper, its body cut into chunks by section, and nodes for its
// authors, subjects, venue and affiliations that every paper naming them
// shares, with a citation edge to each arXiv paper it cites.
package walk

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient"

	"github.com/fulminate-io/knowledge-collector-arxiv/internal/arxivapi"
	"github.com/fulminate-io/knowledge-collector-arxiv/internal/paperhtml"
	"github.com/fulminate-io/knowledge-collector-arxiv/internal/pdftext"
)

// Params are the collector's params: the link of the one paper to collect.
type Params struct {
	URL string `json:"url"`
}

// Collector collects one arXiv paper per run.
type Collector struct {
	// Source builds the arXiv client a run reads through; nil is arxivapi.New.
	Source func() *arxivapi.Client
}

// Describe declares the papers graph: embeddable and syncable, with the text
// of paper and chunk nodes embedded and the shared nodes' not, and the paper
// nodes the graph already holds, with their chunk counts, as context.
func (Collector) Describe() collectorclient.Declaration {
	return collectorclient.Declaration{
		Behavior: collectorclient.BehaviorDeclaration{Embeddable: new(true), Syncable: new(true)},
		NodeTypeOverrides: map[string]collectorclient.NodeTypeOverrideDeclaration{
			typeAuthor: {Embeddable: new(false)}, typeSubject: {Embeddable: new(false)},
			typeVenue: {Embeddable: new(false)}, typeAffiliation: {Embeddable: new(false)},
		},
		NodeTypes: []string{typePaper, typeChunk, typeAuthor, typeSubject, typeVenue, typeAffiliation},
		EdgeTypes: []string{edgeHasChunk, edgeNext, edgeAuthoredBy, edgeInSubject, edgePrimarySubject, edgeCites, edgePublishedIn, edgeAffiliatedWith},
		Context: collectorclient.ForeignContextDeclaration{collectorclient.FamilyOwn: {
			NodeTypes:    []string{typePaper},
			NodeFields:   []string{"id"},
			MetadataKeys: []string{"chunks"},
			Reason:       "the papers already in the graph: a paper collected before, and which cited papers have a node",
		}},
	}
}

// Walk collects the paper p.URL names into the graph graphName. It reads the
// paper's entry from the arXiv API, then its HTML full text, or its PDF when
// arXiv has no HTML full text or the HTML full text holds no block of the
// body, and names for removal the chunks an earlier collection of the paper
// had past the ones this one sends. The result is always incomplete: it holds
// one paper and says nothing of the others.
func (c Collector) Walk(ctx context.Context, graphName string, p Params, foreign collectorclient.ForeignContext) (collectorclient.Result, error) {
	id, err := arxivapi.ParseLink(p.URL)
	if err != nil {
		return collectorclient.Result{}, err
	}
	held, earlier, err := heldPapers(foreign, graphName, paperNodeID(id.Base))
	if err != nil {
		return collectorclient.Result{}, err
	}
	client := arxivapi.New()
	if c.Source != nil {
		client = c.Source()
	}
	entry, err := client.Entry(ctx, id)
	if err != nil {
		return collectorclient.Result{}, err
	}
	r, err := readBody(ctx, client, entry)
	if err != nil {
		return collectorclient.Result{}, err
	}
	nodes, edges, err := build(r, held).result(entry.ID.String())
	if err != nil {
		return collectorclient.Result{}, err
	}
	var remove []string
	for k := len(r.chunks) + 1; k <= earlier; k++ {
		remove = append(remove, chunkNodeID(paperNodeID(id.Base), k))
	}
	reason := "one paper per run: read arXiv:" + entry.ID.String() + " from html; the graph's other papers were not read"
	if r.source == "pdf" {
		reason = "one paper per run: read arXiv:" + entry.ID.String() + " from pdf, since " + r.pdfBecause + "; the graph's other papers were not read"
	}
	return collectorclient.Result{Nodes: nodes, Edges: edges, RemoveNodeIDs: remove, Complete: collectorclient.Incomplete(reason)}, nil
}

// heldPapers reads the graph graphName of the run's own graph type in
// foreign: the ids of its paper nodes, and the chunk count of the node paper,
// 0 when the graph or the node is absent or the node carries no count. A count
// that is not a whole number is an error.
func heldPapers(foreign collectorclient.ForeignContext, graphName, paper string) (map[string]bool, int, error) {
	held := map[string]bool{}
	count := 0
	for _, g := range foreign.Graphs(collectorclient.FamilyOwn) {
		if g.GraphName != graphName {
			continue
		}
		for _, n := range g.Nodes {
			held[n.ID] = true
			v, ok := n.Metadata["chunks"]
			if n.ID != paper || !ok {
				continue
			}
			parsed, err := strconv.Atoi(v)
			if err != nil || parsed < 0 {
				return nil, 0, fmt.Errorf("the graph %s holds the paper node %s with the chunk count %q, which is not a whole number", graphName, paper, v)
			}
			count = parsed
		}
	}
	return held, count, nil
}

// readBody reads the body of the paper entry names: its HTML full text, or its
// PDF when arXiv answers that it has no HTML full text or the HTML full text
// holds no block of the body. A paper read from its PDF for the second reason
// keeps the license and affiliations its HTML full text names.
func readBody(ctx context.Context, client *arxivapi.Client, entry arxivapi.Entry) (read, error) {
	doc, found, err := client.HTML(ctx, entry.ID)
	if err != nil {
		return read{}, err
	}
	if !found {
		return readPDF(ctx, client, entry, "arXiv has no HTML full text for it")
	}
	d, err := paperhtml.Parse(doc)
	if err != nil {
		return read{}, fmt.Errorf("reading the HTML full text of arXiv:%s: %w", entry.ID, err)
	}
	if len(d.Blocks) == 0 {
		r, err := readPDF(ctx, client, entry, "its HTML full text holds no body of the paper")
		if err != nil {
			return read{}, err
		}
		r.license, r.affiliations = d.License, affiliationsOf(d.Affiliations, entry.Authors, paperNodeID(entry.ID.Base))
		return r, nil
	}
	return read{
		entry: entry, source: "html", license: d.License,
		chunks:       chunksOf(d.Blocks),
		cited:        citedIDs(d.References, anyCitation, entry.ID.Base),
		affiliations: affiliationsOf(d.Affiliations, entry.Authors, paperNodeID(entry.ID.Base)),
	}, nil
}

// readPDF reads the body of the paper entry names from its PDF, with the
// pdftotext program, which is looked for before the PDF is requested; because
// says why the PDF is read, of the paper as "it".
func readPDF(ctx context.Context, client *arxivapi.Client, entry arxivapi.Entry, because string) (read, error) {
	program, err := pdftext.Find()
	if err != nil {
		return read{}, fmt.Errorf("arXiv:%s is read from its PDF, since %s, and %w", entry.ID, because, err)
	}
	data, err := client.PDF(ctx, entry.ID)
	if err != nil {
		return read{}, err
	}
	pages, err := pdftext.Pages(ctx, program, data)
	if err != nil {
		return read{}, fmt.Errorf("reading the PDF of arXiv:%s: %w", entry.ID, err)
	}
	blocks := pageBlocks(pages)
	if len(blocks) == 0 {
		return read{}, fmt.Errorf("the PDF of arXiv:%s gives no text on any of its %d pages; a scanned paper has none, and this collector does not read images", entry.ID, len(pages))
	}
	return read{
		entry: entry, source: "pdf", pdfBecause: because,
		chunks: chunksOf(blocks),
		cited:  citedIDs([]string{strings.Join(pages, "\n")}, markedCitation, entry.ID.Base),
	}, nil
}

// pageBlocks are the paragraphs of pages, each page's text split at blank
// lines and each paragraph's lines joined with single spaces, under the
// heading path "page <n>", n counted from 1 over every page.
func pageBlocks(pages []string) []paperhtml.Block {
	var blocks []paperhtml.Block
	for i, page := range pages {
		path := []string{"page " + strconv.Itoa(i+1)}
		var para []string
		end := func() {
			if text := strings.Join(strings.Fields(strings.Join(para, " ")), " "); text != "" {
				blocks = append(blocks, paperhtml.Block{HeadingPath: path, Text: text})
			}
			para = para[:0]
		}
		for line := range strings.SplitSeq(page, "\n") {
			if strings.TrimSpace(line) == "" {
				end()
				continue
			}
			para = append(para, line)
		}
		end()
	}
	return blocks
}
