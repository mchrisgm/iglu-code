package api

import (
	"io"
	"net/http"
	"path"
	"strings"
)

// serveUI answers a read that matched no API route from the built web app, and
// reports whether it did. A path that names a file gets that file, and the root
// gets index.html. Otherwise a page navigation (the browser asks for text/html) outside /api is a
// client-side route and gets index.html, so deep links and reloads work. A
// missing script or image is left to the caller's 404: answering it with HTML
// fails confusingly in the browser.
func (s *Server) serveUI(w http.ResponseWriter, r *http.Request) bool {
	if s.ui == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return false
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "api" || strings.HasPrefix(name, "api/") {
		return false
	}
	// The build puts a content hash in every name under assets/, so those can
	// be cached for good. Everything else is checked with the server each time.
	cache := "no-cache"
	if strings.HasPrefix(name, "assets/") {
		cache = "public, max-age=31536000, immutable"
	}
	if name != "" && s.serveUIFile(w, r, name, cache) {
		return true
	}
	// The root is always the app; any other address only for a navigation.
	if name != "" {
		w.Header().Set("Vary", "Accept")
		if !strings.Contains(r.Header.Get("Accept"), "text/html") {
			return false
		}
	}
	// The app's own "no such site" page, where opening a site ends for someone
	// outside its audience, is a 404 like the edge's (spec §24.6).
	if name == "sites/not-found" {
		r = r.Clone(r.Context())
		r.Header.Del("If-Modified-Since") // a 304 would lose the status
		r.Header.Del("Range")
		return s.serveUIFile(&missing{w}, r, "index.html", "no-store")
	}
	return s.serveUIFile(w, r, "index.html", "no-cache")
}

// missing answers a found file as 404.
type missing struct{ http.ResponseWriter }

func (m *missing) WriteHeader(code int) {
	if code == http.StatusOK {
		code = http.StatusNotFound
	}
	m.ResponseWriter.WriteHeader(code)
}

// serveUIFile serves one file of the web app and reports whether it exists.
// fs.FS rejects any name that is not a clean path inside it, so a request
// cannot reach outside the embedded files.
func (s *Server) serveUIFile(w http.ResponseWriter, r *http.Request, name, cache string) bool {
	f, err := s.ui.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }() // read-only: nothing to lose on close
	info, err := f.Stat()
	content, seekable := f.(io.ReadSeeker)
	if err != nil || info.IsDir() || !seekable {
		return false
	}
	w.Header().Set("Cache-Control", cache)
	if path.Ext(name) == ".webmanifest" { // not in Go's own type table
		w.Header().Set("Content-Type", "application/manifest+json")
	}
	http.ServeContent(w, r, name, info.ModTime(), content)
	return true
}
