// SPDX-License-Identifier: Apache-2.0

package main

import (
	"path"
	"regexp"
	"strings"
)

// Hit is one line, or one file path, a rule fires on. Line is 0 for a file
// path.
type Hit struct {
	Path string
	Line int
	Rule string
	Text string
}

// The two literals the knowledge-path rule looks for, each written in two
// parts so that this file holds neither.
const (
	knowledgeRepo = "fulminate-io/" + "knowledge"
	collectorsDir = "cmd/" + "collectors"
)

var (
	// trackerRE is a tracker id: the letters FUL, a hyphen and digits.
	trackerRE = regexp.MustCompile(`FUL-[0-9]+`)
	// alnumRE is a run of ASCII letters and digits; a node id is such a run
	// of exactly 32 lowercase hexadecimal digits.
	alnumRE = regexp.MustCompile(`[0-9A-Za-z]+`)
	// nodeRefRE is a node type word, in any case, then spaces or tabs, then
	// exactly 8 lowercase hexadecimal digits that no letter or digit follows.
	nodeRefRE = regexp.MustCompile(`(?i:\b(?:decision|finding|ticket|thought|plan|research|question))[ \t]+[0-9a-f]{8}(?:[^0-9A-Za-z]|$)`)
	// knowledgePathRE is the old repository's path where no hyphen, letter,
	// digit or underscore follows it, or the old collectors directory.
	knowledgePathRE = regexp.MustCompile(regexp.QuoteMeta(knowledgeRepo) + `(?:[^-0-9A-Za-z_]|$)|` + regexp.QuoteMeta(collectorsDir))
	// requirementFileRE is a test file's base name that starts with
	// requirements and an underscore, or is requirements_test.go.
	requirementFileRE = regexp.MustCompile(`^requirements(?:_.*)?_test\.go$`)
	// commentNumberRE is a word of a capital R and digits.
	commentNumberRE = regexp.MustCompile(`\bR[0-9]+\b`)
	// testNameRE captures the name of a declared function that starts with
	// Test.
	testNameRE = regexp.MustCompile(`\bfunc (?:\([^)]*\) )?(Test\w*)`)
	// nameNumberRE is a capital R and digits standing as one word of a
	// mixed-case name: no capital before it and no lowercase letter after it.
	nameNumberRE = regexp.MustCompile(`(?:^|[^A-Z])R[0-9]+(?:[^a-z]|$)`)
)

// ScanName returns the hits on the path p itself: the requirement-file rule
// on its base name, then each of the tracker, node-id, node-ref and
// knowledge-path rules that fires on the whole path.
func ScanName(p string) []Hit {
	var hits []Hit
	if base := path.Base(p); requirementFileRE.MatchString(base) {
		hits = append(hits, Hit{Path: p, Rule: "requirement-file", Text: base})
	}
	for _, rule := range lineRules(p, false) {
		hits = append(hits, Hit{Path: p, Rule: rule, Text: p})
	}
	return hits
}

// ScanContent returns one hit per rule that fires on a line of content, in
// line order. The requirement-number rule reads only files whose path ends
// in .go.
func ScanContent(p string, content []byte) []Hit {
	isGo := strings.HasSuffix(p, ".go")
	var hits []Hit
	for i, line := range strings.Split(string(content), "\n") {
		for _, rule := range lineRules(line, isGo) {
			hits = append(hits, Hit{Path: p, Line: i + 1, Rule: rule, Text: strings.TrimSpace(line)})
		}
	}
	return hits
}

// lineRules returns the names of the rules that fire on line.
func lineRules(line string, isGo bool) []string {
	var rules []string
	if trackerRE.MatchString(line) {
		rules = append(rules, "tracker")
	}
	if hasNodeID(line) {
		rules = append(rules, "node-id")
	}
	if nodeRefRE.MatchString(line) {
		rules = append(rules, "node-ref")
	}
	if knowledgePathRE.MatchString(line) {
		rules = append(rules, "knowledge-path")
	}
	if isGo && hasRequirementNumber(line) {
		rules = append(rules, "requirement-number")
	}
	return rules
}

// hasNodeID reports whether line holds a run of letters and digits that is
// exactly 32 lowercase hexadecimal digits.
func hasNodeID(line string) bool {
	for _, run := range alnumRE.FindAllString(line, -1) {
		if len(run) == 32 && strings.Trim(run, "0123456789abcdef") == "" {
			return true
		}
	}
	return false
}

// hasRequirementNumber reports whether a word of a capital R and digits
// stands after the first // of line, or inside the name of a function line
// declares whose name starts with Test.
func hasRequirementNumber(line string) bool {
	if _, comment, ok := strings.Cut(line, "//"); ok && commentNumberRE.MatchString(comment) {
		return true
	}
	for _, m := range testNameRE.FindAllStringSubmatch(line, -1) {
		if nameNumberRE.MatchString(m[1]) {
			return true
		}
	}
	return false
}
