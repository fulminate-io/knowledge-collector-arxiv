# knowledge-collector-arxiv

`knowledge-collector-papers` is a knowledge collector for arXiv papers. Given
the link of one paper, it reads the paper from arXiv, cuts its body into
chunks, and sends it to a running knowledge client as one collection of the
`papers` graph type, then exits. Run with the argument `mcp`, it is instead an
MCP server that an agent calls with a list of papers.

What it reads, what it sends and where it falls short are in
[docs/collector.md](docs/collector.md).

## Build from source

```bash
git clone https://github.com/fulminate-io/knowledge-collector-arxiv
cd knowledge-collector-arxiv
go build -o knowledge-collector-papers ./cmd/knowledge-collector-papers
```

or, without a clone, with Go 1.27 or later:

```bash
go install github.com/fulminate-io/knowledge-collector-arxiv/cmd/knowledge-collector-papers@latest
```

Building needs Go 1.27 or later: the collector client's TLS package builds
only with it. `go.mod` names Go 1.26.4 and the toolchain go1.27.4, so a
`go build` in a clone with Go 1.21 to 1.26 fetches go1.27.4 and builds with
it, unless `GOTOOLCHAIN` is `local`. `go install ...@latest` does not fetch
it, and fails with a Go older than 1.27. A program built from source reports
its version as `dev`.

## Install a release

Each release carries one archive per platform, `darwin-arm64`, `linux-amd64`
and `linux-arm64`, named `knowledge-collector-papers-<platform>.tar.gz` and
holding the one binary `knowledge-collector-papers`; `checksums.txt`, the
SHA-512 sums of the archives; and `checksums.txt.sig`, the ML-DSA-87 signature
of `checksums.txt` as one line of base64. With `<tag>` the release's tag, such
as `v0.1.0`, and `<platform>` yours:

```bash
curl -fsSLO https://github.com/fulminate-io/knowledge-collector-arxiv/releases/download/<tag>/knowledge-collector-papers-<platform>.tar.gz
curl -fsSLO https://github.com/fulminate-io/knowledge-collector-arxiv/releases/download/<tag>/checksums.txt
curl -fsSLO https://github.com/fulminate-io/knowledge-collector-arxiv/releases/download/<tag>/checksums.txt.sig
curl -fsSLO https://raw.githubusercontent.com/fulminate-io/knowledge-collector-arxiv/main/release-signing-key.pub.pem
```

The public key is taken from the repository's main branch, not from the
release, so a changed release cannot bring its own key. Verify the signature
with OpenSSL 3.5 or later:

```bash
base64 -d < checksums.txt.sig > checksums.txt.sig.bin &&
  openssl pkeyutl -verify -pubin -inkey release-signing-key.pub.pem -rawin -in checksums.txt -sigfile checksums.txt.sig.bin
```

or, with Go 1.27 or later, from a clone of this repository:

```bash
go run ./tools/signrelease verify -pub release-signing-key.pub.pem -in checksums.txt -sig checksums.txt.sig
```

Then check the first line of `checksums.txt` and the archive, and unpack it:

```bash
head -1 checksums.txt        # release knowledge-collector-arxiv/<tag>
grep ' knowledge-collector-papers-<platform>.tar.gz$' checksums.txt | sha512sum -c -
tar -xzf knowledge-collector-papers-<platform>.tar.gz
```

On macOS, `shasum -a 512 -c -` takes the place of `sha512sum -c -`. Put the
binary on your `PATH`.

## Install pdftotext

A paper with no HTML full text, or whose HTML full text holds no body of the
paper, is read from its PDF with the `pdftotext` program of poppler, which must
be on `PATH`. Without it, such a paper fails with exit 1 and nothing written;
a paper read from its HTML full text does not need it.
Install poppler: the package is `poppler` in Homebrew and `poppler-utils` in
Debian and Ubuntu.

```bash
brew install poppler              # macOS
sudo apt-get install poppler-utils   # Debian, Ubuntu
```

Of pdftotext's versions, only 26.12.0 was measured on arXiv's PDFs.

## Register the papers graph

The collector sends to a knowledge client running on the same machine, at a
loopback address (127.0.0.0/8, ::1) or localhost. The first run, with no
token, registers the graph type `papers` with the client and exits 2:

```bash
export KNOWLEDGE_CLIENT_URL=http://127.0.0.1:15023
knowledge-collector-papers --graph-name library --params '{"url": "https://arxiv.org/abs/1706.03762"}'
```

The graph's token is then provided once, by Fulminate Desktop's Collectors
page; there is no other way to get one. Save it to a file and pass
`--token-file`, or set `KNOWLEDGE_COLLECTOR_TOKEN`, and run again:

```bash
knowledge-collector-papers --token-file /path/to/papers.token --graph-name library --params '{"url": "https://arxiv.org/abs/1706.03762"}'
```

Each run collects one paper. The flags, the exit statuses and the params are
in [docs/collector.md](docs/collector.md#running-one-paper).

## Use it as an MCP tool

The same binary, run with the argument `mcp`, is an MCP server on standard
input and output, which the agent starts. Each paper is collected through the
knowledge client as a run of the command collects one; the token stays in the
server's flags and is never a tool argument. Register it with your agent in
one of these ways.

Claude Code:

```bash
claude mcp add arxiv-papers -- knowledge-collector-papers mcp --client-url http://127.0.0.1:15023 --token-file /path/to/papers.token
```

Codex, with a command:

```bash
codex mcp add arxiv-papers -- knowledge-collector-papers mcp --client-url http://127.0.0.1:15023 --token-file /path/to/papers.token
```

or with a table in `~/.codex/config.toml`:

```toml
[mcp_servers.arxiv-papers]
command = "knowledge-collector-papers"
args = ["mcp", "--client-url", "http://127.0.0.1:15023", "--token-file", "/path/to/papers.token"]
```

Any client that reads an `mcpServers` object:

```json
{
  "mcpServers": {
    "arxiv-papers": {
      "command": "knowledge-collector-papers",
      "args": ["mcp", "--client-url", "http://127.0.0.1:15023", "--token-file", "/path/to/papers.token"]
    }
  }
}
```

The server's one tool is `collect_arxiv_papers`. It takes `papers`, a list of
arXiv ids or paper links, and `graph_name`, the graph to collect into:

```json
{"papers": ["1706.03762", "https://arxiv.org/abs/1706.03762v5"], "graph_name": "library"}
```

The answer has one result per entry, in the list's order, each `collected`,
`skipped` or `failed`. For that call it has this form, the values in angle
brackets being those of the collection sent:

```json
{"results": [
  {"paper": "1706.03762", "arxiv_id": "1706.03762", "status": "collected", "version": "<N>", "body_source": "html", "chunks": <chunks>, "nodes": <nodes>, "edges": <edges>},
  {"paper": "https://arxiv.org/abs/1706.03762v5", "arxiv_id": "1706.03762", "status": "skipped", "reason": "the entry \"1706.03762\" earlier in the list names the same paper, arXiv:1706.03762"}
]}
```

A `failed` result carries a `reason`, and stops none of the other papers. The
rest of what the server does is in
[docs/collector.md](docs/collector.md#the-mcp-server).
