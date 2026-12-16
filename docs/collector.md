# The arXiv papers collector

`knowledge-collector-papers` is a program you run by hand: given the link of
one paper, it registers the `papers` graph type with a running knowledge
client, reads that paper, sends it as one collection, and exits. Run it once
per paper; every paper collected into one graph is joined to the graph's other
papers by author, subject, citation, venue and affiliation. Run with the
argument `mcp`, it is instead an MCP server that an agent calls with a list of
papers; see [The MCP server](#the-mcp-server). Building, installing and
registering it are in the [README](../README.md).

## What it reads

It reads, and only from arXiv. A run makes these requests, one after another:

1. `https://export.arxiv.org/api/query?id_list=<id>`, once: the paper's title,
   abstract, authors, categories, dates, DOI, journal reference and comment.
2. `https://arxiv.org/html/<id>v<N>`, the HTML full text of the version the API
   answered.
3. `https://arxiv.org/pdf/<id>v<N>`, only when arXiv answers the HTML request
   with 404, which is how it answers for a paper with no HTML full text, or
   when the HTML full text holds no body of the paper. Any other failure of the
   HTML request ends the run with an error.

No link found inside a paper is requested. arXiv asks that a client make at
most one API request every three seconds; a run makes one, so a script that
runs the collector over many papers waits three seconds between runs.

## Running one paper

```bash
export KNOWLEDGE_CLIENT_URL=http://127.0.0.1:15023
export KNOWLEDGE_COLLECTOR_TOKEN=...              # the graph's token, from Fulminate Desktop
knowledge-collector-papers --graph-name library --params '{"url": "https://arxiv.org/abs/1706.03762"}'
```

| Flag | Variable | What it is |
|---|---|---|
| `--client-url URL` | `KNOWLEDGE_CLIENT_URL` | the knowledge client's address on this machine: a loopback address (127.0.0.0/8, ::1) or localhost (required) |
| `--token-file PATH` or `--token TOKEN` | `KNOWLEDGE_COLLECTOR_TOKEN` | the graph's token; `--token` is visible to other processes on the machine |
| `--graph-name NAME` | | the graph inside the type this collection is of, such as `library` (required) |
| `--graph-type NAME` | | the graph type to register and collect into (default `papers`) |
| `--params JSON` or `--params-file PATH` | | the params below, as one JSON object |
| `--embeddable` | | register the graph as embeddable; this collector suggests it, for the text of papers and chunks |
| `--settings-file PATH` | | register these settings (protobuf JSON) in place of the collector's own |
| `--print-settings` | | print the settings a run would register, and exit |
| `--version`, `--describe-summary`, `--help` | | print and exit |

The first run with no graph token registers the graph type and exits 2: the
token is provided once, by Fulminate Desktop's Collectors page. The exit status
is 0 when the collection was accepted, 1 when it was refused or the walk
failed, and 2 when a setting is missing or malformed, named on stderr.

The graph type is `papers`, or the one `--graph-type` names. Before each run
the collector is given the paper nodes of the client's graphs of that type,
and reads those of the graph it collects into to know which papers that graph
already holds; a run under another `--graph-type` reads the papers of that
type's graph as a run under `papers` reads those of a `papers` graph. A
`--settings-file` must ask for that graph type's paper nodes as the printed
settings do, under the type the run collects into: a file printed under
another `--graph-type`, or whose request for the run's graph type is removed
or asks for less than the printed one (a node type, node field or metadata key
left out), exits 2 naming the graph types and what is missing, before anything
is registered or collected. The file is never rewritten; print the settings
under the run's `--graph-type` and register those.

## Params

| Param | Type | What it names |
|---|---|---|
| `url` | string | one arXiv paper: `https://arxiv.org/abs/<id>`, `https://arxiv.org/pdf/<id>` (with or without `.pdf`) or `https://arxiv.org/html/<id>`, on arxiv.org, www.arxiv.org or export.arxiv.org |

```json
{"url": "https://arxiv.org/abs/2606.22417v1"}
```

The id is a new-style id (`2606.22417`) or an old-style one
(`hep-th/9901001`), with or without a version. An old-style id written with
its subject class, as papers of 1998 to 2007 cite one (`math.GT/0309136`),
names the paper arXiv files without it (`math/0309136`). A link that is not
one of these is refused before any request, naming the part that is not an
arXiv paper link, and an id arXiv does not hold is refused naming it; nothing
is written either way.

## The MCP server

With the argument `mcp`, the program is a Model Context Protocol server on
stdin and stdout, which the agent's MCP client starts. The knowledge client
neither starts it nor knows of it: each paper is collected through the
knowledge client's collector service, as a run of the command collects one.
The [README](../README.md#use-it-as-an-mcp-tool) shows how to register it with
an agent.

```bash
knowledge-collector-papers mcp --client-url http://127.0.0.1:15023 --token-file /path/to/papers.token
```

The server takes `--client-url`, `--token-file` or `--token`, `--graph-type`,
`--embeddable` and `--settings-file`, and the two variables, as the command
does, and gives them to every paper's collection. Any other argument,
`--graph-name` and `--params` among them, ends the server with exit 2 naming
it. The token is never a tool argument, and no answer of the server and no line
it writes holds it.

Its one tool is `collect_arxiv_papers`:

| Argument | Type | What it is |
|---|---|---|
| `papers` | list of strings, at least one | the papers, each an arXiv id (`2606.22417` or `hep-th/9901001`, with or without a version) or a paper link the `url` param takes |
| `graph_name` | string | the graph to collect into, inside the server's graph type, such as `library` |

The papers are collected one after another, each as one run of the command
collects one paper, and each paper's first request to arXiv comes at least
three seconds after the previous paper's last one, within a call and from one
call to the next. The answer is one JSON text, `{"results": [...]}`, with one
result per entry in the list's order: the entry as `paper`, the `arxiv_id` of
the paper it names when it names one, and its `status`:

- `collected`, with the `version` and `body_source` (`html` or `pdf`) of the
  paper collected and the `chunks`, `nodes` and `edges` the collection sent;
  the knowledge client's summary of the collection, which the command prints,
  is not part of the result;
- `skipped`, when an earlier entry names the same paper, in any version, with a
  `reason` naming that entry;
- `failed`, with a `reason`: what the command would have written to stderr, or
  why the entry names no paper. A paper that fails stops none of the others.

A call whose `_meta` gives a `progressToken` gets one `notifications/progress`
after each entry's result, before the next entry is begun, carrying that
token, the count of results so far as `progress` and the count of entries as
`total`. A call that gives none gets no notification. A call whose
`progressToken` is neither a string nor a number, such as `null`, is refused
with the JSON-RPC error -32602, and nothing is collected.

A call with no papers, no graph name, or an argument other than these two is
refused as a tool error, and nothing is collected. What each paper's collection
writes to stderr is written to the server's stderr. The server exits 0 when
its stdin ends, 2 for an argument it does not take, and 1 when it cannot go on
serving. Two servers, or a server and a run of the command, collecting into
one graph at once are two runs at once; see [Every collection is
incomplete](#every-collection-is-incomplete).

## A paper with no HTML full text

Such a paper is read from its PDF with the `pdftotext` program of the poppler
utilities, which must be on `PATH`, and so is a paper whose HTML full text
holds no body of the paper: its article holds no text, or none but LaTeXML's
"See pages <pages> of <file>", which LaTeXML writes in place of a PDF the
source includes whole, or every block of it holds an element of class
`ltx_ERROR`, LaTeXML's mark of a construct it could not convert, as the page
of a failed conversion does. The collector looks for pdftotext before
requesting the PDF; when it is not there the run ends with exit 1 and nothing
written, with an error that starts: "arXiv:<id> is read from its PDF, since
arXiv has no HTML full text for it, and reading its PDF needs the pdftotext
program (poppler), which is not on PATH: install it and run again", or "since
its HTML full text holds no body of the paper" in the second case. pdftotext
runs with no shell, reads
the PDF on standard input, gets this collector's environment without the
graph's token, and is stopped after two minutes or past 64 MiB of text; a PDF
that gives no text (a scan) is refused.

Its text keeps words whole, but the blocks of a two-column page can come out
of reading order, and a word hyphenated at a line end stays split. Of
pdftotext's versions, only 26.12.0 was measured on arXiv's PDFs. A paper read
from its PDF because it has no HTML full text has no license and no
affiliations; one whose HTML full text holds no body of the paper keeps the
license and the affiliations that page names. Either way its chunks are named
by page.

## Every collection is incomplete

Each run sends one paper and says nothing of the graph's other papers, so every
collection is reported incomplete, with the reason "one paper per run". A
complete collection would remove every node it did not send, which is every
other paper. An incomplete collection removes nothing but the nodes it names.

Collecting a paper again replaces its node and its chunks in place, and names
for removal the chunks an earlier collection of it had past the new last one,
so no text of an earlier version stays. Make the runs on one graph one after
another, never two at once: a run that reads the graph before the other run
writes it can put a cited paper's stub back over that paper. Collecting the
paper again repairs it.

## What it produces

| Node type | What it is | Metadata keys |
|---|---|---|
| `paper` | a collected paper: its title is the node's name and its abstract the `content`; id `paper:arxiv:<id>`, the same for every version | `arxiv_id`, `version`, `authors`, `primary_category`, `categories`, `published`, `updated`, `year`, `doi`, `journal_ref`, `venue`, `affiliations`, `comment`, `license`, `link`, `body_source` (`html` or `pdf`), `chunks`, `references` (the cited arXiv ids); each key only when it has a value |
| `paper` (stub) | an arXiv paper a collected paper cites and the graph does not hold; the same id its own collection uses, which replaces the stub | `arxiv_id`, `stub` (`true`), `link` |
| `chunk` | up to 6,000 bytes of the body, under one section heading or one PDF page; id `paper:arxiv:<id>#0001` and on, in document order | `paper`, `heading_path`, `position`, `body_source` |
| `author` | an author, matched by the name as arXiv gives it, lower-cased with whitespace folded; id `author:<name>` | `name` |
| `subject` | an arXiv category; id `subject:<term>` | `term` |
| `venue` | a journal, matched by the journal reference's words before its first volume, page or year number (all its words when it opens with a number), with `.` and `,` read as spaces and letter case folded; id `venue:<key>` | `name` |
| `affiliation` | an institution an author contact in the paper's HTML names; id `affiliation:<key>` | `name` |

| Edge type | From | To |
|---|---|---|
| `HAS_CHUNK` | a paper | each of its chunks, in order |
| `NEXT` | a chunk | the chunk after it |
| `AUTHORED_BY` | a paper | each author |
| `IN_SUBJECT` | a paper | each of its categories, the primary among them |
| `PRIMARY_SUBJECT` | a paper | its primary category |
| `CITES` | a paper | each arXiv paper its references name, collected or stub |
| `PUBLISHED_IN` | a paper | its venue |
| `AFFILIATED_WITH` | a paper | each affiliation |

Every edge starts at a paper or a chunk: the shared nodes are sent again by
each paper that names them, and a node sent again keeps the edges other nodes
hold to it. To find a venue's papers, walk `PUBLISHED_IN` inward.

Every node carries a summary. With `--embeddable`, paper and chunk text is
embedded; author, subject, venue and affiliation nodes are not.

## What joins papers, and its limits

- Author: by name only. Two people with one name are one node, and one person
  written two ways ("J. Doe" and "Jane Doe") is two.
- Subject: every category arXiv lists for the paper.
- Citation: by arXiv id, from the references of the HTML full text (an
  `arXiv:` id, an arxiv.org link, or an old-style id such as `hep-th/9709013`)
  or, on the PDF path, from `arXiv:` ids and arxiv.org links in the text, an
  old-style id's subject class left out. A reference with no arXiv id, such as
  a DOI alone, joins nothing. A stub stays when the only paper citing it is
  collected again without the citation.
- Venue: two spellings that do not fold alike ("Phys. Rev. Lett." and
  "Physical Review Letters") are two venues.
- Affiliation: from the HTML only, and only where the paper's markup names one.
  Many papers mark up address text rather than an institution's name, so some
  affiliation nodes are address lines or department names that join nothing.
  Text an affiliation sets in typewriter font, as a paper sets its authors'
  e-mail addresses, is left out of its name. A contact whose text holds the
  names of two or more of the paper's authors, as arXiv gives them and each as
  whole words, is no affiliation, as when a paper sets its author list as its
  affiliation; one that holds a single author's name, such as an institution
  arXiv lists among a paper's authors, or holds authors' names only inside its
  words, as "Shanghai Jiao Tong University" holds "Hai Jiao", is kept. A
  contact so long that its `AFFILIATED_WITH` edge, the paper's node id, the
  affiliation's node id and the edge type together, would be over the 2,640
  bytes the store indexes is left out, and the paper is collected without it.
