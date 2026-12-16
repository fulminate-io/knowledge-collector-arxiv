// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient/collectortest"
)

// mcp_test.go — the collector run as an MCP server over stdio,
// driven by the client of mcp_client_test.go.

// An agent's call of the MCP server's tool collects each paper of its list
// into the graph it names, one after another with the server's pause between
// one paper's last request to arXiv and the next one's first, and answers one
// result per paper in the list's order: a collected paper with its body source
// and counts, a paper arXiv does not hold failed with the reason while the
// paper after it is still collected, a paper the list names again skipped,
// naming the entry it repeats, and an entry that is no arXiv id or link failed,
// saying so, with no collection begun for it. A call that gives a progress
// token receives one notifications/progress as each paper finishes, before
// the next paper's first request to arXiv, carrying the token, the count of
// papers finished and the list's length; a call whose token is a number is
// served as one whose token is a string, its notifications carrying that
// number; a call that gives none receives none, and a call whose token is
// null, neither a string nor a number, is refused as invalid params with no
// notification.
func TestTheMCPServerCollectsEachPaperOfACallInOrder(t *testing.T) {
	f := newFixture(t, paperA(), paperPDFOnly())
	f.path = standInPdftotext(t, `printf 'A Paper Submitted as PDF Only\n\nThe first page holds the\npangolin argument.\n\fThe second page cites arXiv:1706.03762 and concludes.\n\f'`)
	svc := collectortest.NewService(t)
	s := startMCP(t, f, svc, []string{"KNOWLEDGE_COLLECTOR_TOKEN=" + svc.Token})
	s.open()

	// arXiv answers the API request of the second paper once the client has
	// read the first notification, and that of the third once it has read the
	// second; a request still held when the test's deadline nears fails it.
	read := []chan struct{}{make(chan struct{}), make(chan struct{})}
	waits := map[string]chan struct{}{"2606.99999": read[0], "2401.00042": read[1]}
	s.onNotification = func(mcpNotification) {
		if k := len(s.notifications); k <= len(read) {
			close(read[k-1])
		}
	}
	deadline := untilTestDeadline(t)
	f.mu.Lock()
	f.hold = func(r fxRequest) {
		if r.Path != "/api/query" {
			return
		}
		q, err := url.ParseQuery(r.Query)
		if err != nil {
			t.Errorf("the API request's query %q does not parse: %v", r.Query, err)
			return
		}
		wait, ok := waits[q.Get("id_list")]
		if !ok {
			return
		}
		select {
		case <-wait:
		case <-deadline.Done():
			t.Errorf("arXiv was asked for %s, and the client had read no notification of the paper before it by the test's end", q.Get("id_list"))
		}
	}
	f.mu.Unlock()

	got := s.collectPapers(map[string]any{"progressToken": "papers-1"}, site+"/abs/2606.22417", "2606.99999", "2401.00042")
	f.mu.Lock()
	f.hold = nil
	f.mu.Unlock()
	if want := []string{"collected", "failed", "collected"}; !slices.Equal(statuses(got), want) {
		t.Fatalf("the results' statuses = %v, want %v: %+v", statuses(got), want, got)
	}
	if n := len(s.notifications); n != 3 {
		t.Errorf("a call of three papers giving a progress token brought %d notifications, want 3", n)
	}
	for i, n := range s.notifications {
		if n.JSONRPC != "2.0" || n.Method != "notifications/progress" || string(n.Params.ProgressToken) != `"papers-1"` || n.Params.Progress != i+1 || n.Params.Total != 3 {
			t.Errorf("notification %d is %s with the token %s, progress %d and total %d, want notifications/progress with the token \"papers-1\", progress %d and total 3",
				i+1, n.Method, n.Params.ProgressToken, n.Params.Progress, n.Params.Total, i+1)
		}
	}
	if want := []string{"2606.22417", "2401.00042"}; !slices.Equal(finishedPapers(svc), want) {
		t.Errorf("the finished collections hold the papers %v, want %v", finishedPapers(svc), want)
	}
	cols := svc.Collections()
	for i, want := range []struct {
		paper, id, version, source string
		col                        int
	}{
		{paper: site + "/abs/2606.22417", id: "2606.22417", version: "1", source: "html", col: 0},
		{paper: "2401.00042", id: "2401.00042", version: "2", source: "pdf", col: 2},
	} {
		r := got[i*2]
		col := cols[want.col]
		if r.Paper != want.paper || r.ArxivID != want.id || r.Version != want.version || r.BodySource != want.source ||
			r.Chunks != len(nodesOf(col, "chunk")) || r.Nodes != len(col.Nodes) || r.Edges != len(col.Edges) {
			t.Errorf("result %d = %+v, want the paper %s, arXiv id %s version %s from %s, and the collection's %d chunks, %d nodes and %d edges",
				i*2, r, want.paper, want.id, want.version, want.source, len(nodesOf(col, "chunk")), len(col.Nodes), len(col.Edges))
		}
	}
	if r := got[1]; r.Paper != "2606.99999" || r.ArxivID != "2606.99999" || !strings.Contains(r.Reason, "arXiv holds no paper 2606.99999") || !strings.Contains(r.Reason, "nothing was written") {
		t.Errorf("the failed result = %+v, want the paper 2606.99999 with the reason that arXiv holds no such paper and nothing was written", r)
	}

	before := len(s.notifications)
	again := s.collectPapers(nil, "2401.00042", site+"/pdf/2401.00042v2.pdf", "arXiv:2401.00042")
	if want := []string{"collected", "skipped", "failed"}; !slices.Equal(statuses(again), want) {
		t.Fatalf("a list naming one paper twice, then an entry that is no arXiv id: statuses = %v, want %v: %+v", statuses(again), want, again)
	}
	if n := len(s.notifications) - before; n != 0 {
		t.Errorf("a call giving no progress token brought %d notifications, want none", n)
	}
	before = len(s.notifications)
	if a := s.call("tools/call", map[string]any{"name": toolName, "arguments": map[string]any{"papers": []string{"2401.00042"}, "graph_name": graphName}, "_meta": map[string]any{"progressToken": nil}}); a.Error == nil || a.Error.Code != -32602 {
		t.Errorf("a call whose progress token is null answered %s %+v, want the invalid-params error -32602", a.Result, a.Error)
	}
	if n := len(s.notifications) - before; n != 0 {
		t.Errorf("a call whose progress token is null brought %d notifications, want none", n)
	}
	for _, token := range []int{7, -3} {
		before = len(s.notifications)
		results := s.collectPapers(map[string]any{"progressToken": token}, "arXiv:2401.00042", "not a paper")
		if want := []string{"failed", "failed"}; !slices.Equal(statuses(results), want) {
			t.Errorf("a call of two entries that are no arXiv id, whose progress token is the number %d: statuses = %v, want %v: %+v", token, statuses(results), want, results)
		}
		sent := s.notifications[before:]
		if len(sent) != 2 {
			t.Errorf("a call of two entries whose progress token is the number %d brought %d notifications, want 2", token, len(sent))
		}
		for i, n := range sent {
			if n.Method != "notifications/progress" || string(n.Params.ProgressToken) != strconv.Itoa(token) || n.Params.Progress != i+1 || n.Params.Total != 2 {
				t.Errorf("notification %d of a call whose progress token is the number %d is %s with the token %s, progress %d and total %d, want notifications/progress with the token %d, progress %d and total 2",
					i+1, token, n.Method, n.Params.ProgressToken, n.Params.Progress, n.Params.Total, token, i+1)
			}
		}
	}
	if r := again[1]; r.ArxivID != "2401.00042" || !strings.Contains(r.Reason, `"2401.00042"`) {
		t.Errorf("the skipped result = %+v, want arXiv id 2401.00042 and a reason naming the entry \"2401.00042\" it repeats", r)
	}
	if r := again[2]; r.ArxivID != "" || !strings.Contains(r.Reason, `"arXiv:2401.00042" is not an arXiv identifier`) {
		t.Errorf("the result of an entry that is no arXiv id = %+v, want no arXiv id and a reason saying the entry is not one", r)
	}
	if n := len(finishedPapers(svc)); n != 3 {
		t.Errorf("%d collections finished after the second call, want 3", n)
	}
	if n := len(svc.Collections()); n != 4 {
		t.Errorf("%d collections began over both calls, want 4: one per paper collected or failed at arXiv", n)
	}

	requests := f.requests("/")
	api := 0
	for i, r := range requests {
		if r.Path != "/api/query" {
			continue
		}
		api++
		if i == 0 {
			continue
		}
		if gap := r.At.Sub(requests[i-1].At); gap < mcpPause {
			t.Errorf("the API request %s came %v after arXiv's previous request %s, want at least the server's pause of %v", r.Query, gap, requests[i-1].Path, mcpPause)
		}
	}
	if api != 4 {
		t.Errorf("the server made %d API requests, want 4: one per paper collected or failed at arXiv, and none for the skipped one or the entry that is no arXiv id", api)
	}
	if code := s.stop(); code != 0 {
		t.Errorf("the MCP server exited %d when its stdin ended, want 0\nstderr:\n%s", code, s.stderrText())
	}
}

// The graph's token reaches the knowledge client and nowhere else: it is no
// argument of the tool, a call giving one is refused, and neither an answer
// the server writes nor a line of its log holds it, through a call whose
// papers are collected, failed and skipped. A call with no papers or no graph
// is refused as well, collecting nothing.
func TestTheMCPServerNeverShowsTheToken(t *testing.T) {
	f := newFixture(t, paperA())
	svc := collectortest.NewService(t)
	s := startMCP(t, f, svc, nil, "--token", svc.Token)
	s.open()

	list := s.call("tools/list", map[string]any{})
	var tools struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema struct {
				Properties           map[string]json.RawMessage `json:"properties"`
				AdditionalProperties *bool                      `json:"additionalProperties"`
			} `json:"inputSchema"`
		} `json:"tools"`
	}
	if list.Error != nil || json.Unmarshal(list.Result, &tools) != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != toolName {
		t.Fatalf("tools/list answered %s %+v, want the one tool %s", list.Result, list.Error, toolName)
	}
	schema := tools.Tools[0].InputSchema
	var props []string
	for name := range schema.Properties {
		props = append(props, name)
	}
	slices.Sort(props)
	if !slices.Equal(props, []string{"graph_name", "papers"}) || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
		t.Errorf("the tool's arguments are %v (additionalProperties %v), want exactly graph_name and papers and no other", props, schema.AdditionalProperties)
	}
	if ping := s.call("ping", map[string]any{}); ping.Error != nil || string(ping.Result) != "{}" {
		t.Errorf("ping answered %s %+v, want the empty result", ping.Result, ping.Error)
	}

	got := s.collectPapers(nil, "2606.22417", "2606.99999", "2606.22417v1")
	if want := []string{"collected", "failed", "skipped"}; !slices.Equal(statuses(got), want) {
		t.Fatalf("the results' statuses = %v, want %v: %+v", statuses(got), want, got)
	}
	for _, c := range []struct {
		name      string
		arguments map[string]any
		names     string
	}{
		{name: "a token", arguments: map[string]any{"papers": []string{"2606.22417"}, "graph_name": graphName, "token": svc.Token}, names: `"token"`},
		{name: "no papers", arguments: map[string]any{"papers": []string{}, "graph_name": graphName}, names: "papers"},
		{name: "no graph", arguments: map[string]any{"papers": []string{"2606.22417"}}, names: "graph_name"},
	} {
		text, isError := s.callTool(c.arguments, nil)
		if !isError || !strings.Contains(text, c.names) {
			t.Errorf("a call with %s answered %q (an error: %v), want an error naming %s", c.name, text, isError, c.names)
		}
	}
	if want := []string{"2606.22417"}; !slices.Equal(finishedPapers(svc), want) {
		t.Errorf("the finished collections hold the papers %v, want only %v", finishedPapers(svc), want)
	}
	if code := s.stop(); code != 0 {
		t.Errorf("the MCP server exited %d when its stdin ended, want 0", code)
	}

	stdout, stderr := s.stdoutText(), s.stderrText()
	if !strings.Contains(stderr, "arXiv holds no paper 2606.99999") {
		t.Errorf("the server's log does not hold the failed paper's message, so it was not the log of this call:\n%s", stderr)
	}
	if strings.Contains(stdout, svc.Token) {
		t.Errorf("an answer of the server holds the token:\n%s", stdout)
	}
	if strings.Contains(stderr, svc.Token) {
		t.Errorf("a line of the server's log holds the token:\n%s", stderr)
	}
}

// A collected paper's result says what was collected in its own fields: the
// paper's version and body source and the counts of the collection's chunks,
// nodes and edges. It holds nothing of the knowledge client's summary of the
// collection, which for every paper says the deletion was refused because the
// walk was incomplete.
func TestTheMCPServerAnswersACollectedPaperByItsCounts(t *testing.T) {
	f := newFixture(t, paperA())
	svc := collectortest.NewService(t)
	svc.FinishSummary = "Collected papers library: 115 nodes, 216 edges, 0 cross-graph edges. nodes 115 (chunk 88, paper 17), edges 216 " +
		"DELETION REFUSED by the server (walk_incomplete): this collect's deletion phase did not run, so rows this collect could not account for are STILL in the graph. " +
		"Nothing was removed from the graph: the collection was marked incomplete (one paper per run)."
	s := startMCP(t, f, svc, []string{"KNOWLEDGE_COLLECTOR_TOKEN=" + svc.Token})
	s.open()

	text, isError := s.callTool(map[string]any{"papers": []string{"2606.22417"}, "graph_name": graphName}, nil)
	for _, refusal := range []string{"DELETION REFUSED", "walk_incomplete"} {
		if strings.Contains(text, refusal) {
			t.Errorf("the answer to a collected paper holds the client's %q, want the result's own fields alone: %s", refusal, text)
		}
	}
	var answer struct {
		Results []paperResult `json:"results"`
	}
	if isError || json.Unmarshal([]byte(text), &answer) != nil || len(answer.Results) != 1 || len(svc.Collections()) != 1 {
		t.Fatalf("collecting 2606.22417 answered %s (an error: %v), want one result, of the one collection", text, isError)
	}
	r, col := answer.Results[0], svc.Collections()[0]
	if r.Status != "collected" || r.Version != "1" || r.BodySource != "html" || r.Chunks == 0 ||
		r.Chunks != len(nodesOf(col, "chunk")) || r.Nodes != len(col.Nodes) || r.Edges != len(col.Edges) {
		t.Errorf("the result = %+v, want 2606.22417 collected, version 1 from html, with the collection's %d chunks, %d nodes and %d edges",
			r, len(nodesOf(col, "chunk")), len(col.Nodes), len(col.Edges))
	}
	if code := s.stop(); code != 0 {
		t.Errorf("the MCP server exited %d when its stdin ended, want 0\nstderr:\n%s", code, s.stderrText())
	}
}

// The server takes the flags every paper's collection shares; a flag each
// call sets itself, such as --graph-name, is refused when the server starts,
// naming the flag, with nothing registered.
func TestTheMCPServerRefusesAFlagEachCallSets(t *testing.T) {
	f := newFixture(t)
	svc := collectortest.NewService(t)
	s := startMCP(t, f, svc, []string{"KNOWLEDGE_COLLECTOR_TOKEN=" + svc.Token}, "--graph-name", graphName)
	if code := s.stop(); code != 2 || !strings.Contains(s.stderrText(), "--graph-name") || !strings.Contains(s.stderrText(), "MCP server") {
		t.Errorf("the MCP server started with --graph-name exited %d with %q, want 2 and the MCP server's refusal naming --graph-name", code, s.stderrText())
	}
	if n := len(svc.Registrations()); n != 0 {
		t.Errorf("the refused server registered %d times", n)
	}
}
