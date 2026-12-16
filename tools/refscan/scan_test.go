// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The planted values below are made up, and each line a rule fires on is
// joined from parts so that the scan of this file finds nothing.

// Each rule fires on the line it describes and stays silent on the near
// misses: a sha256 or SHA-512 sum, an arXiv id, the client module's require
// line and the product name the README uses.
func TestScanRules(t *testing.T) {
	hex16 := "0123456789abcdef"
	for _, row := range []struct {
		name, path, content string
		want                []string
	}{
		{name: "Tracker", path: "x.md", content: "see " + "FUL" + "-123", want: []string{"tracker"}},
		{name: "NodeID", path: "x.md", content: "node " + strings.Repeat("0a1b2c3d", 4), want: []string{"node-id"}},
		{name: "NodeRefAfterTypeWord", path: "x.md", content: "per " + "decision" + " " + "0a1b2c3d.", want: []string{"node-ref"}},
		{name: "NodeRefAtLineEnd", path: "x.md", content: "the " + "plan" + " " + "deadbeef", want: []string{"node-ref"}},
		{name: "NodeRefAfterCapitalizedTypeWord", path: "x.md", content: "Decision" + " " + "0a1b2c3d", want: []string{"node-ref"}},
		{name: "TypeWordBeforeWords", path: "x.md", content: "a plan of eight steps", want: nil},
		{name: "ImportPathIntoOldRepository", path: "x.go", content: `import "github.com/fulminate-io/` + `knowledge/cmd/x"`, want: []string{"knowledge-path"}},
		{name: "PathIntoOldCollectorsDirectory", path: "x.md", content: "moved out of " + "cmd/" + "collectors-internal/arxiv", want: []string{"knowledge-path"}},
		{name: "TrackerInPath", path: "notes/" + "FUL" + "-12.md", content: "", want: []string{"tracker"}},
		{name: "NodeIDInPath", path: strings.Repeat("0a1b2c3d", 4) + ".txt", content: "", want: []string{"node-id"}},
		{name: "OldCollectorsDirectoryInPath", path: "cmd/" + "collectors-internal/arxiv/a.txt", content: "", want: []string{"knowledge-path"}},
		{name: "TestFileNamedForRequirements", path: "internal/walk/" + "requirements" + "_body_test.go", content: "", want: []string{"requirement-file"}},
		{name: "RequirementNumberOpeningComment", path: "x_test.go", content: "// " + "R" + "11: a summary", want: []string{"requirement-number"}},
		{name: "RequirementNumberInTestName", path: "x_test.go", content: "func Test" + "R" + "2Links(t *testing.T) {", want: []string{"requirement-number"}},
		{name: "RequirementNumberAfterSlashesOutsideGo", path: "x.md", content: "see https://example.org/" + "R" + "2 for it", want: nil},
		{name: "SHA256ChecksumLine", path: "checksums.txt", content: strings.Repeat(hex16, 4) + "  knowledge-collector-papers-linux-amd64.tar.gz", want: nil},
		{name: "SHA512ChecksumLine", path: "checksums.txt", content: strings.Repeat(hex16, 8) + "  knowledge-collector-papers-linux-amd64.tar.gz", want: nil},
		{name: "ArxivIDs", path: "x.md", content: "arXiv:2206.04615 and https://arxiv.org/abs/2206.04615v3", want: nil},
		{name: "ClientModuleRequireLine", path: "go.mod", content: "\tgithub.com/fulminate-io/knowledge-contrib/common/collectorclient v0.0.0-20261214022854-43d7f589ed8f", want: nil},
		{name: "ProductTheTokenComesFrom", path: "x.md", content: "the token is provided by Fulminate Desktop's Collectors page", want: nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			hits := append(ScanName(row.path), ScanContent(row.path, []byte(row.content))...)
			var got []string
			for _, h := range hits {
				if !slices.Contains(got, h.Rule) {
					got = append(got, h.Rule)
				}
			}
			slices.Sort(got)
			want := slices.Clone(row.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s %q fired %v, want %v (hits %+v)", row.path, row.content, got, want, hits)
			}
		})
	}
}

// A scan that cannot list the tree's files stops with status 2 and says why,
// so a checkout that is not a git work tree never reads as a clean tree.
func TestOutsideAGitTreeTheScanStops(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(t.TempDir(), &out, &errOut); code != 2 || errOut.Len() == 0 {
		t.Fatalf("run outside a git work tree = %d, stdout %q, stderr %q; want 2 with a line on stderr", code, out.String(), errOut.String())
	}
}

// A GIT_DIR this process inherits does not turn the scan of a directory that
// is not a git work tree into a scan of that repository.
func TestAnInheritedGitDirDoesNotRedirectTheScan(t *testing.T) {
	other := t.TempDir()
	gitIn(t, other, "init", "-q")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	var out, errOut bytes.Buffer
	if code := run(t.TempDir(), &out, &errOut); code != 2 || errOut.Len() == 0 {
		t.Fatalf("run outside a git work tree under GIT_DIR = %d, stdout %q, stderr %q; want 2 with a line on stderr", code, out.String(), errOut.String())
	}
}

// gitIn runs git with args in dir, in the environment the scan gives git.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// A tracked symbolic link is scanned as git holds it, the text of its target,
// even when the target is a directory.
func TestALinkIsScannedAsItsTarget(t *testing.T) {
	dir := t.TempDir()
	// The target directory holds no file, so git tracks the link alone and
	// the tracker id in the target's name is read only through the link.
	target := "FUL" + "-7"
	if err := os.Mkdir(filepath.Join(dir, target), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", ".")
	var out, errOut bytes.Buffer
	code := run(dir, &out, &errOut)
	want := "link:1: tracker: " + target + "\n"
	if code != 1 || out.String() != want || errOut.Len() != 0 {
		t.Fatalf("run = %d, stdout %q, stderr %q; want 1, stdout %q and no stderr", code, out.String(), errOut.String(), want)
	}
}
