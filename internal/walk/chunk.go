// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"strings"
	"unicode/utf8"

	"github.com/fulminate-io/knowledge-collector-arxiv/internal/paperhtml"
)

// MaxChunkBytes is the most bytes of text one chunk holds.
const MaxChunkBytes = 6000

// chunk is one chunk of a paper's body: its text and the heading path of the
// blocks it holds, joined with " > ".
type chunk struct {
	headingPath string
	text        string
}

// chunksOf cuts blocks, in document order, into chunks of at most
// MaxChunkBytes: consecutive blocks with one heading path are joined with a
// blank line while the result fits; a block that does not fit starts a new
// chunk; a block longer than MaxChunkBytes is cut at the last whitespace that
// keeps the cut within the bound, and the rest goes on into the next chunk.
func chunksOf(blocks []paperhtml.Block) []chunk {
	var out []chunk
	for _, b := range blocks {
		path := strings.Join(b.HeadingPath, " > ")
		rest := b.Text
		if n := len(out); n > 0 && out[n-1].headingPath == path && len(out[n-1].text)+len("\n\n")+len(rest) <= MaxChunkBytes {
			out[n-1].text += "\n\n" + rest
			continue
		}
		for len(rest) > MaxChunkBytes {
			var head string
			head, rest = cut(rest, MaxChunkBytes)
			out = append(out, chunk{headingPath: path, text: head})
		}
		if rest != "" {
			out = append(out, chunk{headingPath: path, text: rest})
		}
	}
	return out
}

// cut splits text, longer than limit, into a head of at most limit bytes
// ending before the last whitespace within the bound, and the rest after it.
// Text with no whitespace in the bound is cut at the last character boundary
// within it after its first byte, or at the bound when it has none there.
func cut(text string, limit int) (head, rest string) {
	at := strings.LastIndexAny(text[:limit+1], " \t\n")
	if at <= 0 {
		at = limit
		for at > 0 && !utf8.RuneStart(text[at]) {
			at--
		}
		if at == 0 {
			at = limit
		}
	}
	return strings.TrimRight(text[:at], " \t\n"), strings.TrimLeft(text[at:], " \t\n")
}
