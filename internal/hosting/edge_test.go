package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// keys is a session store for tests: user ID by session key.
type keys map[string]string

func (k keys) SessionByKey(_ context.Context, key []byte) (identity.Session, error) {
	if user, ok := k[string(key)]; ok {
		return identity.Session{UserID: user}, nil
	}
	return identity.Session{}, identity.ErrNoSession
}

// upstream is a site's app that remembers what reached it and answers with
// headers the edge must clean.
type upstream struct{ got *http.Request }

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.got = r
	h := w.Header()
	h.Set("Server", "streamlit/1.0")
	h.Set("X-Powered-By", "tornado")
	h.Add("Set-Cookie", "theme=dark; Domain=apps.firm.internal; Path=/")
	h.Add("Set-Cookie", "__Host-iglu-site=forged; Path=/; Secure")
	_, _ = w.Write([]byte("hello"))
}

const browser = "Mozilla/5.0 test"

func TestTheEdgeLetsInOnlyTheAudience(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET ip = '10.20.0.5'`); err != nil {
		t.Fatal(err)
	}
	f.ents[f.owner]["hosting.audience"] = json.RawMessage(`"any_user"`)
	site, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501, Exposure: "iglu_users", Audience: Audience{Users: []string{f.other}}})
	if err != nil {
		t.Fatal(err)
	}
	app := &upstream{}
	sessions := keys{"bob-session": f.other, "alice-session": f.owner}
	for key, user := range map[string]string{"bob-session": f.other, "alice-session": f.owner, "eve": f.other} {
		if _, err := f.pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
			VALUES ($1, $2, 'microsoft', '', now(), now(), now() + interval '1 day')`, []byte(key), user); err != nil {
			t.Fatal(err)
		}
	}
	e := &Edge{Sites: f.svc, Sessions: sessions, BaseURL: "https://iglu.firm.internal", Now: func() time.Time { return f.now },
		Upstream: func(store.Site, store.Igloo) http.Handler { return app }}
	do := func(method, target string, cookie *http.Cookie, header ...string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, target, nil)
		r.Header.Set("User-Agent", browser)
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		return w
	}
	open := func(user, key string) *http.Cookie {
		t.Helper()
		address, err := f.svc.Open(ctx, audit.Actor{UserID: user}, []byte(key), browser, "myapp", "/page?x=1", nil)
		if err != nil {
			t.Fatal(err)
		}
		w := do(http.MethodGet, address, nil)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/page?x=1" {
			t.Fatalf("handshake: %d %s", w.Code, w.Header().Get("Location"))
		}
		if again := do(http.MethodGet, address, nil); again.Code != http.StatusNotFound {
			t.Errorf("a ticket used twice: %d", again.Code)
		}
		for _, c := range w.Result().Cookies() {
			if c.Name == cookieName && c.HttpOnly && c.Secure && c.Path == "/" && c.Domain == "" {
				return c
			}
		}
		t.Fatalf("no host-only site cookie: %v", w.Header().Values("Set-Cookie"))
		return nil
	}

	if !e.Owns(httptest.NewRequest(http.MethodGet, "https://myapp.apps.firm.internal/", nil)) || e.Owns(httptest.NewRequest(http.MethodGet, "https://iglu.firm.internal/", nil)) {
		t.Error("Owns should take names in the web zone only")
	}
	w := do(http.MethodGet, "https://myapp.apps.firm.internal/page?x=1", nil)
	want := "https://iglu.firm.internal/sites/open?" + url.Values{"name": {"myapp"}, "next": {"/page?x=1"}}.Encode()
	if w.Code != http.StatusFound || w.Header().Get("Location") != want {
		t.Errorf("no cookie: %d %s, want a sign-in at %s", w.Code, w.Header().Get("Location"), want)
	}
	for _, c := range []struct{ name, method, target string }{
		{"unknown name", http.MethodGet, "https://nosuch.apps.firm.internal/"},
		{"outside the zone", http.MethodGet, "https://myapp.elsewhere.example/"},
		{"nested name", http.MethodGet, "https://a.myapp.apps.firm.internal/"},
		{"a post without a cookie", http.MethodPost, "https://myapp.apps.firm.internal/"},
	} {
		if w := do(c.method, c.target, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", c.name, w.Code)
		}
	}
	address, err := f.svc.Open(ctx, audit.Actor{UserID: f.other}, []byte("bob-session"), "another browser", "myapp", "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	if w := do(http.MethodGet, address, nil); w.Code != http.StatusNotFound {
		t.Errorf("a ticket from another browser: %d", w.Code)
	}
	stranger := f.row(t, `INSERT INTO users (display_name) VALUES ('Eve') RETURNING id::text`)
	if _, err := f.svc.Open(ctx, audit.Actor{UserID: stranger}, []byte("eve"), browser, "myapp", "/", nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone outside the audience opened it: %v", err)
	}

	bob := open(f.other, "bob-session")
	w = do(http.MethodGet, "https://myapp.apps.firm.internal/page", bob, "X-Iglu-Viewer", "upn=forged", "Cookie", "__Host-iglu-session=main; mine=1")
	if w.Code != http.StatusOK || w.Body.String() != "hello" {
		t.Fatalf("the audience: %d %s", w.Code, w.Body.String())
	}
	if app.got.Header.Get("X-Iglu-Viewer") != "" || strings.Contains(app.got.Header.Get("Cookie"), "__Host-iglu") {
		t.Errorf("Iglu's headers reached the site: %v", app.got.Header)
	}
	h := w.Header()
	if h.Get("Server") != "" || h.Get("X-Powered-By") != "" || h.Get("Strict-Transport-Security") == "" ||
		h.Get("Content-Security-Policy") != "frame-ancestors 'none'" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("response headers: %v", h)
	}
	if got := h.Values("Set-Cookie"); len(got) != 1 || strings.Contains(strings.ToLower(got[0]), "domain") {
		t.Errorf("site cookies: %v, want only theme without its domain", got)
	}

	// Pass identity tells the site who is looking.
	f.svc.Settings.(values)["hosting.short_names"] = `true`
	if _, err := f.svc.Update(ctx, alice, site.ID.String(), Draft{Name: "myapp", Port: 8501, Exposure: "iglu_users", Audience: Audience{Users: []string{f.other}}, PassIdentity: true}); err != nil {
		t.Fatal(err)
	}
	if w := do(http.MethodGet, "https://myapp.apps.firm.internal/", bob); w.Code != http.StatusOK || app.got.Header.Get("X-Iglu-Viewer") != "upn=; name=Bob" {
		t.Errorf("pass identity: %d %q", w.Code, app.got.Header.Get("X-Iglu-Viewer"))
	}
	// A WebSocket from another origin is refused.
	if w := do(http.MethodGet, "https://myapp.apps.firm.internal/ws", bob, "Connection", "Upgrade", "Upgrade", "websocket", "Origin", "https://evil.example"); w.Code != http.StatusForbidden {
		t.Errorf("cross-origin WebSocket: %d", w.Code)
	}

	// Narrowed to its owner, the site is gone for Bob at once.
	alicesCookie := open(f.owner, "alice-session")
	if _, err := f.svc.Update(ctx, alice, site.ID.String(), Draft{Name: "myapp", Port: 8501, Exposure: "private"}); err != nil {
		t.Fatal(err)
	}
	if w := do(http.MethodGet, "https://myapp.apps.firm.internal/", bob); w.Code != http.StatusNotFound {
		t.Errorf("after narrowing: %d", w.Code)
	}
	delete(sessions, "alice-session")
	if w := do(http.MethodGet, "https://myapp.apps.firm.internal/", alicesCookie); w.Code != http.StatusFound {
		t.Errorf("a signed-out owner's cookie: %d, want a sign-in", w.Code)
	}
	sessions["alice-session"] = f.owner
	if _, err := f.svc.Pause(ctx, alice, site.ID.String(), true); err != nil {
		t.Fatal(err)
	}
	if w := do(http.MethodGet, "https://myapp.apps.firm.internal/", alicesCookie); w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "paused") {
		t.Errorf("paused: %d", w.Code)
	}

	// A rename redirects the old name; a short name goes to the full one.
	if _, err := f.svc.Update(ctx, alice, site.ID.String(), Draft{Name: "riskboard", Port: 8501, Exposure: "private"}); err != nil {
		t.Fatal(err)
	}
	if w := do(http.MethodGet, "https://myapp.apps.firm.internal/a?b=c", nil); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != "https://riskboard.apps.firm.internal/a?b=c" {
		t.Errorf("old name: %d %s", w.Code, w.Header().Get("Location"))
	}
	short := func(host string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		e.ShortNames().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://"+host+"/x", nil))
		return w
	}
	if w := short("riskboard"); w.Code != http.StatusPermanentRedirect || w.Header().Get("Location") != "https://riskboard.apps.firm.internal/x" {
		t.Errorf("short name: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := short("riskboard.apps.firm.internal"); w.Code != http.StatusNotFound {
		t.Errorf("a full name on the short-name listener: %d", w.Code)
	}
}
