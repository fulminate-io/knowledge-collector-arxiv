// SPDX-License-Identifier: Apache-2.0

// Command refscan lists the lines and file paths of a git work tree that name
// a reference internal to the project this code came from: a tracker id, a
// knowledge-graph node id or short node reference, a path into the repository
// the code was moved out of, or a requirement number in a test file's name, a
// Go comment or a Go test's name.
//
//	go run ./tools/refscan [DIR]
//
// It reads the path and the content of every file `git ls-files` lists in
// DIR, "." when DIR is not given, a symbolic link's content being the text of
// its target, and prints one line per hit: "path:line: rule: text", or
// "path: rule: text" for a hit on the path, the text being the path, or its
// base name for the requirement-file rule. Exit status: 0 no hit; 1 one or
// more hits; 2 a usage error, or git or a read failed, named on stderr.
package main

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	root := "."
	switch len(os.Args) {
	case 1:
	case 2:
		root = os.Args[1]
	default:
		_, _ = fmt.Fprintln(os.Stderr, "usage: refscan [DIR]")
		os.Exit(2)
	}
	os.Exit(run(root, os.Stdout, os.Stderr))
}

// run scans the files git lists in root, prints each hit to stdout and
// returns the exit status.
func run(root string, stdout, stderr io.Writer) int {
	var gitErr bytes.Buffer
	cmd := exec.Command("git", "ls-files", "-z")
	cmd.Dir = root
	cmd.Env = gitEnv()
	cmd.Stderr = &gitErr
	list, err := cmd.Output()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "refscan: git ls-files in %s: %v: %s\n", root, err, bytes.TrimSpace(gitErr.Bytes()))
		return 2
	}
	var hits []Hit
	for name := range strings.SplitSeq(string(list), "\x00") {
		if name == "" {
			continue
		}
		content, err := read(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "refscan: %v\n", err)
			return 2
		}
		hits = append(hits, ScanName(name)...)
		hits = append(hits, ScanContent(name, content)...)
	}
	for _, h := range hits {
		if h.Line == 0 {
			_, _ = fmt.Fprintf(stdout, "%s: %s: %s\n", h.Path, h.Rule, h.Text)
		} else {
			_, _ = fmt.Fprintf(stdout, "%s:%d: %s: %s\n", h.Path, h.Line, h.Rule, h.Text)
		}
	}
	if len(hits) > 0 {
		return 1
	}
	return 0
}

// gitEnv is the environment git runs in: PATH and HOME from this process and
// no other variable, so no inherited GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE or
// other GIT_* variable points git away from its working directory.
func gitEnv() []string {
	var env []string
	for _, key := range []string{"PATH", "HOME"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// read returns the content of the file at path, or the text of its target
// when it is a symbolic link.
func read(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		return []byte(target), err
	}
	return os.ReadFile(path)
}
