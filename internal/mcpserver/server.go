// SPDX-License-Identifier: Apache-2.0

// Package mcpserver serves the arXiv collector as a Model Context Protocol
// server on stdin and stdout. Its one tool, collect_arxiv_papers, collects
// each paper of a list into a graph, one after another, each as the collector
// program collects one paper: collectorclient.Run with the server's flags, the
// graph's name and the paper's link.
package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient"
	"github.com/fulminate-io/knowledge-contrib/common/collectorclient/tlsprofile"

	"github.com/fulminate-io/knowledge-collector-arxiv/internal/arxivapi"
	"github.com/fulminate-io/knowledge-collector-arxiv/internal/walk"
)

// toolName is the name of the server's one tool.
const toolName = "collect_arxiv_papers"

// The statuses of a paper's result.
const (
	statusCollected = "collected"
	statusSkipped   = "skipped"
	statusFailed    = "failed"
)

// absLink is the start of the link the server gives each paper's collection
// as its url param, followed by the paper's arXiv id.
const absLink = "https://arxiv.org/abs/"

// serverFlag is a flag the server takes; value marks one that takes a value.
type serverFlag struct {
	name  string
	value bool
}

// serverFlags are the flags the server takes and passes to the collection of
// every paper, in the order its refusal names them.
var serverFlags = []serverFlag{{"client-url", true}, {"token", true}, {"token-file", true}, {"graph-type", true}, {"embeddable", false}, {"settings-file", true}}

// tool is the server's one tool as tools/list describes it.
var tool = map[string]any{
	"name": toolName,
	"description": "Collect arXiv papers into a graph of the knowledge client, one after another: each paper's entry, its full text cut into chunks, " +
		"and its authors, subjects, venue, affiliations and the arXiv papers it cites. Answers one result per paper, in the list's order: " +
		"collected, with its body source (html or pdf) and counts; skipped, when the list names the paper again; or failed, with the reason. " +
		"A paper that fails does not stop the others.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"papers": map[string]any{
				"type": "array", "minItems": 1, "items": map[string]any{"type": "string"},
				"description": "the papers, each an arXiv id (2606.22417 or hep-th/9901001, with an optional version such as v2) " +
					"or an arXiv paper link (https://arxiv.org/abs/<id>, /pdf/<id> or /html/<id>)",
			},
			"graph_name": map[string]any{"type": "string", "description": "the graph to collect the papers into, such as library, inside the server's graph type"},
		},
		"required":             []string{"papers", "graph_name"},
		"additionalProperties": false,
	},
}

// Main serves the collector c over stdin and stdout with the flags in args,
// the process environment and stderr, beginning each paper's walk no sooner
// than pause after the previous walk returned. It answers the exit status: 0
// when stdin ends; 1 when the TLS profile cannot be put on
// http.DefaultTransport, stdin cannot be read or an answer or a notification
// cannot be written; 2 when args holds an argument that is not a flag the
// server takes.
func Main(spec collectorclient.Spec, c collectorclient.Collector[walk.Params], args []string, pause time.Duration) int {
	logf := func(format string, a ...any) {
		fmt.Fprintf(os.Stderr, "%s MCP server: %s\n", spec.Name, fmt.Sprintf(format, a...))
	}
	if err := checkFlags(args); err != nil {
		logf("%v", err)
		return 2
	}
	if err := tlsprofile.Apply(); err != nil {
		logf("%v", err)
		return 1
	}
	s := &server{spec: spec, walker: &paced{c: c, pause: pause}, flags: args}
	s.version = versionOf(spec, s.walker)
	in := bufio.NewReader(os.Stdin)
	for {
		line, readErr := in.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			// A notification's answer is empty, and writing it writes nothing.
			answer, err := s.answer(line)
			if err == nil {
				err = s.notifyErr
			}
			if err == nil {
				_, err = os.Stdout.Write(answer)
			}
			if err != nil {
				logf("answering a request: %v", err)
				return 1
			}
		}
		switch {
		case errors.Is(readErr, io.EOF):
			return 0
		case readErr != nil:
			logf("reading stdin: %v", readErr)
			return 1
		}
	}
}

// checkFlags refuses the first argument of args that is not one of
// serverFlags, naming the flag and never a value.
func checkFlags(args []string) error {
	names := make([]string, len(serverFlags))
	for i, f := range serverFlags {
		names[i] = "--" + f.name
	}
	takes := strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	for i := 0; i < len(args); i++ {
		if !strings.HasPrefix(args[i], "-") {
			return fmt.Errorf("argument %d is not a flag: the MCP server takes %s", i+1, takes)
		}
		name, _, inline := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		k := slices.IndexFunc(serverFlags, func(f serverFlag) bool { return f.name == name })
		if k < 0 {
			return fmt.Errorf("--%s is not a flag the MCP server takes: it takes %s, and each call names its graph and its papers", name, takes)
		}
		if serverFlags[k].value && !inline {
			i++
		}
	}
	return nil
}

// versionOf is the last word of the version banner collector c prints.
func versionOf(spec collectorclient.Spec, c collectorclient.Collector[walk.Params]) string {
	var banner bytes.Buffer
	collectorclient.Run(context.Background(), []string{"--version"}, os.LookupEnv, &banner, io.Discard, spec, c)
	v := strings.TrimSpace(banner.String())
	return v[strings.LastIndex(v, " ")+1:]
}

// server answers the requests of one MCP client.
type server struct {
	spec    collectorclient.Spec
	walker  *paced
	flags   []string
	version string
	// notifyErr is the error of the first notification that could not be
	// written; notify writes nothing once it is set.
	notifyErr error
}

// notify writes the notification method with params to stdout as one line,
// unless an earlier notification could not be written, and keeps the error
// in notifyErr when it cannot be written.
func (s *server) notify(method string, params any) {
	if s.notifyErr != nil {
		return
	}
	line, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	if err == nil {
		_, err = os.Stdout.Write(append(line, '\n'))
	}
	if err != nil {
		s.notifyErr = fmt.Errorf("writing the notification %s: %w", method, err)
	}
}

// request is one JSON-RPC message the client sent: a request, or a
// notification when it has no id.
type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// rpcError is a JSON-RPC error.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// reply is one JSON-RPC answer: its result, or its error.
type reply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// answer is the encoded answer to line, one JSON-RPC message, ending in a
// newline; nil for a notification, which takes none. A line that is not a
// JSON-RPC message is answered with the error -32700 and the id null.
func (s *server) answer(line []byte) ([]byte, error) {
	a := reply{JSONRPC: "2.0", ID: json.RawMessage("null")}
	var req request
	switch err := json.Unmarshal(line, &req); {
	case err != nil:
		a.Error = &rpcError{Code: -32700, Message: "the message is not a JSON-RPC request: " + err.Error()}
	case len(req.ID) == 0:
		return nil, nil
	default:
		a.ID = req.ID
		a.Result, a.Error = s.result(req)
	}
	out, err := json.Marshal(a)
	if err != nil {
		return nil, fmt.Errorf("encoding the answer to %s: %w", req.Method, err)
	}
	return append(out, '\n'), nil
}

// result answers req: initialize, ping, tools/list and tools/call, and the
// error -32601 for any other method.
func (s *server) result(req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.ProtocolVersion == "" {
			return nil, &rpcError{Code: -32602, Message: "the initialize request names no protocolVersion"}
		}
		return map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "knowledge-collector-" + s.spec.Name, "version": s.version},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": []any{tool}}, nil
	case "tools/call":
		return s.call(req.Params)
	}
	return nil, &rpcError{Code: -32601, Message: fmt.Sprintf("the server serves no method %q", req.Method)}
}

// call runs a tools/call of the server's tool, with the progress token its
// _meta gives, if any. A call of another tool, or one whose progress token is
// neither a JSON string nor a JSON number, is the error -32602; arguments the
// tool refuses are a result that is an error, naming what is wrong.
func (s *server) call(params json.RawMessage) (any, *rpcError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		Meta      struct {
			ProgressToken json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &rpcError{Code: -32602, Message: "the tools/call params are not a tool's name and arguments: " + err.Error()}
	}
	if p.Name != toolName {
		return nil, &rpcError{Code: -32602, Message: fmt.Sprintf("the server has no tool %q; its one tool is %s", p.Name, toolName)}
	}
	if tok := p.Meta.ProgressToken; len(tok) > 0 && tok[0] != '"' && tok[0] != '-' && (tok[0] < '0' || tok[0] > '9') {
		return nil, &rpcError{Code: -32602, Message: "the _meta progressToken is neither a string nor a number: " + string(tok)}
	}
	a, err := decodeArguments(p.Arguments)
	if err != nil {
		return toolResult(err.Error(), true), nil
	}
	text, err := json.Marshal(struct {
		Results []paperResult `json:"results"`
	}{Results: s.collect(a, p.Meta.ProgressToken)})
	if err != nil {
		return nil, &rpcError{Code: -32603, Message: "encoding the results: " + err.Error()}
	}
	return toolResult(string(text), false), nil
}

// toolResult is a tools/call result whose one content item is text.
func toolResult(text string, isError bool) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isError}
}

// arguments are the tool's arguments.
type arguments struct {
	Papers    []string `json:"papers"`
	GraphName string   `json:"graph_name"`
}

// decodeArguments reads raw as the tool's arguments: an object holding
// papers, one or more, and graph_name, not blank, and nothing else.
func decodeArguments(raw json.RawMessage) (arguments, error) {
	var a arguments
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return arguments{}, fmt.Errorf("the arguments are not an object of papers and graph_name: %w", err)
	}
	if len(a.Papers) == 0 || strings.TrimSpace(a.GraphName) == "" {
		return arguments{}, errors.New("the arguments need papers, a list of one or more arXiv ids or links, and graph_name, the graph to collect them into")
	}
	return a, nil
}

// paperResult is the result of one entry of the papers list: the entry as the
// call gave it, the arXiv id of the paper it names when it names one, and its
// status. A collected paper has the version and body source of the paper the
// collection sent and the counts of its chunks, nodes and edges; a skipped or
// failed one has the reason.
type paperResult struct {
	Paper      string `json:"paper"`
	ArxivID    string `json:"arxiv_id,omitempty"`
	Status     string `json:"status"`
	Version    string `json:"version,omitempty"`
	BodySource string `json:"body_source,omitempty"`
	Chunks     int    `json:"chunks,omitempty"`
	Nodes      int    `json:"nodes,omitempty"`
	Edges      int    `json:"edges,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// collect collects the paper each entry of a.Papers names into a.GraphName,
// in order, and returns one result per entry. An entry that names no paper
// fails without a request; one naming a paper an earlier entry named is
// skipped. When progress is not empty, a notifications/progress carrying it
// as the progress token, the count of results so far and the count of entries
// is sent after each entry's result.
func (s *server) collect(a arguments, progress json.RawMessage) []paperResult {
	results := make([]paperResult, 0, len(a.Papers))
	first := map[string]string{}
	for _, entry := range a.Papers {
		results = append(results, s.collectEntry(a.GraphName, entry, first))
		if len(progress) > 0 {
			s.notify("notifications/progress", map[string]any{"progressToken": progress, "progress": len(results), "total": len(a.Papers)})
		}
	}
	return results
}

// collectEntry is the result of entry, one entry of a call's papers, collected
// into graph. first maps the arXiv id of each paper an earlier entry named to
// that entry, and gains entry's paper when no earlier entry named it.
func (s *server) collectEntry(graph, entry string, first map[string]string) paperResult {
	r := paperResult{Paper: entry}
	id, err := parseEntry(entry)
	if err != nil {
		r.Status, r.Reason = statusFailed, err.Error()
		return r
	}
	r.ArxivID = id.Base
	if earlier, ok := first[id.Base]; ok {
		r.Status, r.Reason = statusSkipped, fmt.Sprintf("the entry %q earlier in the list names the same paper, arXiv:%s", earlier, id.Base)
		return r
	}
	first[id.Base] = entry
	return s.collectOne(graph, id, r)
}

// parseEntry reads entry, its surrounding space cut, as an arXiv paper link
// when it holds "://" and as an arXiv id otherwise.
func parseEntry(entry string) (arxivapi.ID, error) {
	entry = strings.TrimSpace(entry)
	if strings.Contains(entry, "://") {
		return arxivapi.ParseLink(entry)
	}
	return arxivapi.ParseID(entry)
}

// collectOne collects the paper id into the graph graph as the collector
// program does, run with the server's flags, --graph-name graph and the
// paper's abs link as its url param, and fills r from the run: collected from
// the walk's result, or failed with what the run writes to stderr. What the
// run writes to stderr is also written to the server's stderr; what it writes
// to stdout, the knowledge client's summary, is discarded.
func (s *server) collectOne(graph string, id arxivapi.ID, r paperResult) paperResult {
	params, err := json.Marshal(walk.Params{URL: absLink + id.String()})
	if err != nil {
		r.Status, r.Reason = statusFailed, "encoding the params: "+err.Error()
		return r
	}
	var stderr bytes.Buffer
	args := append(slices.Clip(s.flags), "--graph-name", graph, "--params", string(params))
	if code := collectorclient.Run(context.Background(), args, os.LookupEnv, io.Discard, io.MultiWriter(&stderr, os.Stderr), s.spec, s.walker); code != 0 {
		r.Status, r.Reason = statusFailed, strings.TrimSpace(stderr.String())
		return r
	}
	r.Status = statusCollected
	result := s.walker.result
	r.Nodes, r.Edges = len(result.Nodes), len(result.Edges)
	for _, n := range result.Nodes {
		switch {
		case n.Type == "chunk":
			r.Chunks++
		case n.Type == "paper" && n.Metadata["body_source"] != "":
			r.Version, r.BodySource = n.Metadata["version"], n.Metadata["body_source"]
		}
	}
	return r
}

// paced is collector c with each walk begun no sooner than pause after the
// previous walk returned, keeping the last walk's result.
type paced struct {
	c     collectorclient.Collector[walk.Params]
	pause time.Duration
	// ended is when the previous walk returned, zero before the first.
	ended  time.Time
	result collectorclient.Result
}

func (p *paced) Describe() collectorclient.Declaration { return p.c.Describe() }

// Walk sleeps until pause has passed since the previous walk returned, then
// walks c and keeps its result.
func (p *paced) Walk(ctx context.Context, graphName string, params walk.Params, foreign collectorclient.ForeignContext) (collectorclient.Result, error) {
	time.Sleep(time.Until(p.ended.Add(p.pause)))
	result, err := p.c.Walk(ctx, graphName, params, foreign)
	p.ended, p.result = time.Now(), result
	return result, err
}
