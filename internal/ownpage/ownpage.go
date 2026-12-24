// Package ownpage tells a site's own page from the pages of its siblings, for
// the hosts that serve pages people wrote: workspaces and hosted sites.
package ownpage

import (
	"net/http"
	"strings"
)

// Asks says whether a request may act as whoever the cookie names: it reads, or
// it comes from the page at origin. A sibling's page is the same site to the
// browser, so it sends the cookie along. Reading an answer takes the same
// origin anyway.
func Asks(r *http.Request, origin string) bool {
	if !Upgrades(r) && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		return true
	}
	return r.Header.Get("Origin") == origin || !Upgrades(r) && r.Header.Get("Sec-Fetch-Site") == "same-origin"
}

// Upgrades says whether a request opens a WebSocket.
func Upgrades(r *http.Request) bool {
	if r.Header.Get("Upgrade") == "" {
		return false
	}
	for _, v := range r.Header.Values("Connection") {
		for part := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), "upgrade") {
				return true
			}
		}
	}
	return false
}
