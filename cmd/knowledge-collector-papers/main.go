// SPDX-License-Identifier: Apache-2.0

// Command knowledge-collector-papers is a knowledge collector for arXiv papers. Run against a
// knowledge client with the link of one paper, it registers the papers graph
// type and sends one collection: the paper, its body cut into chunks by
// section, and its authors, subjects, venue, affiliations and cited arXiv
// papers, the nodes that join it to the graph's other papers, then exits. Run
// with the argument mcp, it serves the same collection as a tool of a Model
// Context Protocol server on stdin and stdout, which collects each paper of a
// list one after another.
//
// It reads the paper's entry from the arXiv API and its HTML full text from
// arxiv.org, or, for a paper with no HTML full text, its PDF through the
// pdftotext program of poppler. Each collection holds one paper and leaves the
// graph's other papers as they are.
package main

import (
	"os"
	"time"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient"

	"github.com/fulminate-io/knowledge-collector-arxiv/internal/mcpserver"
	"github.com/fulminate-io/knowledge-collector-arxiv/internal/walk"
)

// arxivPause is the time arXiv asks a client to leave between requests to its
// API; the MCP server leaves it between one paper's walk and the next.
const arxivPause = 3 * time.Second

func main() {
	spec := collectorclient.Spec{Name: "papers", Summary: "One arXiv paper by URL, chunked by section and linked by author, subject, citation, venue and affiliation"}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		os.Exit(mcpserver.Main(spec, walk.Collector{}, os.Args[2:], arxivPause))
	}
	os.Exit(collectorclient.Main(spec, walk.Collector{}))
}
