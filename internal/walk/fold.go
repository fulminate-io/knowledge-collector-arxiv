// SPDX-License-Identifier: Apache-2.0

package walk

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// named is one shared node's key, which its id is made from, and the name it
// is shown by.
type named struct {
	key, name string
}

// venueNumber is a journal reference's token that is a volume, a page range
// or a year, with at most one leading series letter.
var venueNumber = regexp.MustCompile(`^\(?[A-Z]?\d[\d:;/()\-–]*\)?$`)

// punctuation is what venueOf reads as a space in a journal reference.
var punctuation = strings.NewReplacer(".", " ", ",", " ")

// venueOf is the venue of journalRef: its tokens, "." and "," read as spaces,
// up to the first that venueNumber matches, or every token when the first
// matches or none does; the name joins them with one space and the key is the
// name lower-cased. A reference with no token has no venue: key is empty.
func venueOf(journalRef string) named {
	tokens := strings.Fields(punctuation.Replace(journalRef))
	if n := slices.IndexFunc(tokens, venueNumber.MatchString); n > 0 {
		tokens = tokens[:n]
	}
	name := strings.Join(tokens, " ")
	return named{key: strings.ToLower(name), name: name}
}

// maxEdgeKeyBytes is the most bytes of an edge's from id, to id, type and
// evidence together that the store indexes; the knowledge client refuses a
// collection holding an edge over it.
const maxEdgeKeyBytes = 2640

// affiliationsOf are the affiliations of candidates, each once by key, in
// order, for the paper whose node id is paper: each candidate with spaces,
// any trailing ",", ";" or "." and a leading "and " trimmed, dropped when
// nothing is left, when it holds no letter or an "@", when it mentions an
// e-mail or correspondence, when the AFFILIATED_WITH edge from paper to its
// node would be over maxEdgeKeyBytes, or when it holds the authorKey of two
// or more of authors as whole words. A candidate whose key an earlier
// candidate had is passed over without these checks.
func affiliationsOf(candidates, authors []string, paper string) []named {
	keys := make([]string, len(authors))
	for i, a := range authors {
		keys[i] = authorKey(a)
	}
	seen := map[string]bool{}
	var out []named
	for _, c := range candidates {
		name := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(c), ",;."))
		name = strings.TrimPrefix(name, "and ")
		lower := strings.ToLower(name)
		if seen[lower] {
			continue
		}
		seen[lower] = true
		switch {
		case !strings.ContainsFunc(name, unicode.IsLetter), strings.Contains(name, "@"),
			strings.Contains(lower, "e-mail"), strings.Contains(lower, "email"), strings.Contains(lower, "correspond"),
			len(paper)+len(affiliationNodeID(lower))+len(edgeAffiliatedWith) > maxEdgeKeyBytes,
			holdsTwo(authorKey(name), keys):
			continue
		}
		out = append(out, named{key: lower, name: name})
	}
	return out
}

// holdsTwo reports whether s holds two or more of keys, each as whole words.
func holdsTwo(s string, keys []string) bool {
	held := 0
	for _, k := range keys {
		if holdsWords(s, k) {
			held++
			if held == 2 {
				return true
			}
		}
	}
	return false
}

// holdsWords reports whether s holds k, which is not empty, where neither the
// character before it nor the one after it is a letter or a digit.
func holdsWords(s, k string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], k)
		if j < 0 {
			return false
		}
		start := i + j
		before, _ := utf8.DecodeLastRuneInString(s[:start])
		after, _ := utf8.DecodeRuneInString(s[start+len(k):])
		if !isWordRune(before) && !isWordRune(after) {
			return true
		}
		i = start + 1
	}
}

// isWordRune reports whether r is a letter or a digit.
func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// authorKey is name lower-cased with whitespace runs folded to one space and
// the ends trimmed.
func authorKey(name string) string {
	return strings.Join(strings.Fields(strings.ToLower(name)), " ")
}
