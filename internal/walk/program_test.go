// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient"
	"github.com/fulminate-io/knowledge-contrib/common/collectorclient/collectortest"
	knowledgev1 "github.com/fulminate-io/knowledge-contrib/common/collectorclient/knowledge/v1"

	"github.com/fulminate-io/knowledge-collector-arxiv/internal/arxivapi"
	"github.com/fulminate-io/knowledge-collector-arxiv/internal/mcpserver"
	"github.com/fulminate-io/knowledge-collector-arxiv/internal/walk"
)

// program_test.go — the collector program run against the fixture arXiv and
// a recording collector service, and a model of what the knowledge client's
// store holds after each collection.

// programModeEnv switches this test binary into the collector program, its
// walk reading the fixture at the URL in fixtureURLEnv.
const (
	programModeEnv = "ARXIV_COLLECTOR_WALK_PROGRAM_MODE"
	fixtureURLEnv  = "ARXIV_COLLECTOR_WALK_FIXTURE_URL"
	graphName      = "library"
	graphType      = "papers"
)

// mcpPause is the pause the MCP server these tests run leaves between papers.
const mcpPause = time.Second

func TestMain(m *testing.M) {
	if os.Getenv(programModeEnv) == "1" {
		base := os.Getenv(fixtureURLEnv)
		collector := walk.Collector{Source: func() *arxivapi.Client {
			return arxivapi.NewAt(base, base, &http.Client{Timeout: time.Minute})
		}}
		spec := collectorclient.Spec{Name: graphType, Summary: "One arXiv paper by URL"}
		if len(os.Args) > 1 && os.Args[1] == "mcp" {
			os.Exit(mcpserver.Main(spec, collector, os.Args[2:], mcpPause))
		}
		os.Exit(collectorclient.Main(spec, collector))
	}
	collectortest.VerifyNoGoroutineLeaks(m)
}

// untilTestDeadline is a context that ends a tenth of the remaining time
// before the test's deadline.
func untilTestDeadline(t *testing.T) context.Context {
	t.Helper()
	deadline, ok := t.Deadline()
	if !ok {
		return t.Context()
	}
	ctx, cancel := context.WithDeadline(t.Context(), deadline.Add(-time.Until(deadline)/10))
	t.Cleanup(cancel)
	return ctx
}

// run is one run of the program: its exit status, what it wrote, and the
// collection it began, nil when it began none.
type run struct {
	code           int
	stdout, stderr string
	col            *collectortest.Collection
}

// store models what the knowledge client's store holds after a sequence of
// collections of one graph, by the rules observed on the knowledge client's
// collector service: a sent node replaces the node of its id and
// its outgoing edges; an unsent node and its edges stay; an edge whose target
// is no node is kept; a complete collection removes every node it did not
// send; an unfinished collection writes nothing. A node a collection names for
// removal goes with every edge from it and to it before the collection's rows
// are written (observed on the store's delete by id).
type store struct {
	nodes map[string]*knowledgev1.CollectorNode
	out   map[string][]*knowledgev1.CollectorEdge
}

func (s *store) apply(col collectortest.Collection) {
	if !col.Finished {
		return
	}
	for _, id := range col.RemoveNodeIDs {
		delete(s.nodes, id)
		delete(s.out, id)
		for from, edges := range s.out {
			s.out[from] = slices.DeleteFunc(edges, func(e *knowledgev1.CollectorEdge) bool { return e.GetToId() == id })
		}
	}
	sent := map[string]bool{}
	for _, n := range col.Nodes {
		sent[n.GetId()] = true
		s.nodes[n.GetId()] = n
		delete(s.out, n.GetId())
	}
	for _, e := range col.Edges {
		s.out[e.GetFromId()] = append(s.out[e.GetFromId()], e)
	}
	if col.Complete {
		for id := range s.nodes {
			if !sent[id] {
				delete(s.nodes, id)
				delete(s.out, id)
			}
		}
	}
}

// from returns the ids of the nodes in the store an edge of typ reaches from
// id, sorted.
func (s *store) from(id, typ string) []string {
	var out []string
	for _, e := range s.out[id] {
		if e.GetType() == typ && s.nodes[e.GetToId()] != nil {
			out = append(out, e.GetToId())
		}
	}
	slices.Sort(out)
	return out
}

// into returns the ids of the nodes in the store holding an edge of typ to id,
// sorted.
func (s *store) into(id, typ string) []string {
	var out []string
	for from, edges := range s.out {
		for _, e := range edges {
			if e.GetType() == typ && e.GetToId() == id && s.nodes[from] != nil {
				out = append(out, from)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// collected returns the ids of the store's paper nodes that are not stubs,
// sorted.
func (s *store) collected() []string {
	var out []string
	for _, id := range s.ofType("paper") {
		if s.nodes[id].GetMetadata()["stub"] != "true" {
			out = append(out, id)
		}
	}
	return out
}

// stubs returns the ids of the store's stub paper nodes, sorted.
func (s *store) stubs() []string {
	var out []string
	for _, id := range s.ofType("paper") {
		if s.nodes[id].GetMetadata()["stub"] == "true" {
			out = append(out, id)
		}
	}
	return out
}

// ofType returns the ids of the store's nodes of typ, sorted.
func (s *store) ofType(typ string) []string {
	var out []string
	for id, n := range s.nodes {
		if n.GetType() == typ {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// session is the fixture arXiv, the collector service and the modeled store
// the program's runs share, the graph type the runs collect into, and the
// flags every run passes last.
type session struct {
	f         *fixture
	svc       *collectortest.Service
	st        *store
	graphType string
	flags     []string
}

func newSession(t *testing.T, papers ...*fxPaper) *session {
	t.Helper()
	return &session{
		f:         newFixture(t, papers...),
		svc:       collectortest.NewService(t),
		st:        &store{nodes: map[string]*knowledgev1.CollectorNode{}, out: map[string][]*knowledgev1.CollectorEdge{}},
		graphType: graphType,
	}
}

// collect runs the program once on url, with --graph-type when the session's
// graph type is not papers, then the session's flags. Before the run the
// service's context is set to the modeled store under the session's graph
// type, as the knowledge client answers a collector that declares its own
// graph type; after it, a finished collection is applied to the store.
func (s *session) collect(t *testing.T, url string) run {
	t.Helper()
	g := &knowledgev1.CollectorContextGraph{GraphName: graphName}
	for _, id := range s.st.ofType("paper") {
		n := s.st.nodes[id]
		g.Nodes = append(g.Nodes, &knowledgev1.CollectorContextNode{Id: n.GetId(), Type: n.GetType(), SymbolName: n.GetSymbolName(), Content: n.GetContent(), Metadata: n.GetMetadata()})
	}
	s.svc.Context = map[string]*knowledgev1.CollectorContextFamily{}
	if len(g.Nodes) > 0 {
		s.svc.Context[s.graphType] = &knowledgev1.CollectorContextFamily{Graphs: []*knowledgev1.CollectorContextGraph{g}}
	}
	var flags []string
	if s.graphType != graphType {
		flags = []string{"--graph-type", s.graphType}
	}
	flags = append(flags, s.flags...)
	began := len(s.svc.Collections())
	got := runProgram(t, s.f, s.svc, `{"url":`+quote(url)+`}`, flags...)
	if cols := s.svc.Collections(); len(cols) > began {
		got.col = &cols[began]
		s.st.apply(cols[began])
	}
	return got
}

// landed collects url, which must exit 0 with a finished collection.
func (s *session) landed(t *testing.T, url string) collectortest.Collection {
	t.Helper()
	got := s.collect(t, url)
	if got.code != 0 {
		t.Fatalf("collecting %s exited %d\nstdout: %s\nstderr: %s", url, got.code, got.stdout, got.stderr)
	}
	if got.col == nil || !got.col.Finished {
		t.Fatalf("collecting %s exited 0 without a finished collection: %s", url, got.stderr)
	}
	return *got.col
}

func quote(s string) string {
	out := []byte{'"'}
	for _, c := range []byte(s) {
		if c == '"' || c == '\\' {
			out = append(out, '\\')
		}
		out = append(out, c)
	}
	return string(append(out, '"'))
}

// runProgram runs the collector program with --graph-name library, params and
// the flags after them.
func runProgram(t *testing.T, f *fixture, svc *collectortest.Service, params string, flags ...string) run {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("resolving the test binary: %v", err)
	}
	dir := t.TempDir()
	stdoutPath, stderrPath := filepath.Join(dir, "stdout"), filepath.Join(dir, "stderr")
	stdout, err := os.Create(stdoutPath)
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := os.Create(stderrPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(untilTestDeadline(t), self, append([]string{"--graph-name", graphName, "--params", params}, flags...)...)
	path := os.Getenv("PATH")
	if f.path != "" {
		path = f.path
	}
	cmd.Env = []string{
		programModeEnv + "=1",
		fixtureURLEnv + "=" + f.server.URL,
		"KNOWLEDGE_CLIENT_URL=" + svc.URL,
		"KNOWLEDGE_COLLECTOR_TOKEN=" + svc.Token,
		"PATH=" + path,
	}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	runErr := cmd.Run()
	_ = stdout.Close()
	_ = stderr.Close()
	out, _ := os.ReadFile(stdoutPath)
	errOut, _ := os.ReadFile(stderrPath)
	got := run{stdout: string(out), stderr: string(errOut)}
	if runErr != nil {
		var exit *exec.ExitError
		if !errors.As(runErr, &exit) || exit.ExitCode() < 0 {
			t.Fatalf("running the program: %v\nstdout: %s\nstderr: %s", runErr, out, errOut)
		}
		got.code = exit.ExitCode()
	}
	return got
}

// standInPdftotext writes a program named pdftotext into a new directory and
// returns the directory. The program records its arguments in the file
// pdftotext.args, its environment in pdftotext.env and its standard input in
// pdftotext.stdin beside itself, then runs body, a /bin/sh fragment that
// writes what pdftotext would.
func standInPdftotext(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" > \"$0.args\"\n/usr/bin/env > \"$0.env\"\n/bin/cat > \"$0.stdin\"\n" + body + "\n"
	if err := os.WriteFile(filepath.Join(dir, "pdftotext"), []byte(script), 0o700); err != nil { //nolint:gosec // G306: the collector runs this stand-in, so its owner must be able to execute it
		t.Fatal(err)
	}
	return dir
}
