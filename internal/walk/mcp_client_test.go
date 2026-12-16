// SPDX-License-Identifier: Apache-2.0

package walk_test

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/fulminate-io/knowledge-contrib/common/collectorclient/collectortest"
)

// mcp_client_test.go — the client the MCP server's tests drive the
// collector's MCP server with: the test binary started with the argument mcp,
// driven over its stdin and stdout, reading the fixture arXiv and writing to a
// recording collector service.

// toolName is the tool the MCP server serves.
const toolName = "collect_arxiv_papers"

// mcpServer is the collector's MCP server run as a child process: the pipe to
// its stdin, its stdout read a line at a time and copied to a file, the file
// its stderr is written to, and the notifications it has sent, in order.
type mcpServer struct {
	t          *testing.T
	cmd        *exec.Cmd
	in         io.WriteCloser
	out        *bufio.Reader
	stdout     *os.File
	stderrPath string
	lastID     int
	stopped    bool
	code       int
	// notifications are the notifications read so far; onNotification, when
	// set, is called with each one as it is read.
	notifications  []mcpNotification
	onNotification func(mcpNotification)
}

// startMCP starts the test binary as the MCP server, with the argument mcp
// and then flags, the fixture f as arXiv, the variable KNOWLEDGE_CLIENT_URL
// naming svc, and env after those.
func startMCP(t *testing.T, f *fixture, svc *collectortest.Service, env []string, flags ...string) *mcpServer {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("resolving the test binary: %v", err)
	}
	dir := t.TempDir()
	s := &mcpServer{t: t, stderrPath: filepath.Join(dir, "stderr")}
	if s.stdout, err = os.Create(filepath.Join(dir, "stdout")); err != nil {
		t.Fatal(err)
	}
	stderr, err := os.Create(s.stderrPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stderr.Close() }()
	path := os.Getenv("PATH")
	if f.path != "" {
		path = f.path
	}
	s.cmd = exec.CommandContext(untilTestDeadline(t), self, append([]string{"mcp"}, flags...)...)
	s.cmd.Env = append([]string{
		programModeEnv + "=1",
		fixtureURLEnv + "=" + f.server.URL,
		"KNOWLEDGE_CLIENT_URL=" + svc.URL,
		"PATH=" + path,
	}, env...)
	s.cmd.Stderr = stderr
	if s.in, err = s.cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := s.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	s.out = bufio.NewReader(out)
	if err := s.cmd.Start(); err != nil {
		t.Fatalf("starting the MCP server: %v", err)
	}
	t.Cleanup(func() { s.stop() })
	return s
}

// stop closes the server's stdin, reads what it writes until it ends, which
// must be nothing, waits for it, and returns its exit status.
func (s *mcpServer) stop() int {
	if s.stopped {
		return s.code
	}
	s.stopped = true
	_ = s.in.Close()
	rest, _ := io.ReadAll(s.out)
	_, _ = s.stdout.Write(rest)
	_ = s.stdout.Close()
	if len(rest) > 0 {
		s.t.Errorf("the MCP server wrote %q after its last answer", rest)
	}
	err := s.cmd.Wait()
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		s.code = exit.ExitCode()
	default:
		s.t.Errorf("the MCP server did not exit by itself: %v", err)
		s.code = -1
	}
	return s.code
}

// stderrText is what the server has written to stderr.
func (s *mcpServer) stderrText() string {
	b, err := os.ReadFile(s.stderrPath)
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

// stdoutText is every line the server has written to stdout.
func (s *mcpServer) stdoutText() string {
	b, err := os.ReadFile(s.stdout.Name())
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

// mcpAnswer is one JSON-RPC answer of the server. Method is set only on a
// notification, which has no id.
type mcpAnswer struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// mcpNotification is one notification of the server, with the params of a
// notifications/progress.
type mcpNotification struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  struct {
		ProgressToken json.RawMessage `json:"progressToken"`
		Progress      int             `json:"progress"`
		Total         int             `json:"total"`
	} `json:"params"`
}

func (s *mcpServer) send(msg map[string]any) {
	s.t.Helper()
	line, err := json.Marshal(msg)
	if err != nil {
		s.t.Fatal(err)
	}
	if _, err := s.in.Write(append(line, '\n')); err != nil {
		s.t.Fatalf("writing to the MCP server: %v\nstderr:\n%s", err, s.stderrText())
	}
}

// call sends the request method with params and reads the server's lines up
// to the request's answer, which it returns. Each line before the answer must
// be a notification: it is added to s.notifications and passed to
// s.onNotification when that is set.
func (s *mcpServer) call(method string, params any) mcpAnswer {
	s.t.Helper()
	s.lastID++
	s.send(map[string]any{"jsonrpc": "2.0", "id": s.lastID, "method": method, "params": params})
	for {
		line, err := s.out.ReadBytes('\n')
		_, _ = s.stdout.Write(line)
		if err != nil {
			s.t.Fatalf("the MCP server answered no %s (%v)\nstderr:\n%s", method, err, s.stderrText())
		}
		var a mcpAnswer
		if err := json.Unmarshal(line, &a); err != nil {
			s.t.Fatalf("the MCP server's answer to %s is not JSON (%v): %s", method, err, line)
		}
		if len(a.ID) == 0 && a.Method != "" {
			var n mcpNotification
			if err := json.Unmarshal(line, &n); err != nil {
				s.t.Fatalf("the MCP server's notification %s does not read as a notifications/progress (%v)", line, err)
			}
			s.notifications = append(s.notifications, n)
			if s.onNotification != nil {
				s.onNotification(n)
			}
			continue
		}
		if a.JSONRPC != "2.0" || string(a.ID) != strconv.Itoa(s.lastID) {
			s.t.Fatalf("the MCP server answered %s with %s, want a JSON-RPC 2.0 answer of id %d", method, line, s.lastID)
		}
		return a
	}
}

// open makes the MCP handshake, initialize and then the initialized
// notification. initialize must answer the protocol version the client asked
// for, the tools capability, and the server's name and version.
func (s *mcpServer) open() {
	s.t.Helper()
	a := s.call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "walk-test", "version": "1"}})
	var r struct {
		ProtocolVersion string `json:"protocolVersion"`
		Capabilities    struct {
			Tools *struct{} `json:"tools"`
		} `json:"capabilities"`
		ServerInfo struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
	}
	if a.Error != nil || json.Unmarshal(a.Result, &r) != nil || r.ProtocolVersion != "2025-06-18" || r.Capabilities.Tools == nil ||
		r.ServerInfo.Name != "knowledge-collector-papers" || r.ServerInfo.Version != "dev" {
		s.t.Fatalf("initialize answered %s %+v, want the protocol version 2025-06-18, the tools capability and the server knowledge-collector-papers dev", a.Result, a.Error)
	}
	s.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
}

// callTool calls the server's tool with arguments, and with meta as the
// call's _meta when meta is not nil, and returns the text of its one content
// item and whether the result is an error.
func (s *mcpServer) callTool(arguments, meta map[string]any) (string, bool) {
	s.t.Helper()
	params := map[string]any{"name": toolName, "arguments": arguments}
	if meta != nil {
		params["_meta"] = meta
	}
	a := s.call("tools/call", params)
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if a.Error != nil || json.Unmarshal(a.Result, &r) != nil || len(r.Content) != 1 || r.Content[0].Type != "text" {
		s.t.Fatalf("tools/call answered %s %+v, want one text content item", a.Result, a.Error)
	}
	return r.Content[0].Text, r.IsError
}

// paperResult is one paper's result in the tool's answer.
type paperResult struct {
	Paper      string `json:"paper"`
	ArxivID    string `json:"arxiv_id"`
	Status     string `json:"status"`
	Version    string `json:"version"`
	BodySource string `json:"body_source"`
	Chunks     int    `json:"chunks"`
	Nodes      int    `json:"nodes"`
	Edges      int    `json:"edges"`
	Reason     string `json:"reason"`
}

// collectPapers calls the tool on papers into the graph graphName, with meta
// as callTool takes it, and returns its results, which the answer's text must
// hold as {"results": [...]} with no other field, in a result that is not an
// error.
func (s *mcpServer) collectPapers(meta map[string]any, papers ...string) []paperResult {
	s.t.Helper()
	text, isError := s.callTool(map[string]any{"papers": papers, "graph_name": graphName}, meta)
	var r struct {
		Results []paperResult `json:"results"`
	}
	if isError {
		s.t.Fatalf("collecting %v answered the error %s", papers, text)
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		s.t.Fatalf("collecting %v answered %s, which is not {\"results\": [...]} alone: %v", papers, text, err)
	}
	return r.Results
}

// statuses is each result's status, in order.
func statuses(results []paperResult) []string {
	out := make([]string, len(results))
	for i, r := range results {
		out[i] = r.Status
	}
	return out
}

// finishedPapers is the arXiv id of the collected paper of each finished
// collection svc holds, in order.
func finishedPapers(svc *collectortest.Service) []string {
	var out []string
	for _, col := range svc.Collections() {
		if !col.Finished {
			continue
		}
		for _, n := range nodesOf(col, "paper") {
			if n.GetMetadata()["stub"] != "true" {
				out = append(out, n.GetMetadata()["arxiv_id"])
			}
		}
	}
	return out
}
