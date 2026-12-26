package hosting

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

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

func (k keys) Used(_ context.Context, key []byte) error {
	k["used "+string(key)] = "yes"
	return nil
}

// upstream is a site's app that remembers what reached it and answers with
// headers the edge must clean.
type upstream struct{ got *http.Request }

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.got = r
	h := w.Header()
	h.Set("Server", "streamlit/1.0")
	h.Set("X-Powered-By", "tornado")
	h.Set("Clear-Site-Data", `"cookies"`) // of the whole domain
	h.Set("Strict-Transport-Security", "max-age=1; includeSubDomains")
	h.Add("Set-Cookie", "theme=dark; Domain=apps.firm.internal; Path=/")
	h.Add("Set-Cookie", "iglu_theme=dark")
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
	w = do(http.MethodGet, "https://myapp.apps.firm.internal/page", bob, "X-Iglu-Viewer", "upn=forged", "Cookie", "__Host-iglu-session=main; mine=1; iglu_mine=1")
	if w.Code != http.StatusOK || w.Body.String() != "hello" {
		t.Fatalf("the audience: %d %s", w.Code, w.Body.String())
	}
	page := app.got
	// A link the viewer opens is use of their session, what the page loads is not.
	if sessions["used bob-session"] != "" {
		t.Error("a request nobody made by hand was use of the session")
	}
	if do(http.MethodGet, "https://myapp.apps.firm.internal/page", bob, "Sec-Fetch-User", "?1"); sessions["used bob-session"] == "" {
		t.Error("opening a page was not use of the session")
	}
	if page.Header.Get("X-Iglu-Viewer") != "" || page.Header.Get("Cookie") != "mine=1; iglu_mine=1" {
		t.Errorf("Iglu's headers reached the site: %v", page.Header)
	}
	h := w.Header()
	if h.Get("Server") != "" || h.Get("X-Powered-By") != "" || h.Get("Clear-Site-Data") != "" || h.Get("Strict-Transport-Security") == "" ||
		h.Get("Content-Security-Policy") != "frame-ancestors 'none'" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("response headers: %v", h)
	}
	if got := h.Values("Set-Cookie"); !slices.Equal(got, []string{"theme=dark; Path=/", "iglu_theme=dark"}) {
		t.Errorf("site cookies: %v, want its own without the domain", got)
	}

	// Pass identity tells the site who is looking.
	f.svc.Settings.(values)["hosting.short_names"] = `true`
	if _, err := f.svc.Update(ctx, alice, site.ID.String(), Draft{Name: "myapp", Port: 8501, Exposure: "iglu_users", Audience: Audience{Users: []string{f.other}}, PassIdentity: true}); err != nil {
		t.Fatal(err)
	}
	if w := do(http.MethodGet, "https://myapp.apps.firm.internal/", bob); w.Code != http.StatusOK || app.got.Header.Get("X-Iglu-Viewer") != "upn=; name=Bob" {
		t.Errorf("pass identity: %d %q", w.Code, app.got.Header.Get("X-Iglu-Viewer"))
	}
	// Another site's page is the same site to the browser, which sends Bob's
	// cookie along: it may load this one, not change anything as Bob.
	for name, c := range map[string]struct {
		method  string
		headers []string
		want    int
	}{
		"a sibling's page reads":   {http.MethodGet, []string{"Sec-Fetch-Site", "same-site"}, http.StatusOK},
		"a sibling's page changes": {http.MethodPost, []string{"Origin", "https://evil.apps.firm.internal", "Sec-Fetch-Site", "same-site"}, http.StatusForbidden},
		"says nothing of itself":   {http.MethodDelete, nil, http.StatusForbidden},
		"its own page":             {http.MethodPost, []string{"Origin", "https://myapp.apps.firm.internal"}, http.StatusOK},
		"its own page, no Origin":  {http.MethodPost, []string{"Origin", "null", "Sec-Fetch-Site", "same-origin"}, http.StatusOK},
	} {
		app.got = nil
		if w := do(c.method, "https://myapp.apps.firm.internal/transfer", bob, c.headers...); w.Code != c.want || (app.got != nil) != (c.want == http.StatusOK) {
			t.Errorf("%s: %d, reached the site: %v", name, w.Code, app.got != nil)
		}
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

func TestHaltingAnIglooClosesItsSitesWebSockets(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET ip = '10.20.0.5'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
		VALUES ('alice-session', $1, 'microsoft', '', now(), now(), now() + interval '1 day')`, f.owner); err != nil {
		t.Fatal(err)
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		_, _ = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = brw.Flush()
		_, _ = io.Copy(io.Discard, brw)
	}))
	defer backend.Close()
	target, _ := url.Parse(backend.URL)
	e := &Edge{Sites: f.svc, Sessions: keys{"alice-session": f.owner}, BaseURL: "https://iglu.firm.internal", Now: func() time.Time { return f.now },
		Upstream: func(store.Site, store.Igloo) http.Handler { return httputil.NewSingleHostReverseProxy(target) }}
	front := httptest.NewServer(e)
	defer front.Close()

	address, err := f.svc.Open(ctx, audit.Actor{UserID: f.owner}, []byte("alice-session"), browser, "myapp", "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, address, nil)
	r.Header.Set("User-Agent", browser)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("handshake: %d", w.Code)
	}

	const host = "myapp.apps.firm.internal"
	for _, halt := range []string{`UPDATE igloos SET status = 'quarantined'`, `UPDATE igloos SET network_cut_at = now()`,
		`UPDATE sites SET state = 'paused'`, `UPDATE sites SET state = 'suspended'`} {
		if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'running', network_cut_at = NULL`); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `UPDATE sites SET state = 'live'`); err != nil {
			t.Fatal(err)
		}
		conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprintf(conn, "GET /ws HTTP/1.1\r\nHost: %s\r\nOrigin: https://%s\r\nCookie: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n", host, host, cookies[0].String())
		rd := bufio.NewReader(conn)
		res, err := http.ReadResponse(rd, nil)
		if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("upgrade before %s: %v %v", halt, res, err)
		}
		_ = res.Body.Close()
		// An autosave holds a running igloo in another status for a while:
		// the socket stays.
		if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'saving'`); err != nil {
			t.Fatal(err)
		}
		e.recheckConns(ctx)
		_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := rd.ReadByte(); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("before %s the connection ended: %v", halt, err)
		}
		if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'running'`); err != nil {
			t.Fatal(err)
		}

		if _, err := f.pool.Exec(ctx, halt); err != nil {
			t.Fatal(err)
		}
		e.recheckConns(ctx)
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := rd.ReadByte(); !errors.Is(err, io.EOF) {
			t.Errorf("after %s: %v, want the connection closed", halt, err)
		}
	}

	// A new request to a cut igloo's site does not reach it.
	if _, err := f.pool.Exec(ctx, `UPDATE sites SET state = 'live'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'running', network_cut_at = now()`); err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequest(http.MethodGet, "https://"+host+"/", nil)
	r.AddCookie(cookies[0])
	w = httptest.NewRecorder()
	e.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("a request after a network cut: %d", w.Code)
	}
}

// hearing is keys that also says when a session was used.
type hearing struct {
	keys
	heard chan string
}

func (h hearing) Used(_ context.Context, key []byte) error {
	h.heard <- string(key)
	return nil
}

// Spec §4.1: somebody who works in a hosted app for hours does so over its
// socket, and an app's own heartbeats are nobody's work.
func TestWorkOverASitesSocketIsUseOfTheSession(t *testing.T) {
	f := newFixture(t)
	backend, out := net.Pipe()
	defer func() { _ = out.Close() }()
	heard := make(chan string, 4)
	e := &Edge{Sites: f.svc, Sessions: hearing{heard: heard}, Now: func() time.Time { return f.now }}
	v := &seen{session: []byte("alice-session")}
	c := &closing{Conn: backend, done: func() {}, sent: new(atomic.Int64), used: func() { e.used(t.Context(), v) }}
	send := func(payload byte) {
		go func() {
			_, _ = out.Write(append([]byte{0x82, 0x80 | payload, 1, 2, 3, 4}, make([]byte, payload)...))
		}()
		if _, err := io.ReadFull(c, make([]byte, int(payload)+6)); err != nil {
			t.Fatal(err)
		}
	}
	send(13)
	if len(heard) != 0 {
		t.Error("a heartbeat was use of the session")
	}
	send(80)
	send(80)
	if len(heard) != 1 {
		t.Errorf("typing in the app was use of the session %d times, want once a minute", len(heard))
	}
	f.now = f.now.Add(time.Minute)
	if send(80); len(heard) != 2 {
		t.Errorf("typing a minute later: %d uses, want 2", len(heard))
	}
}

// shared is a fixture with a live site that Bob may view, and a way to sign
// in to it through an edge.
type shared struct {
	*fixture
	site     Site
	sessions keys
}

const sharedHost = "myapp.apps.firm.internal"

func newShared(t *testing.T) *shared {
	t.Helper()
	f := &shared{fixture: newFixture(t)}
	ctx := t.Context()
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET ip = '10.20.0.5'`); err != nil {
		t.Fatal(err)
	}
	f.ents[f.owner]["hosting.audience"] = json.RawMessage(`"any_user"`)
	var err error
	if f.site, err = f.svc.Create(ctx, alice, f.igloo, Draft{Name: "myapp", Type: "live_port", Port: 8501, Exposure: "iglu_users",
		Audience: Audience{Users: []string{f.other}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE sites SET state = 'live'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
		VALUES ('bob-session', $1, 'microsoft', '', now(), now(), now() + interval '1 day')`, f.other); err != nil {
		t.Fatal(err)
	}
	f.sessions = keys{"bob-session": f.other}
	return f
}

// edge is an edge over svc whose live sites answer with app.
func (f *shared) edge(svc *Service, app http.Handler) *Edge {
	return &Edge{Sites: svc, Sessions: f.sessions, BaseURL: "https://iglu.firm.internal", Now: func() time.Time { return f.now },
		Upstream: func(store.Site, store.Igloo) http.Handler { return app }}
}

// bob signs Bob in to the site through e and returns his site cookie.
func (f *shared) bob(t *testing.T, e *Edge) *http.Cookie {
	t.Helper()
	address, err := f.svc.Open(t.Context(), audit.Actor{UserID: f.other}, []byte("bob-session"), browser, "myapp", "/", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, address, nil)
	r.Header.Set("User-Agent", browser)
	w := httptest.NewRecorder()
	e.ServeHTTP(w, r)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("handshake: %d", w.Code)
	}
	return cookies[0]
}

// removeBob takes Bob off the site's audience, through svc.
func (f *shared) removeBob(t *testing.T, svc *Service) {
	t.Helper()
	if _, err := svc.Update(t.Context(), alice, f.site.ID.String(), Draft{Name: "myapp", Port: 8501, Exposure: "iglu_users"}); err != nil {
		t.Fatal(err)
	}
}

// rawBackend is a site's app that answers any request with exactly head, then
// reads until the edge hangs up.
func rawBackend(t *testing.T, head string) http.Handler {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c, brw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		_, _ = brw.WriteString(head)
		_ = brw.Flush()
		_, _ = io.Copy(io.Discard, brw)
	}))
	t.Cleanup(backend.Close)
	at := netip.MustParseAddrPort(strings.TrimPrefix(backend.URL, "http://"))
	ip := at.Addr()
	return Proxy(store.Site{Type: "live_port", RelayPort: pgtype.Int4{Int32: int32(at.Port()), Valid: true}}, store.Igloo{Ip: &ip})
}

// ask sends one request to the edge served at front, over its own connection.
func ask(t *testing.T, front string, cookie *http.Cookie, extra string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(front, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_, _ = fmt.Fprintf(conn, "GET /x HTTP/1.1\r\nHost: %s\r\nUser-Agent: %s\r\nCookie: %s\r\n%s\r\n", sharedHost, browser, cookie.String(), extra)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	return conn, bufio.NewReader(conn)
}

const upgrade = "Origin: https://" + sharedHost + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"

const switching = "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"

// Spec §30: revocation closes WebSockets.
func TestRemovingAViewerClosesTheirWebSocket(t *testing.T) {
	for _, how := range []struct {
		name   string
		revoke func(t *testing.T, f *shared, e *Edge)
	}{
		{"the minute's re-check after the audience changed", func(t *testing.T, f *shared, e *Edge) {
			f.removeBob(t, f.svc)
			e.recheckConns(t.Context())
		}},
		{"the route table noticing the change", func(t *testing.T, f *shared, e *Edge) {
			f.removeBob(t, f.svc)
			if _, err := e.table(t.Context()); err != nil {
				t.Fatal(err)
			}
		}},
		{"the minute's re-check after sign-out", func(t *testing.T, f *shared, e *Edge) {
			delete(f.sessions, "bob-session")
			e.recheckConns(t.Context())
		}},
	} {
		t.Run(how.name, func(t *testing.T) {
			f := newShared(t)
			e := f.edge(f.svc, rawBackend(t, switching))
			front := httptest.NewServer(e)
			defer front.Close()
			conn, rd := ask(t, front.URL, f.bob(t, e), upgrade)
			res, err := http.ReadResponse(rd, nil)
			if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
				t.Fatalf("upgrade: %v %v", res, err)
			}
			_ = res.Body.Close()
			e.recheckConns(t.Context())
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			if _, err := rd.ReadByte(); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("an allowed viewer's socket ended: %v", err)
			}
			how.revoke(t, f, e)
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			if _, err := rd.ReadByte(); !errors.Is(err, io.EOF) {
				t.Errorf("after revocation: %v, want the connection closed", err)
			}
		})
	}
}

// The header rules cover every answer a site gives, early ones and switched
// protocols too (spec §24.6).
func TestTheHeaderRulesCoverEarlyAndSwitchingAnswers(t *testing.T) {
	const hostile = "Set-Cookie: sid=x; Domain=firm.internal\r\nSet-Cookie: __Host-iglu-site=forged; Path=/; Secure\r\nServer: x\r\nX-Powered-By: y\r\n"
	check := func(t *testing.T, res *http.Response) {
		t.Helper()
		if got := res.Header.Values("Set-Cookie"); len(got) != 1 || got[0] != "sid=x" {
			t.Errorf("cookies: %q, want sid=x without its domain", got)
		}
		if res.Header.Get("Server") != "" || res.Header.Get("X-Powered-By") != "" {
			t.Errorf("response headers: %v", res.Header)
		}
	}
	t.Run("103 then 200", func(t *testing.T) {
		f := newShared(t)
		e := f.edge(f.svc, rawBackend(t, "HTTP/1.1 103 Early Hints\r\nLink: </a.css>; rel=preload\r\n"+hostile+
			"\r\nHTTP/1.1 200 OK\r\nContent-Length: 2\r\n"+hostile+"\r\nhi"))
		front := httptest.NewServer(e)
		defer front.Close()
		_, rd := ask(t, front.URL, f.bob(t, e), "")
		early, err := http.ReadResponse(rd, nil)
		if err != nil || early.StatusCode != http.StatusEarlyHints {
			t.Fatalf("early answer: %v %v", early, err)
		}
		_ = early.Body.Close()
		if early.Header.Get("Set-Cookie") != "" || early.Header.Get("Server") != "" || early.Header.Get("Link") == "" {
			t.Errorf("early headers: %v", early.Header)
		}
		res, err := http.ReadResponse(rd, nil)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("answer: %v %v", res, err)
		}
		defer func() { _ = res.Body.Close() }()
		check(t, res)
		h := res.Header
		if h.Get("Content-Security-Policy") != "frame-ancestors 'none'" || h.Get("Referrer-Policy") == "" ||
			h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Strict-Transport-Security") == "" {
			t.Errorf("the edge's own headers: %v", h)
		}
	})
	t.Run("101", func(t *testing.T) {
		f := newShared(t)
		e := f.edge(f.svc, rawBackend(t, strings.TrimSuffix(switching, "\r\n")+hostile+"\r\n"))
		front := httptest.NewServer(e)
		defer front.Close()
		_, rd := ask(t, front.URL, f.bob(t, e), upgrade)
		res, err := http.ReadResponse(rd, nil)
		if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("upgrade: %v %v", res, err)
		}
		defer func() { _ = res.Body.Close() }()
		check(t, res)
	})
}

// Spec §14.1: a site's bytes are metered from the edge, a WebSocket's too.
func TestTheEdgeCountsWhatItSends(t *testing.T) {
	for name, c := range map[string]struct{ answer, extra string }{
		"an answer":   {"HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nhello", ""},
		"a WebSocket": {switching + "hello", upgrade},
	} {
		t.Run(name, func(t *testing.T) {
			f := newShared(t)
			e := f.edge(f.svc, rawBackend(t, c.answer))
			front := httptest.NewServer(e)
			conn, rd := ask(t, front.URL, f.bob(t, e), c.extra)
			res, err := http.ReadResponse(rd, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			if got, err := io.ReadAll(io.LimitReader(rd, 5)); string(got) != "hello" {
				t.Fatalf("read %q, %v", got, err)
			}
			_ = conn.Close()
			front.Close() // waits for the answer to end
			var bytes int64
			for range 100 { // a hijacked connection is not waited for
				if err := f.svc.Flush(t.Context()); err != nil {
					t.Fatal(err)
				}
				if err := f.pool.QueryRow(t.Context(), `SELECT coalesce(sum(bytes), 0) FROM site_request_hours`).Scan(&bytes); err != nil {
					t.Fatal(err)
				}
				if bytes > 0 {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if bytes != 5 {
				t.Errorf("counted %d bytes, want 5", bytes)
			}
		})
	}
}

// Spec §24.6: a change made through one server reaches the others' edges with
// their route table, not the next 5-minute cookie check.
func TestAnAudienceChangeReachesAnotherServersEdge(t *testing.T) {
	f := newShared(t)
	other := New(f.pool, f.svc.Settings)
	other.Now, other.Entitlements, other.Groups = f.svc.Now, f.svc.Entitlements, f.svc.Groups
	app := &upstream{}
	e := f.edge(other, app)
	cookie := f.bob(t, e)
	get := func() int {
		r := httptest.NewRequest(http.MethodGet, "https://"+sharedHost+"/", nil)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		return w.Code
	}
	if code := get(); code != http.StatusOK {
		t.Fatalf("Bob before: %d", code)
	}
	f.removeBob(t, f.svc)
	f.now = f.now.Add(rebuildEvery)
	if code := get(); code != http.StatusNotFound {
		t.Errorf("Bob after he was removed on another server: %d, want 404", code)
	}
}

// An answer still streaming is cut like a socket (spec §15.2, §24.6).
func TestAHaltCutsAnAnswerStillStreaming(t *testing.T) {
	for _, halt := range []string{`UPDATE igloos SET status = 'quarantined'`, `UPDATE igloos SET network_cut_at = now()`, `DELETE FROM sessions`} {
		t.Run(halt, func(t *testing.T) {
			f := newShared(t)
			e := f.edge(f.svc, rawBackend(t, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n"))
			front := httptest.NewServer(e)
			defer front.Close()
			conn, rd := ask(t, front.URL, f.bob(t, e), "")
			defer func() { _ = conn.Close() }() // before front.Close, which waits for the request
			res, err := http.ReadResponse(rd, nil)
			if err != nil || res.StatusCode != http.StatusOK {
				t.Fatalf("answer: %v %v", res, err)
			}
			defer func() { _ = res.Body.Close() }()
			first := make([]byte, 5)
			if _, err := io.ReadFull(res.Body, first); err != nil {
				t.Fatal(err)
			}
			e.recheckConns(t.Context())
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			if _, err := rd.Peek(1); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("before the halt the answer ended: %v", err)
			}
			// A read that timed out stays failed in the body's reader, so
			// watch the connection itself.
			if _, err := f.pool.Exec(t.Context(), halt); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(halt, "DELETE") {
				delete(f.sessions, "bob-session")
			}
			e.recheckConns(t.Context())
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			if _, err := io.ReadAll(rd); err != nil {
				t.Errorf("after the halt: %v, want the answer cut off", err)
			}
			// The request it cut is still in the access log.
			for deadline := time.Now().Add(2 * time.Second); len(f.svc.logs.tail(f.site.ID)) == 0; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the cut request was not logged")
				}
			}
		})
	}
}

// Spec §24.6: the edge checks a viewer again at once on any relevant change,
// not only a change to the site.
func TestTouchChecksViewersAgainAtOnce(t *testing.T) {
	f := newShared(t)
	e := f.edge(f.svc, &upstream{})
	cookie := f.bob(t, e)
	get := func() int {
		r := httptest.NewRequest(http.MethodGet, "https://"+sharedHost+"/", nil)
		r.Header.Set("User-Agent", browser)
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, r)
		return w.Code
	}
	if c := get(); c != http.StatusOK {
		t.Fatalf("before: %d", c)
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, f.other); err != nil {
		t.Fatal(err)
	}
	f.svc.Touch()
	if c := get(); c != http.StatusNotFound {
		t.Errorf("a suspended viewer after a touch: %d", c)
	}
}

// The edge's own loop ends what is open once it is told, not at its next
// minute (spec §15.3).
func TestTouchEndsWhatIsOpenAtOnce(t *testing.T) {
	f := newShared(t)
	e := f.edge(f.svc, rawBackend(t, "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n5\r\nhello\r\n"))
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go e.Run(ctx)
	front := httptest.NewServer(e)
	defer front.Close()
	conn, rd := ask(t, front.URL, f.bob(t, e), "")
	defer func() { _ = conn.Close() }()                   // before front.Close, which waits for the request
	if _, err := http.ReadResponse(rd, nil); err != nil { //nolint:bodyclose // the connection under it is read to its end and closed
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE igloos SET status = 'quarantined'`); err != nil {
		t.Fatal(err)
	}
	f.svc.Touch()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadAll(rd); err != nil {
		t.Errorf("after the touch: %v, want the answer cut off", err)
	}
}

// What can take away something a person has open is announced on the channels
// the servers listen to, so each checks again (spec §15.3, §24.6); what only
// counts is not.
func TestSessionAndAccountChangesAreAnnounced(t *testing.T) {
	f := newShared(t)
	ctx := t.Context()
	conn, err := f.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "LISTEN iglu_entitlements; LISTEN iglu_changes"); err != nil {
		t.Fatal(err)
	}
	project := f.row(t, `INSERT INTO projects (name, slug, owner_id) VALUES ('P', 'pp', $1) RETURNING id::text`, f.owner)
	f.row(t, `INSERT INTO cli_tokens (user_id, machine, os, client_version, scopes, token_hash, token_expires_at, refresh_hash, created_at, last_used_at, expires_at)
		VALUES ($1, 'laptop', 'linux', '1.0.0', '{tunnel}', 'a', now() + interval '1 day', 'b', now(), now(), now() + interval '1 day') RETURNING id::text`, f.other)
	for _, c := range []struct{ sql, table string }{
		{`UPDATE cli_tokens SET last_used_at = now()`, ""},
		{`UPDATE cli_tokens SET revoked_at = now()`, "cli_tokens"},
		{`UPDATE igloos SET last_active_at = now()`, ""},
		{`UPDATE igloos SET status = 'saving'`, ""},
		{`UPDATE igloos SET status = 'quarantined'`, "igloos"},
		{`UPDATE igloos SET network_cut_at = now()`, "igloos"},
		{`UPDATE sites SET health_failures = health_failures + 1, updated_at = now()`, ""},
		{`UPDATE sites SET state = 'down', updated_at = now()`, "sites"},
		{`INSERT INTO site_names (name, kind) VALUES ('intranet', 'reserved')`, "site_names"},
		{`WITH r AS (INSERT INTO roles (name) VALUES ('auditors') RETURNING id) INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'user', '` + f.other + `' FROM r`, "role_assignments"},
		{`WITH s AS (INSERT INTO support_sessions (igloo_id, user_id, level, reason, security_investigation, created_at, expires_at)
			SELECT id, '` + f.other + `', 'workspace', 'help', false, now(), now() + interval '1 hour' FROM igloos) SELECT`, "support_sessions"},
		{`DELETE FROM support_sessions`, "support_sessions"},
		{`DELETE FROM sessions`, "sessions"},
		{`UPDATE users SET status = 'suspended', suspended_reason = 'manual'`, "users"},
		{`INSERT INTO project_members (project_id, user_id) VALUES ('` + project + `', '` + f.other + `')`, "project_members"},
		{`INSERT INTO barriers (name, mode) VALUES ('wall', 'block')`, "barriers"},
	} {
		if _, err := f.pool.Exec(ctx, c.sql+`; NOTIFY iglu_changes, 'end'`); err != nil {
			t.Fatalf("%s: %v", c.sql, err)
		}
		var heard []string
		for len(heard) == 0 || heard[len(heard)-1] != "end" {
			wait, cancel := context.WithTimeout(ctx, 2*time.Second)
			n, err := conn.Conn().WaitForNotification(wait)
			cancel()
			if err != nil {
				t.Fatal(err)
			}
			heard = append(heard, n.Payload)
		}
		if got := strings.Join(heard[:len(heard)-1], " "); got != c.table {
			t.Errorf("%s announced %q, want %q", c.sql, got, c.table)
		}
	}
}

// Spec §24.6: a site whose igloo a visit is waking says so.
func TestASiteBeingWokenIsWaking(t *testing.T) {
	f := newShared(t)
	ctx := t.Context()
	f.ents[f.owner]["hosting.wake_on_request"] = json.RawMessage(`true`)
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'stopped', settings_json = settings_json || '{"hosting.wake_on_request": true}'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE sites SET wake_on_request = true, state = 'asleep'`); err != nil {
		t.Fatal(err)
	}
	e := f.edge(f.svc, &upstream{})
	e.Wake = func(context.Context, store.Site) error { return nil }
	cookie := f.bob(t, e)
	r := httptest.NewRequest(http.MethodGet, "https://"+sharedHost+"/", nil)
	r.Header.Set("User-Agent", browser)
	r.AddCookie(cookie)
	e.ServeHTTP(httptest.NewRecorder(), r)
	state := func() string { return mustSite(t, f.fixture, f.site.ID.String()).State }
	if s := state(); s != "waking" {
		t.Errorf("after the wake: %s", s)
	}
	f.svc.Health = func(context.Context, store.Site, store.Igloo) error { return nil }
	for _, step := range []struct{ igloo, want string }{{"stopped", "asleep"}, {"starting", "waking"}, {"running", "live"}} {
		if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = $1`, step.igloo); err != nil {
			t.Fatal(err)
		}
		f.now = f.now.Add(time.Minute)
		if err := f.svc.CheckHealth(ctx); err != nil {
			t.Fatal(err)
		}
		if s := state(); s != step.want {
			t.Errorf("igloo %s: %s, want %s", step.igloo, s, step.want)
		}
	}
}
