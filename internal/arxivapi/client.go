// SPDX-License-Identifier: Apache-2.0

// Package arxivapi reads arXiv: the paper a link names, the paper's entry from
// the arXiv API, and its HTML full text and PDF from arxiv.org. Every request
// carries the user agent knowledge-collector-arxiv and the caller's context,
// goes through one http.Client, and reads its answer through a bound; no
// request is retried.
package arxivapi

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// apiRoot is the arXiv API's root and siteRoot the root of arXiv's pages.
	apiRoot  = "https://export.arxiv.org"
	siteRoot = "https://arxiv.org"

	userAgent = "knowledge-collector-arxiv"

	// timeout bounds one request of the shipped client, its body read
	// included: the time the largest answer read, a PDF of pdfBodyLimit bytes,
	// takes at minRate, which is 128 seconds.
	timeout = time.Duration(pdfBodyLimit/minRate) * time.Second
	// minRate is the slowest read, in bytes a second, of a largest answer that
	// the shipped client lets finish.
	minRate = 2 << 20

	// The most bytes read from each answer.
	apiBodyLimit  = 4 << 20
	htmlBodyLimit = 64 << 20
	pdfBodyLimit  = 256 << 20
)

// Client reads one arXiv API root and one arXiv site root.
type Client struct {
	apiBase, siteBase string
	httpClient        *http.Client
}

// New builds the client the shipped binary uses: export.arxiv.org for the API,
// arxiv.org for pages, and an http.Client that ends a request, its body read
// included, after 128 seconds.
func New() *Client {
	return NewAt(apiRoot, siteRoot, &http.Client{Timeout: timeout})
}

// NewAt builds a client reading the API at apiBase and pages at siteBase
// through httpClient.
func NewAt(apiBase, siteBase string, httpClient *http.Client) *Client {
	return &Client{apiBase: strings.TrimRight(apiBase, "/"), siteBase: strings.TrimRight(siteBase, "/"), httpClient: httpClient}
}

// Entry is a paper's entry in the arXiv API: ID with the version the API
// answered, the title and abstract with whitespace runs folded to one space,
// the author names and category terms in arXiv's order, and the rest as arXiv
// writes them, each empty when the entry has none.
type Entry struct {
	ID                                                    ID
	Title, Abstract                                       string
	Authors, Categories                                   []string
	Primary, Published, Updated, DOI, JournalRef, Comment string
}

// atomFeed is the part of the API's Atom answer this collector reads.
type atomFeed struct {
	Entries []atomEntry `xml:"http://www.w3.org/2005/Atom entry"`
}

type atomEntry struct {
	ID        string `xml:"http://www.w3.org/2005/Atom id"`
	Title     string `xml:"http://www.w3.org/2005/Atom title"`
	Summary   string `xml:"http://www.w3.org/2005/Atom summary"`
	Published string `xml:"http://www.w3.org/2005/Atom published"`
	Updated   string `xml:"http://www.w3.org/2005/Atom updated"`
	Authors   []struct {
		Name string `xml:"http://www.w3.org/2005/Atom name"`
	} `xml:"http://www.w3.org/2005/Atom author"`
	Categories []struct {
		Term string `xml:"term,attr"`
	} `xml:"http://www.w3.org/2005/Atom category"`
	Primary struct {
		Term string `xml:"term,attr"`
	} `xml:"http://arxiv.org/schemas/atom primary_category"`
	DOI        string `xml:"http://arxiv.org/schemas/atom doi"`
	JournalRef string `xml:"http://arxiv.org/schemas/atom journal_ref"`
	Comment    string `xml:"http://arxiv.org/schemas/atom comment"`
}

// entryVersion reads the identifier and version that end an entry's id,
// http://arxiv.org/abs/<id>v<N>.
var entryVersion = regexp.MustCompile(`/abs/(.+)v(\d+)$`)

// Entry gets id's entry from the arXiv API with one request. A 400 is an error
// carrying arXiv's own error summary, an answer with no entry is the error
// "arXiv holds no paper <id>", and any other status but 200 is an error naming
// it.
func (c *Client) Entry(ctx context.Context, id ID) (Entry, error) {
	target := c.apiBase + "/api/query?" + url.Values{"id_list": {id.String()}}.Encode()
	status, body, err := c.get(ctx, target, apiBodyLimit)
	if err != nil {
		return Entry{}, err
	}
	var feed atomFeed
	decodeErr := xml.Unmarshal(body, &feed)
	switch {
	case status == http.StatusBadRequest && decodeErr == nil && len(feed.Entries) > 0:
		return Entry{}, fmt.Errorf("the arXiv API refused arXiv:%s: %s", id, fold(feed.Entries[0].Summary))
	case status != http.StatusOK:
		return Entry{}, fmt.Errorf("the arXiv API answered %d for arXiv:%s (%s)", status, id, target)
	case decodeErr != nil:
		return Entry{}, fmt.Errorf("reading the arXiv API's answer for arXiv:%s: %w", id, decodeErr)
	case len(feed.Entries) == 0:
		return Entry{}, fmt.Errorf("arXiv holds no paper %s", id)
	}
	return entryOf(id, feed.Entries[0])
}

// entryOf is the Entry of e, the API's answer for id. An entry whose id is not
// id's base with a version is an error.
func entryOf(id ID, e atomEntry) (Entry, error) {
	m := entryVersion.FindStringSubmatch(strings.TrimSpace(e.ID))
	if m == nil || m[1] != id.Base {
		return Entry{}, fmt.Errorf("the arXiv API answered arXiv:%s with the entry %q, which is not that paper's", id, e.ID)
	}
	version, err := strconv.Atoi(m[2])
	if err != nil || version < 1 {
		return Entry{}, fmt.Errorf("the arXiv API answered arXiv:%s with the entry %q, whose version is not a number from 1", id, e.ID)
	}
	out := Entry{
		ID:    ID{Base: id.Base, Version: version},
		Title: fold(e.Title), Abstract: fold(e.Summary),
		Primary:   strings.TrimSpace(e.Primary.Term),
		Published: strings.TrimSpace(e.Published), Updated: strings.TrimSpace(e.Updated),
		DOI: strings.TrimSpace(e.DOI), JournalRef: fold(e.JournalRef), Comment: fold(e.Comment),
	}
	for _, a := range e.Authors {
		if name := strings.TrimSpace(a.Name); name != "" {
			out.Authors = append(out.Authors, name)
		}
	}
	for _, cat := range e.Categories {
		if term := strings.TrimSpace(cat.Term); term != "" {
			out.Categories = append(out.Categories, term)
		}
	}
	return out, nil
}

// HTML gets the HTML full text of id, whose Version is set. found is false
// when arXiv answers 404, which is how it answers for a paper with no HTML
// full text; any other status but 200 is an error naming it.
func (c *Client) HTML(ctx context.Context, id ID) (doc []byte, found bool, err error) {
	target := c.siteBase + "/html/" + id.String()
	status, body, err := c.get(ctx, target, htmlBodyLimit)
	switch {
	case err != nil:
		return nil, false, err
	case status == http.StatusNotFound:
		return nil, false, nil
	case status != http.StatusOK:
		return nil, false, fmt.Errorf("arXiv answered %d for the HTML full text of arXiv:%s (%s)", status, id, target)
	}
	return body, true, nil
}

// PDF gets the PDF of id, whose Version is set; any status but 200 is an
// error naming it.
func (c *Client) PDF(ctx context.Context, id ID) ([]byte, error) {
	target := c.siteBase + "/pdf/" + id.String()
	status, body, err := c.get(ctx, target, pdfBodyLimit)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("arXiv answered %d for the PDF of arXiv:%s (%s)", status, id, target)
	}
	return body, nil
}

// get makes one GET of target and answers its status and its body, read
// through limit; a body longer than limit is an error naming the bound.
func (c *Client) get(ctx context.Context, target string, limit int64) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("building the request for %s: %w", target, err)
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("requesting %s: %w", target, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return 0, nil, fmt.Errorf("reading the answer of %s: %w", target, err)
	}
	if int64(len(body)) > limit {
		return 0, nil, fmt.Errorf("the answer of %s is longer than %d bytes, the most this collector reads from it", target, limit)
	}
	return resp.StatusCode, body, nil
}

// fold is s with each whitespace run folded to one space and the ends trimmed.
func fold(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
