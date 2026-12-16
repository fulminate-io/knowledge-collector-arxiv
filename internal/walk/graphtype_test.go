// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient/collectortest"
)

// A citation under a --settings-file that does not ask for the context of the graph
// type the run collects into: a file printed under another graph type, or
// one with its context request removed, ends the run on the paper citing a
// collected paper with exit 2 naming the graph types, before anything is
// registered or collected, so the collected paper is never replaced by a
// stub; the file is left as it was.
func TestASettingsFileWithoutTheRunsOwnContextIsRefusedAndTheHeldPaperStays(t *testing.T) {
	for _, row := range []struct {
		name, printedUnder, runUnder string
		removeContext                bool
		named                        []string
	}{
		{name: "printed_under_papers_run_under_research", printedUnder: graphType, runUnder: "research",
			named: []string{`"papers"`, `"research"`}},
		{name: "printed_under_research_run_under_papers", printedUnder: "research", runUnder: graphType,
			named: []string{`"research"`, `"papers"`}},
		{name: "context_removed", printedUnder: "research", runUnder: "research", removeContext: true,
			named: []string{"no graph type's context", `"research"`}},
	} {
		t.Run(row.name, func(t *testing.T) {
			a, b := paperID("2606.22417"), paperID("1706.03762")
			s := newSession(t, paperA(), paperB())
			s.graphType = row.runUnder
			s.landed(t, site+"/abs/1706.03762")
			printed := runProgram(t, s.f, collectortest.NewService(t), `{}`, "--print-settings", "--graph-type", row.printedUnder)
			if printed.code != 0 {
				t.Fatalf("--print-settings exited %d: %s", printed.code, printed.stderr)
			}
			raw := []byte(printed.stdout)
			if row.removeContext {
				var settings map[string]any
				if err := json.Unmarshal(raw, &settings); err != nil {
					t.Fatal(err)
				}
				if _, ok := settings["context"]; !ok {
					t.Fatalf("the printed settings carry no context to remove:\n%s", raw)
				}
				delete(settings, "context")
				var err error
				if raw, err = json.Marshal(settings); err != nil {
					t.Fatal(err)
				}
			}
			file := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(file, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			registered, collected := len(s.svc.Registrations()), len(s.svc.Collections())
			s.flags = []string{"--settings-file", file}
			got := s.collect(t, site+"/abs/2606.22417")
			if got.code != 2 || len(s.svc.Registrations()) != registered || len(s.svc.Collections()) != collected {
				t.Fatalf("collecting %s with the settings printed under %s exited %d with %d registrations and %d collections after %d and %d; "+
					"want exit 2 with nothing registered or collected\nstderr: %s",
					a, row.printedUnder, got.code, len(s.svc.Registrations()), len(s.svc.Collections()), registered, collected, got.stderr)
			}
			for _, want := range row.named {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr %q does not name %s", got.stderr, want)
				}
			}
			if n := s.st.nodes[b]; n.GetMetadata()["stub"] != "" || n.GetContent() == "" || len(s.st.from(b, "HAS_CHUNK")) == 0 {
				t.Errorf("%s has stub=%q, %d bytes of content and the chunks %v; the paper collected first must stay collected",
					b, n.GetMetadata()["stub"], len(n.GetContent()), s.st.from(b, "HAS_CHUNK"))
			}
			after, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != string(raw) {
				t.Errorf("the settings file reads %q after the run, want it as written", after)
			}
		})
	}
}

// Under --graph-type research: the papers the graph holds are
// read from the graph type the run collects into, so a paper collected before
// a paper citing it stays collected, and a shorter revision of a paper
// collected again names the earlier revision's chunks past its end for
// removal, which leaves the graph.
func TestUnderAnotherGraphTypeTheHeldPapersAreReadFromThatType(t *testing.T) {
	const research = "research"
	a, b := paperID("2606.22417"), paperID("1706.03762")
	s := newSession(t, paperA(), paperB())
	s.graphType = research
	if col := s.landed(t, site+"/abs/1706.03762"); col.GraphType != research {
		t.Fatalf("the collection is of graph type %q, want %q", col.GraphType, research)
	}
	s.landed(t, site+"/abs/2606.22417")
	if n := s.st.nodes[b]; n.GetMetadata()["stub"] != "" || n.GetContent() == "" || len(s.st.from(b, "HAS_CHUNK")) == 0 {
		t.Errorf("%s has stub=%q, %d bytes of content and the chunks %v after %s, which cites it, was collected; "+
			"the paper collected first must stay collected", b, n.GetMetadata()["stub"], len(n.GetContent()), s.st.from(b, "HAS_CHUNK"), a)
	}
	if got := s.st.from(a, "CITES"); !slices.Contains(got, b) {
		t.Errorf("%s reaches %v over CITES, want %s among them", a, got, b)
	}

	v2 := paperA()
	v2.version, v2.updated = 2, "2026-07-01T00:00:00Z"
	v2.sections = []fxSection{
		{number: "1", title: "Introduction", paras: []string{"The second version opens with the axolotl claim."}},
		{number: "2", title: "Results", paras: []string{"The second version ends here."}},
	}
	s.f.set(v2)
	col := s.landed(t, site+"/abs/2606.22417")
	if got := col.RemoveNodeIDs; !slices.Equal(got, []string{chunkID(3), chunkID(4), chunkID(5)}) {
		t.Errorf("the shorter revision's collection named the removals %v, want chunks 3 to 5 of the earlier revision", got)
	}
	var mine []string
	for _, cid := range s.st.ofType("chunk") {
		if strings.HasPrefix(cid, a+"#") {
			mine = append(mine, cid)
		}
	}
	if !slices.Equal(mine, []string{chunkID(1), chunkID(2)}) {
		t.Errorf("the paper's chunks in the graph are %v, want the two of revision 2", mine)
	}
}
