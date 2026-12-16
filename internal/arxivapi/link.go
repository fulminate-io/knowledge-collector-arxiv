// SPDX-License-Identifier: Apache-2.0

package arxivapi

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// ID names one arXiv paper. Base is its identifier without a version, in the
// new form (2606.22417) or the old one (hep-th/9901001) with no subject class;
// Version is the version a link named, 0 when it named none.
type ID struct {
	Base    string
	Version int
}

// String is the id as arXiv writes it: Base, then vN when Version is set.
func (id ID) String() string {
	if id.Version == 0 {
		return id.Base
	}
	return id.Base + "v" + strconv.Itoa(id.Version)
}

// The two forms of an arXiv identifier, each with an optional version.
var (
	newIDForm = regexp.MustCompile(`^(\d{4}\.\d{4,5})(?:v(\d+))?$`)
	oldIDForm = regexp.MustCompile(`^([a-z-]+(?:\.[A-Z]{2})?/\d{7})(?:v(\d+))?$`)
)

// subjectClass is the archive and subject class that open an old-form
// identifier written with its class (math.GT/0309136); its group is the
// archive.
var subjectClass = regexp.MustCompile(`^([a-z-]+)\.[A-Z]{2}/`)

// WithoutSubjectClass is id with an old-form identifier's subject class left
// out (math.GT/0309136 becomes math/0309136), the form arXiv files the paper
// under; any other id is returned as it is.
func WithoutSubjectClass(id string) string {
	return subjectClass.ReplaceAllString(id, "$1/")
}

// hosts are the hosts an arXiv paper link may name.
var hosts = map[string]bool{"arxiv.org": true, "www.arxiv.org": true, "export.arxiv.org": true}

// ParseLink reads the paper a link names. The link is an http or https URL on
// arxiv.org, www.arxiv.org or export.arxiv.org whose path is /abs/<id>,
// /pdf/<id> (with or without a trailing .pdf) or /html/<id>; its query and
// fragment are ignored. Anything else is an error quoting the link and naming
// the part that is not an arXiv paper link's.
func ParseLink(link string) (ID, error) {
	link = strings.TrimSpace(link)
	if link == "" {
		return ID{}, errors.New("the url param is empty: give an arXiv paper link, such as https://arxiv.org/abs/2606.22417")
	}
	u, err := url.Parse(link)
	if err != nil {
		return ID{}, fmt.Errorf("the url param %q is not a link: %w", link, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ID{}, fmt.Errorf("the link %q has the scheme %q: an arXiv paper link starts https:// or http://", link, u.Scheme)
	}
	if host := strings.ToLower(u.Hostname()); !hosts[host] {
		return ID{}, fmt.Errorf("the link %q is on the host %q, which is not arXiv's: give a link on arxiv.org", link, host)
	}
	raw, ok := pathID(u.Path)
	if !ok {
		return ID{}, fmt.Errorf("the link %q has the path %q, which names no paper: an arXiv paper link's path is /abs/<id>, /pdf/<id> or /html/<id>", link, u.Path)
	}
	id, err := ParseID(raw)
	if err != nil {
		return ID{}, fmt.Errorf("the link %q: %w", link, err)
	}
	return id, nil
}

// pathID is the id part of an abs, pdf or html path, with a pdf path's
// trailing .pdf cut; ok is false for any other path.
func pathID(path string) (string, bool) {
	for _, form := range []string{"/abs/", "/pdf/", "/html/"} {
		if raw, ok := strings.CutPrefix(path, form); ok {
			if form == "/pdf/" {
				raw = strings.TrimSuffix(raw, ".pdf")
			}
			return raw, true
		}
	}
	return "", false
}

// ParseID reads raw as an arXiv identifier of either form, with an optional
// version of at least 1; an old-form identifier's subject class is left out
// of the Base.
func ParseID(raw string) (ID, error) {
	m := newIDForm.FindStringSubmatch(raw)
	if m == nil {
		m = oldIDForm.FindStringSubmatch(raw)
	}
	if m == nil {
		return ID{}, fmt.Errorf("%q is not an arXiv identifier, which is 2606.22417 or hep-th/9901001, with an optional version such as v2", raw)
	}
	id := ID{Base: WithoutSubjectClass(m[1])}
	if m[2] == "" {
		return id, nil
	}
	v, err := strconv.Atoi(m[2])
	if err != nil || v < 1 {
		return ID{}, fmt.Errorf("%q names the version %q; arXiv numbers versions from v1", raw, m[2])
	}
	id.Version = v
	return id, nil
}
