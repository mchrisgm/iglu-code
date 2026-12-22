package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func uiServer() *Server {
	return New(Config{UI: fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>Iglu</title>")},
		"assets/app-abc12.js":  {Data: []byte("console.log('iglu')")},
		"manifest.webmanifest": {Data: []byte(`{"name":"Iglu"}`)},
		"sw.js":                {Data: []byte("self.addEventListener('fetch', () => {})")},
	}})
}

// browse makes the request a browser makes when someone opens an address.
func browse(t *testing.T, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	rec := httptest.NewRecorder()
	uiServer().ServeHTTP(rec, req)
	return rec
}

func TestUIServesTheAppAtTheRootAndOnDeepLinks(t *testing.T) {
	// A deep link is a client-side route: the server has no file for it, and
	// the app works out what to show.
	for _, path := range []string{"/", "/igloos/risk-model-q3", "/users/ada.lovelace@firm.example"} {
		rec := browse(t, http.MethodGet, path)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>Iglu</title>") {
			t.Errorf("GET %s = %d %q, want the app page", path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("GET %s Content-Type = %q, want text/html", path, ct)
		}
		// The page names the current asset files, so it must never be stale.
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("GET %s Cache-Control = %q, want no-cache", path, cc)
		}
		if rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("GET %s has no Content-Security-Policy", path)
		}
	}
}

func TestUIServesTheAppAtTheRootToAnyClient(t *testing.T) {
	rec := do(t, uiServer(), http.MethodGet, "/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>Iglu</title>") {
		t.Errorf("GET / without an Accept header = %d, want the app page", rec.Code)
	}
}

func TestUIServesHashedAssetsAsImmutable(t *testing.T) {
	rec := do(t, uiServer(), http.MethodGet, "/assets/app-abc12.js")
	if rec.Code != http.StatusOK || rec.Body.String() != "console.log('iglu')" {
		t.Fatalf("asset = %d %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "javascript") {
		t.Errorf("Content-Type = %q, want javascript", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q", cc)
	}
}

func TestUINeverAnswersForAMissingFileOrTheAPI(t *testing.T) {
	// A missing script answered with HTML fails confusingly in the browser, and
	// API clients must always get the error shape.
	for _, path := range []string{"/assets/gone-123.js", "/favicon.ico"} {
		if rec := do(t, uiServer(), http.MethodGet, path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
	for _, path := range []string{"/api/no-such-thing", "/api"} {
		rec := browse(t, http.MethodGet, path)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
			continue
		}
		if got := decode[Error](t, rec); got.Error != "not_found" {
			t.Errorf("GET %s error = %q", path, got.Error)
		}
	}
}

func TestUIOnlyAnswersReads(t *testing.T) {
	rec := browse(t, http.MethodPost, "/igloos")
	if rec.Code != http.StatusNotFound {
		t.Errorf("POST /igloos = %d, want 404", rec.Code)
	}
	if rec := browse(t, http.MethodHead, "/"); rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Errorf("HEAD / = %d with %d body bytes, want 200 and none", rec.Code, rec.Body.Len())
	}
}

func TestUIKeepsAPIRoutesAndTheir405(t *testing.T) {
	if rec := do(t, uiServer(), http.MethodGet, "/healthz"); !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Errorf("GET /healthz = %q, want the health JSON", rec.Body.String())
	}
	if rec := do(t, uiServer(), http.MethodPost, "/healthz"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /healthz = %d, want 405", rec.Code)
	}
}

func TestTheManifestAndServiceWorkerAreServedForInstalling(t *testing.T) {
	// Spec §29.4: browsers want the manifest's own type, and a worker that is
	// always checked with the server, so a release reaches every page.
	rec := do(t, uiServer(), http.MethodGet, "/manifest.webmanifest")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/manifest+json" {
		t.Errorf("manifest = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	rec = do(t, uiServer(), http.MethodGet, "/sw.js")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") || rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("sw.js = %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control"))
	}
}

// Spec §24.6: a viewer outside a site's audience ends on a page answered 404.
func TestUIAnswersTheSiteNotFoundPageWith404(t *testing.T) {
	rec := browse(t, http.MethodGet, "/sites/not-found")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "<title>Iglu</title>") {
		t.Errorf("GET /sites/not-found = %d %q, want the app page with 404", rec.Code, rec.Body.String())
	}
}
