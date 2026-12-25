package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// sessions stands in for the session store: a key lasts while it is listed.
type sessions struct {
	mu   sync.Mutex
	keys map[string]identity.Session
	used int // how often one was said to be in use
}

func (m *sessions) Used(context.Context, []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.used++
	return nil
}

func (m *sessions) uses() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.used
}

func (m *sessions) SessionByKey(_ context.Context, key []byte) (identity.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.keys[string(key)]; ok {
		return s, nil
	}
	return identity.Session{}, identity.ErrNoSession
}

func (m *sessions) end(key []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.keys, string(key))
}

type fixture struct {
	*Service
	pool     *pgxpool.Pool
	sessions *sessions
	clock    time.Time
	seen     []*http.Request // what reached the upstream
}

func newFixture(t *testing.T, cfg Config) *fixture {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	f := &fixture{pool: pool, sessions: &sessions{keys: map[string]identity.Session{}}, clock: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)}
	f.Service = New(pool, f.sessions, cfg)
	f.Now = func() time.Time { return f.clock }
	f.Upstream = func(store.Igloo, Visitor) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.seen = append(f.seen, r)
			_, _ = w.Write([]byte("code-server"))
		})
	}
	return f
}

// person adds someone with a live session and a running igloo, and returns
// the session and the igloo's id and short id.
func (f *fixture) person(t *testing.T, name string) (identity.Session, string, string) {
	t.Helper()
	ctx := context.Background()
	key := sha256.Sum256([]byte(name))
	var user, id, short string
	err := f.pool.QueryRow(ctx, `WITH u AS (INSERT INTO users (display_name) VALUES ($1) RETURNING id),
		s AS (INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at)
			SELECT $2, id, 'microsoft', 'test', now(), now(), now() + interval '8 hours' FROM u)
		INSERT INTO igloos (owner_id, name, status, ip) SELECT id, lower($1), 'running', '10.77.0.9' FROM u
		RETURNING owner_id::text, id::text, short_id`, name, key[:]).Scan(&user, &id, &short)
	if err != nil {
		t.Fatal(err)
	}
	s := identity.Session{UserID: user, Key: key[:]}
	f.sessions.mu.Lock()
	f.sessions.keys[string(key[:])] = s
	f.sessions.mu.Unlock()
	return s, id, short
}

const browser = "Mozilla/5.0 (test)"

func (f *fixture) do(method, target string, header http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.Header = header.Clone()
	if r.Header == nil {
		r.Header = http.Header{}
	}
	if r.Header.Get("User-Agent") == "" {
		r.Header.Set("User-Agent", browser)
	}
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, r)
	return rec
}

func TestShortIDsAreTwelveCharactersOfBase32(t *testing.T) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	_, _, short := f.person(t, "Ada")
	if !shortID.MatchString(short) {
		t.Errorf("short id %q", short)
	}
}

func TestOpeningTakesATicketToTheWorkspaceAndSetsItsCookie(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	ada, id, short := f.person(t, "Ada")
	bob, _, bobShort := f.person(t, "Bob")

	if _, err := f.Open(ctx, bob, id, browser, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("Bob opening Ada's igloo: %v", err)
	}
	link, err := f.Open(ctx, ada, id, browser, "")
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(link)
	if u.Scheme != "https" || u.Host != short+".ws.example" || u.Path != "/__iglu/auth" || u.Query().Get("ticket") == "" {
		t.Fatalf("open link %s", link)
	}
	host := "https://" + u.Host

	// Another browser cannot use the ticket.
	if rec := f.do("GET", link, http.Header{"User-Agent": {"curl/8"}}); rec.Code != http.StatusNotFound {
		t.Errorf("a ticket from another browser = %d", rec.Code)
	}
	link, _ = f.Open(ctx, ada, id, browser, "")
	rec := f.do("GET", link, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("exchange = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	cookie := rec.Result().Cookies()[0]
	if cookie.Name != "__Host-iglu-ws" || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.MaxAge != 8*3600 {
		t.Errorf("cookie %+v", cookie)
	}
	if rec := f.do("GET", link, nil); rec.Code != http.StatusNotFound {
		t.Errorf("a ticket used twice = %d", rec.Code)
	}
	// A port preview lands on code-server's proxy; any other next is ignored.
	link, _ = f.Preview(ctx, ada, id, browser, 8501)
	if rec := f.do("GET", link, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/proxy/8501/" {
		t.Errorf("preview = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	link, _ = f.Open(ctx, ada, id, browser, "")
	if rec := f.do("GET", link+"&next=//evil.example/", nil); rec.Header().Get("Location") != "/" {
		t.Errorf("a next elsewhere = %s", rec.Header().Get("Location"))
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("no framing protection")
	}

	// The cookie reaches code-server's pages, without the browser's credentials.
	jar := http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}, "Authorization": {"Bearer x"}}
	// Only the page code-server itself frames may be framed, by the igloo's own pages.
	if h := f.do("GET", host+"/stable-1/static"+workerPage, jar).Header(); h.Get("X-Frame-Options") != "SAMEORIGIN" || !slices.Contains(h.Values("Content-Security-Policy"), "frame-ancestors 'self'") {
		t.Errorf("the page of browser extensions = %v", h)
	}
	if rec := f.do("GET", host+"/static/app.js", jar); rec.Code != http.StatusOK || rec.Body.String() != "code-server" || rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("proxied = %d %s", rec.Code, rec.Body)
	}
	got := f.seen[len(f.seen)-1]
	if got.URL.Path != "/static/app.js" {
		t.Errorf("upstream path %s", got.URL.Path)
	}
	if rec := f.do("GET", "https://"+bobShort+".ws.example/", jar); rec.Code != http.StatusNotFound {
		t.Errorf("Ada's cookie on Bob's igloo = %d", rec.Code)
	}

	// A WebSocket must come from the workspace's own page.
	ws := jar.Clone()
	ws.Set("Connection", "Upgrade")
	ws.Set("Upgrade", "websocket")
	ws.Set("Origin", "https://evil.example")
	if rec := f.do("GET", host+"/socket", ws); rec.Code != http.StatusForbidden {
		t.Errorf("a WebSocket from another origin = %d", rec.Code)
	}
	ws.Set("Origin", host)
	if rec := f.do("GET", host+"/socket", ws); rec.Code != http.StatusOK {
		t.Errorf("a WebSocket from the workspace = %d", rec.Code)
	}

	// A stopped igloo shows a page that offers to start it.
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET status = 'stopped' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if rec := f.do("GET", host+"/", jar); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "Start it?") {
		t.Errorf("stopped = %d %s", rec.Code, rec.Body)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET status = 'running' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}

	// Signing out ends the workspace cookie at the next check, five minutes on.
	f.sessions.end(ada.Key)
	if rec := f.do("GET", host+"/", jar); rec.Code != http.StatusOK {
		t.Errorf("within five minutes of the check = %d", rec.Code)
	}
	f.clock = f.clock.Add(5 * time.Minute)
	if rec := f.do("GET", host+"/", jar); rec.Code != http.StatusNotFound {
		t.Errorf("after the session ended = %d", rec.Code)
	}
}

func TestPathWorkspacesLiveUnderTheMainOrigin(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, Config{PathMode: true, BaseURL: "http://localhost:8787"})
	ada, id, short := f.person(t, "Ada")
	link, err := f.Open(ctx, ada, id, browser, "")
	if err != nil || !strings.HasPrefix(link, "http://localhost:8787/w/"+short+"/__iglu/auth?ticket=") {
		t.Fatalf("open = %s, %v", link, err)
	}
	rec := f.do("GET", link, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/w/"+short+"/" {
		t.Fatalf("exchange = %d %s", rec.Code, rec.Header().Get("Location"))
	}
	cookie := rec.Result().Cookies()[0]
	if cookie.Name != "__Host-iglu-ws-"+short {
		t.Errorf("cookie %s", cookie.Name)
	}
	jar := http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}}
	if rec := f.do("GET", "http://localhost:8787/w/"+short+"/out/main.js", jar); rec.Code != http.StatusOK || f.seen[0].URL.Path != "/out/main.js" {
		t.Errorf("proxied = %d", rec.Code)
	}
	if _, _, _, ok := f.Route(httptest.NewRequest("GET", "/api/igloos", nil)); ok {
		t.Error("the API is not a workspace")
	}
}

func TestNoWorkspaceOriginMeansNoOpen(t *testing.T) {
	f := newFixture(t, Config{BaseURL: "https://iglu.example"})
	ada, id, _ := f.person(t, "Ada")
	if _, err := f.Open(context.Background(), ada, id, browser, ""); !errors.Is(err, ErrNoOrigin) {
		t.Errorf("open = %v", err)
	}
}

// Spec §12.18: a Windows igloo has a desktop, on Iglu's own page, and no host.
func TestAWindowsIglooOpensIglusDesktopPage(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, Config{BaseURL: "https://iglu.example"}) // no workspace origin is needed
	ada, id, short := f.person(t, "Ada")
	bob, _, _ := f.person(t, "Bob")
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET workspace_kind = 'vm_windows' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"", "desktop"} {
		if link, err := f.Open(ctx, ada, id, browser, app); err != nil || link != "https://iglu.example/desktop/"+id {
			t.Errorf("open %q = %s, %v", app, link, err)
		}
	}
	if _, err := f.Open(ctx, ada, id, browser, "vscode"); !errors.Is(err, ErrNoApp) {
		t.Errorf("VS Code: %v", err)
	}
	if _, err := f.Open(ctx, bob, id, browser, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone else: %v", err)
	}
	if _, _, ok := parseSite(short + "--desktop"); ok {
		t.Error("the desktop has a host")
	}
	// A terminal beside it is for its owner alone.
	ig := store.Igloo{WorkspaceKind: "vm_windows", AppsJson: []byte(`{"apps":["desktop","terminal"]}`)}
	for role, want := range map[string]string{Owner: "desktop terminal", Support: "desktop"} {
		if got := strings.Join(visit{Visitor: Visitor{Role: role}}.opens(ig), " "); got != want {
			t.Errorf("%s opens %s, want %s", role, got, want)
		}
	}
}

func TestCodeServerProxyDropsCredentials(t *testing.T) {
	var got http.Header
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Clone() }))
	defer upstream.Close()
	addr, _ := url.Parse(upstream.URL)
	h := (&Service{}).proxyTo(addr, store.Igloo{Name: "alpha"}, Visitor{Role: Owner, App: "vscode"})
	r := httptest.NewRequest("GET", "https://abc.ws.example/x", nil)
	r.Header.Set("Cookie", "__Host-iglu-ws=secret")
	r.Header.Set("Authorization", "Bearer secret")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if got.Get("Cookie") != "" || got.Get("Authorization") != "" || got.Get("X-Forwarded-Host") != "abc.ws.example" || got.Get("X-Forwarded-Proto") != "https" {
		t.Errorf("upstream saw %v", got)
	}
	r.Header.Set("Origin", "https://abc--terminal.ws.example")
	(&Service{}).proxyTo(addr, store.Igloo{Name: "alpha"}, Visitor{Role: Owner, App: "terminal"}).ServeHTTP(httptest.NewRecorder(), r)
	if got.Get("Origin") != upstream.URL {
		t.Errorf("ttyd, which takes only its own page, saw the origin %s", got.Get("Origin"))
	}
	rec := httptest.NewRecorder()
	(&Service{}).proxyTo(&url.URL{Scheme: "http", Host: "127.0.0.1:1"}, store.Igloo{Name: "alpha"}, Visitor{Role: Owner, App: "vscode"}).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusBadGateway || !bytes.Contains(rec.Body.Bytes(), []byte("Can’t reach alpha")) {
		t.Errorf("unreachable = %d %s", rec.Code, rec.Body)
	}
}

func TestEachAppHasItsOwnHostTicketAndCookie(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	var reached []string
	f.Upstream = func(_ store.Igloo, v Visitor) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached = append(reached, v.App) })
	}
	var events []audit.Event
	f.Record = func(_ context.Context, e audit.Event) error { events = append(events, e); return nil }
	ada, id, short := f.person(t, "Ada")
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET apps_json = '{"apps":["jupyterlab","vscode"]}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}

	// The default app is JupyterLab, on its own host.
	link, err := f.Open(ctx, ada, id, browser, "")
	if u, _ := url.Parse(link); err != nil || u.Host != short+"--jupyter.ws.example" {
		t.Fatalf("default app link %s, %v", link, err)
	}
	if _, err := f.Open(ctx, ada, id, browser, "rstudio"); !errors.Is(err, ErrNoApp) {
		t.Errorf("RStudio, which the igloo does not run: %v", err)
	}
	rec := f.do("GET", link, nil)
	if rec.Code != http.StatusSeeOther || len(events) != 1 || events[0].Action != "igloo.app.session_start" || events[0].Details["app"] != "jupyterlab" {
		t.Fatalf("exchange %d, events %+v", rec.Code, events)
	}
	jupyter := http.Header{"Cookie": {rec.Result().Cookies()[0].String()}}
	if rec := f.do("GET", "https://"+short+"--jupyter.ws.example/lab", jupyter); rec.Code != http.StatusOK {
		t.Errorf("JupyterLab with its cookie = %d", rec.Code)
	}
	// A JupyterLab ticket does not open code-server's host, nor its cookie.
	link, _ = f.Open(ctx, ada, id, browser, "jupyterlab")
	if rec := f.do("GET", strings.Replace(link, "--jupyter", "", 1), nil); rec.Code != http.StatusNotFound {
		t.Errorf("a JupyterLab ticket on code-server's host = %d", rec.Code)
	}
	if rec := f.do("GET", "https://"+short+".ws.example/", jupyter); rec.Code != http.StatusNotFound {
		t.Errorf("JupyterLab's cookie on code-server's host = %d", rec.Code)
	}
	// An app the igloo stops running is gone from its host too.
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET apps_json = '{"apps":["vscode"]}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if rec := f.do("GET", "https://"+short+"--jupyter.ws.example/lab", jupyter); rec.Code != http.StatusNotFound {
		t.Errorf("JupyterLab after it was removed = %d", rec.Code)
	}
	if !slices.Equal(reached, []string{"jupyterlab"}) {
		t.Errorf("reached %v", reached)
	}
	for _, bad := range []string{short + "--vscode", short + "--", short + "--jupyter--x", "x--jupyter"} {
		if _, _, ok := parseSite(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}

	// Ended sessions are audited when swept.
	f.clock = f.clock.Add(9 * time.Hour)
	if err := f.EndSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if last := events[len(events)-1]; last.Action != "igloo.app.session_end" || last.Details["app"] != "jupyterlab" {
		t.Errorf("last event %+v", last)
	}
}

// An app session's end is audited however it came: by the timer once the
// igloo stops or the session expires, at sign-out, and when the igloo or the
// sign-in it came from is deleted. The end says how long it lasted and which
// browser had it (spec §12.13, §12.15).
func TestAppSessionEndsAreAuditedWithTheirReason(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	f.clock = time.Now()
	f.ClientIP = func(context.Context) netip.Addr { return netip.MustParseAddr("192.0.2.7") }
	var events []audit.Event
	f.Record = func(_ context.Context, e audit.Event) error { events = append(events, e); return nil }
	ada, id, short := f.person(t, "Ada")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// start opens an app 90 minutes before now.
	var cookie *http.Cookie
	start := func() {
		t.Helper()
		f.clock = f.clock.Add(-90 * time.Minute)
		link, err := f.Open(ctx, ada, id, browser, "")
		if err != nil {
			t.Fatal(err)
		}
		rec := f.do("GET", link, nil)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("exchange %d", rec.Code)
		}
		cookie = rec.Result().Cookies()[0]
		f.clock = f.clock.Add(90 * time.Minute)
	}
	ended := func(reason string, lasted time.Duration) {
		t.Helper()
		n := len(events)
		if err := f.EndSessions(ctx); err != nil {
			t.Fatal(err)
		}
		if err := f.EndSessions(ctx); err != nil || len(events) > n+1 {
			t.Fatalf("an end was audited %d times, %v", len(events)-n, err)
		}
		last := events[len(events)-1]
		secs, _ := last.Details["duration_seconds"].(int)
		if last.Action != "igloo.app.session_end" || last.Details["reason"] != reason || last.Details["app"] != "vscode" || last.TargetID != id ||
			last.Actor.UserID != ada.UserID || last.Actor.IP != "192.0.2.7" || last.Actor.UserAgent != browser || time.Duration(secs)*time.Second-lasted > time.Minute || lasted-time.Duration(secs)*time.Second > time.Minute {
			t.Errorf("want an end for %s after %s, last event %+v", reason, lasted, last)
		}
	}
	start()
	if err := f.EndSessions(ctx); err != nil || len(events) != 1 || events[0].Actor.IP != "192.0.2.7" {
		t.Fatalf("a live session was ended, or its start has no address: %v %+v", err, events)
	}
	f.SignedOut(ctx, ada.Key)
	if len(events) != 2 {
		t.Fatalf("signing out was not audited at once: %+v", events)
	}
	ended("sign_out", 90*time.Minute)
	start()
	exec(`UPDATE igloos SET status = 'stopped' WHERE id = $1`, id)
	ended("stopped", 90*time.Minute)
	// The tab still says why, whenever it is asked, but gets nobody back in.
	shows := func(want int, text string) {
		t.Helper()
		f.Recheck()
		for _, path := range []string{"/", ownPath + "together"} {
			if rec := f.do("GET", "https://"+short+".ws.example"+path, http.Header{"Cookie": {cookie.String()}}); rec.Code != want || !strings.Contains(rec.Body.String(), text) {
				t.Errorf("%s = %d %s, want %d with %q", path, rec.Code, rec.Body, want, text)
			}
		}
	}
	shows(http.StatusServiceUnavailable, "Start it?")
	exec(`UPDATE igloos SET status = 'running' WHERE id = $1`, id)
	shows(http.StatusNotFound, "Nothing to open here")
	if f.stillOpen(ctx, hashOf(cookie.Value), Visitor{Role: Owner, App: "vscode"}) {
		t.Error("a connection stays open on a session that ended")
	}
	start()
	f.clock = f.clock.Add(9 * time.Hour)
	kept := f.Record
	f.Record = func(context.Context, audit.Event) error { return errors.New("the audit log is down") }
	if err := f.EndSessions(ctx); err == nil {
		t.Error("an end that could not be audited went unnoticed")
	}
	f.Record = kept // the next run audits it
	ended("expired", 8*time.Hour)
	f.clock = f.clock.Add(-9 * time.Hour)
	start()
	exec(`DELETE FROM sessions WHERE id_hash = $1`, ada.Key) // ended everywhere, by an admin or a suspension
	ended("sign_out", 90*time.Minute)
	exec(`INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at) VALUES ($1, $2, 'microsoft', 'test', now(), now(), now() + interval '8 hours')`, ada.Key, ada.UserID)
	start()
	exec(`DELETE FROM igloos WHERE id = $1`, id)
	ended("deleted", 90*time.Minute)
}
