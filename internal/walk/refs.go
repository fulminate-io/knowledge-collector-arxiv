// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"regexp"
	"slices"

	"github.com/fulminate-io/knowledge-collector-arxiv/internal/arxivapi"
)

// idForm is an arXiv identifier of either form with an optional version; its
// one group is the identifier without the version.
const idForm = `(\d{4}\.\d{4,5}|[a-z-]+(?:\.[A-Z]{2})?/\d{7})(?:v\d+)?\b`

// oldArchives are the archive names of arXiv's old identifier form, those of
// today and those retired in 1998.
const oldArchives = `hep-th|hep-ph|hep-lat|hep-ex|astro-ph|cond-mat|gr-qc|quant-ph|math-ph|nucl-th|nucl-ex|math|cs|physics|nlin|q-bio|` +
	`alg-geom|cmp-lg|chao-dyn|dg-ga|funct-an|q-alg|solv-int|adap-org|patt-sol`

// The cited-id forms: an id after "arXiv:", an id in an arxiv.org abs, pdf or
// html link, and a bare old-form id of one of oldArchives.
var (
	markedCitation = regexp.MustCompile(`(?i:arxiv)\s*:\s*` + idForm + `|(?i:arxiv\.org)/(?:abs|pdf|html)/` + idForm)
	anyCitation    = regexp.MustCompile(markedCitation.String() + `|\b((?:` + oldArchives + `)(?:\.[A-Z]{2})?/\d{7})(?:v\d+)?\b`)
)

// citedIDs are the arXiv identifiers form finds in texts, without their
// versions or an old-form identifier's subject class, each once, in order of
// first appearance, self left out.
func citedIDs(texts []string, form *regexp.Regexp, self string) []string {
	var out []string
	for _, t := range texts {
		for _, m := range form.FindAllStringSubmatch(t, -1) {
			id := arxivapi.WithoutSubjectClass(firstGroup(m))
			if id != self && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// firstGroup is the first non-empty group of match m; each form has one
// group, which a match of that form fills.
func firstGroup(m []string) string {
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}
