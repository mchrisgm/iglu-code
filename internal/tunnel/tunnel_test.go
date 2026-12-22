package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/cliapi"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

type settings map[string]string

func (v settings) Decode(key string, into any) error {
	raw, ok := v[key]
	if !ok {
		return errors.New("no setting " + key)
	}
	return json.Unmarshal([]byte(raw), into)
}

type fixture struct {
	*Service
	pool  *pgxpool.Pool
	ents  map[string]json.RawMessage
	done  chan struct{}
	alice string
	token string
	igloo string
	url   string

	mu     sync.Mutex
	clock  time.Time
	events []string
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (f *fixture) one(t *testing.T, sql string, args ...any) (out string) {
	t.Helper()
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (f *fixture) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clock = f.clock.Add(d)
}

func (f *fixture) heard() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.events)
}

func (f *fixture) hear(what string, t Tunnel) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, strings.TrimSpace(what+" "+t.Reason))
}

func newFixture(t *testing.T) *fixture {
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
	f := &fixture{Service: New(pool), pool: pool, done: make(chan struct{}), clock: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC),
		ents: map[string]json.RawMessage{"hosting.local_forward": json.RawMessage("true"), "hosting.ports": json.RawMessage(`["8000-9000"]`)}}
	f.Now = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.clock }
	f.alice = f.one(t, `INSERT INTO users (display_name) VALUES ('Alice') RETURNING id::text`)
	f.token = f.one(t, `INSERT INTO cli_tokens (user_id, machine, os, client_version, scopes, token_hash, token_expires_at, refresh_hash, created_at, last_used_at, expires_at)
		VALUES ($1, 'laptop', 'linux', '1.0.0', '{tunnel}', 'a', $2, 'b', $3, $3, $2) RETURNING id::text`, f.alice, f.clock.Add(12*time.Hour), f.clock)
	f.igloo = f.one(t, `INSERT INTO igloos (owner_id, name, status, ip, settings_json, last_active_at) VALUES ($1, 'risk', 'running', '10.0.0.9', '{"features.file_download": "on"}', $2) RETURNING id::text`,
		f.alice, f.clock.Add(-time.Hour))
	f.Hosting = hosting.New(pool, settings{"hosting.web_zone": `"apps.firm.internal"`, "hosting.default_exposure": `"private"`, "hosting.static_csp_sources": `[]`})
	f.Hosting.Entitlements = func(context.Context, string) (map[string]json.RawMessage, error) { return f.ents, nil }
	f.Hosting.Groups = func(context.Context, string) ([]hosting.GroupRef, error) { return nil, nil }
	f.Upstream = hosting.Mock
	f.Dial = func(_ context.Context, _ store.Igloo, port int) (agentapi.Stream, error) {
		if port == 8999 {
			return nil, &agentapi.Refused{Status: http.StatusNotFound}
		}
		return agentapi.Pipe(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			_, _ = w.Write([]byte("app got " + string(b)))
		})), nil
	}
	f.Lost = func(_ context.Context, t Tunnel) { f.hear("lost", t) }
	var serving sync.WaitGroup
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serving.Add(1)
		defer serving.Done()
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		if err := f.Serve(r.Context(), Caller{f.alice, f.token}, c, f.done, func(_ context.Context, opened bool, t Tunnel) {
			f.hear(map[bool]string{true: "open", false: "close"}[opened], t)
		}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(func() { // a WebSocket outlives the server's Close, and writes its tunnels' end
		ts.Close()
		serving.Wait()
	})
	f.url = ts.URL
	return f
}

// client is an iglu command's side of the WebSocket. ended gives the code
// the server closed it with.
type client struct {
	h2    *http.ClientConn
	ws    *websocket.Conn
	ended chan websocket.StatusCode
}

func (f *fixture) connect(t *testing.T) *client {
	t.Helper()
	ws, _, err := websocket.Dial(context.Background(), f.url, nil) //nolint:bodyclose // the library's answer has no body to close
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.CloseNow() })
	c := &client{ws: ws, ended: make(chan websocket.StatusCode, 1)}
	c.h2, err = cliapi.OpenTunnel(context.Background(), watched{websocket.NetConn(context.Background(), ws, websocket.MessageBinary), c.ended})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ask checks a target; "" means it may be used.
func (c *client) ask(t *testing.T, target string) string {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://iglu"+target, http.NoBody)
	resp, err := c.h2.RoundTrip(req) //nolint:bodyclose // refusalOf or the stream closes it
	if err != nil {
		t.Fatalf("PUT %s: %v", target, err)
	}
	return refusalOf(t, resp)
}

func refusalOf(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 300 {
		return ""
	}
	var r cliapi.Refusal
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || r.Message == "" {
		t.Fatalf("%s: %+v, %v", resp.Status, r, err)
	}
	return r.Code
}

// open is a connection to target.
func (c *client) open(t *testing.T, target string) (agentapi.Stream, string) {
	t.Helper()
	pr, pw := io.Pipe()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://iglu"+target, pr)
	resp, err := c.h2.RoundTrip(req) //nolint:bodyclose // refusalOf or the stream closes it
	if err != nil {
		t.Fatalf("POST %s: %v", target, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, refusalOf(t, resp)
	}
	return agentapi.NewStream(resp.Body, pw), ""
}

// get asks the web app behind st for a page and returns its answer.
func get(t *testing.T, st io.ReadWriter, body string) string {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://app.localhost/page", strings.NewReader(body))
	req.Close = true
	if err := req.Write(st); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(st)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f *fixture) site(t *testing.T, name, kind string, port any) string {
	t.Helper()
	return f.one(t, `INSERT INTO sites (igloo_id, owner_id, name, type, port, folder, exposure, state, relay_port)
		VALUES ($1, $2, $3, $4, $5, CASE WHEN $4 = 'live_port' THEN NULL ELSE 'site' END, 'private', 'live', CASE WHEN $4 = 'live_port' THEN 40000 END) RETURNING id::text`, f.igloo, f.alice, name, kind, port)
}

func TestAConnectionReachesAPortAndASite(t *testing.T) {
	f := newFixture(t)
	c := f.connect(t)
	port, site := "/igloos/"+f.igloo+"/ports/8501", "/sites/"+f.site(t, "myriskapp", "live_port", 8502)
	if why := c.ask(t, port); why != "" {
		t.Fatalf("refused: %s", why)
	}
	st, why := c.open(t, port)
	if why != "" {
		t.Fatalf("refused: %s", why)
	}
	if got := get(t, st, "hello"); !strings.HasSuffix(got, "app got hello") {
		t.Errorf("the port answered %q", got)
	}
	st, why = c.open(t, site)
	if why != "" {
		t.Fatalf("refused: %s", why)
	}
	if got := get(t, st, ""); !strings.Contains(got, "myriskapp") {
		t.Errorf("the site answered %q", got)
	}
	// One tunnel for each target, however many connections it carried.
	if got := f.one(t, `SELECT string_agg(port::text || ' ' || (site_id IS NOT NULL)::text, ', ' ORDER BY port) FROM tunnels WHERE closed_at IS NULL AND token_id = $1`, f.token); got != "8501 false, 8502 true" {
		t.Errorf("open tunnels = %s", got)
	}
	if err := f.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.one(t, `SELECT ((SELECT bool_and(bytes_in > 0 AND bytes_out > 0) FROM tunnels) AND last_active_at = $1)::text FROM igloos`, f.clock); got != "true" {
		t.Error("the bytes were not saved, or did not count as use of the igloo")
	}
	_ = c.ws.Close(websocket.StatusNormalClosure, "")
	eventually(t, func() bool { return len(f.heard()) == 4 })
	if got := f.heard(); !slices.Equal(got, []string{"open", "open", "close finished", "close finished"}) {
		t.Errorf("heard %q", got)
	}
	if got := f.one(t, `SELECT string_agg(close_reason, ',') FROM tunnels WHERE closed_at IS NOT NULL`); got != "finished,finished" {
		t.Errorf("closed with %s", got)
	}
}

func eventually(t *testing.T, ok func() bool) {
	t.Helper()
	for range 400 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("it did not happen in time")
}

func TestATunnelNeedsWhatTheOwnerAndTheIglooAllow(t *testing.T) {
	f := newFixture(t)
	bob := f.one(t, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	port, site := "/igloos/"+f.igloo+"/ports/8501", "/sites/"+f.site(t, "myriskapp", "live_port", 8502)
	for _, c := range []struct{ name, set, target, want string }{
		{"no such igloo", "", "/igloos/" + f.alice + "/ports/8501", "not_found"},
		{"no igloo id", "", "/igloos/risk/ports/8501", "not_found"},
		{"someone else's igloo", "UPDATE igloos SET owner_id = '" + bob + "'", port, "not_found"},
		{"someone else's site", "UPDATE sites SET owner_id = '" + bob + "'", site, "not_found"},
		{"no site id", "", "/sites/myriskapp", "not_found"},
		{"stopped", "UPDATE igloos SET status = 'stopped'", port, "not_running"},
		{"quarantined", "UPDATE igloos SET status = 'quarantined'", port, "quarantined"},
		{"quarantined, its site", "UPDATE igloos SET quarantine_json = '{\"by\": \"x\"}'", site, "quarantined"},
		{"cut from the network", "UPDATE igloos SET network_cut_at = now()", port, "emergency_stop"},
		{"downloads need approval", `UPDATE igloos SET settings_json = '{"features.file_download": "approval"}'`, port, "forward_not_allowed"},
		{"downloads need approval, a site", `UPDATE igloos SET settings_json = '{"features.file_download": "approval"}'`, site, "forward_not_allowed"},
		{"a port the policies leave out", "", "/igloos/" + f.igloo + "/ports/7999", "port_not_allowed"},
		{"the agent's port", "", "/igloos/" + f.igloo + "/ports/8081", "port_not_allowed"},
		{"no port", "", "/igloos/" + f.igloo + "/ports/http", "port_not_allowed"},
		{"a paused site", "UPDATE sites SET state = 'paused'", site, "site_closed"},
		{"an ended site", "UPDATE sites SET ended_at = now()", site, "not_found"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.set != "" {
				f.exec(t, c.set)
			}
			if got := f.connect(t).ask(t, c.target); got != c.want {
				t.Errorf("refused with %q, want %q", got, c.want)
			}
			f.exec(t, `UPDATE igloos SET owner_id = $1, status = 'running', quarantine_json = '{}', network_cut_at = NULL, settings_json = '{"features.file_download": "on"}'`, f.alice)
			f.exec(t, `UPDATE sites SET owner_id = $1, state = 'live', ended_at = NULL`, f.alice)
		})
	}
	if n := f.one(t, "SELECT count(*)::text FROM tunnels"); n != "0" {
		t.Errorf("%s refused tunnels were recorded", n)
	}
	if _, why := f.connect(t).open(t, "/igloos/"+f.igloo+"/ports/8999"); why != "nothing_listening" {
		t.Errorf("a silent port: %q", why)
	}
}

// Whatever ends the right to a tunnel ends the open one too, and leaves the
// command's others alone.
func TestAnOpenTunnelIsCut(t *testing.T) {
	for _, c := range []struct{ name, set, want string }{
		{"killed", "UPDATE tunnels SET killed_at = now() WHERE port = 8501", "killed"},
		{"quarantined", "UPDATE igloos SET status = 'quarantined' WHERE name = 'risk'", "quarantined"},
		{"emergency stop", "UPDATE igloos SET network_cut_at = now() WHERE name = 'risk'", "emergency_stop"},
		{"another owner", "UPDATE igloos SET owner_id = (SELECT id FROM users WHERE display_name = 'Bob') WHERE name = 'risk'", "not_owner"},
		{"downloads turned off", `UPDATE igloos SET settings_json = '{"features.file_download": "off"}' WHERE name = 'risk'`, "not_allowed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.exec(t, "INSERT INTO users (display_name) VALUES ('Bob')")
			other := f.one(t, `INSERT INTO igloos (owner_id, name, status, ip, settings_json) VALUES ($1, 'other', 'running', '10.0.0.8', '{"features.file_download": "on"}') RETURNING id::text`, f.alice)
			con := f.connect(t)
			st, _ := con.open(t, "/igloos/"+f.igloo+"/ports/8501")
			keep, _ := con.open(t, "/igloos/"+other+"/ports/8502")
			if err := f.Pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.exec(t, c.set)
			f.advance(policyEvery)
			if err := f.Pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadAll(st); err == nil {
				t.Error("the connection ended as if the app had finished")
			}
			if got := f.heard(); !slices.Equal(got, []string{"open", "open", "close " + c.want}) {
				t.Errorf("heard %q", got)
			}
			if got := get(t, keep, "still"); !strings.HasSuffix(got, "app got still") {
				t.Errorf("the other tunnel answered %q", got)
			}
			// Another way to write the same id is the same target.
			if why := con.ask(t, "/igloos/"+strings.ToUpper(f.igloo)+"/ports/8501"); c.want == "killed" && why != "killed" {
				t.Errorf("a killed tunnel opened again: %q", why)
			}
		})
	}
}

func TestALostSignInEndsTheCommand(t *testing.T) {
	for name, set := range map[string]string{ //nolint:gosec // SQL, not credentials
		"signed out":     "UPDATE cli_tokens SET revoked_at = now()",
		"suspended":      "UPDATE users SET status = 'suspended', suspended_reason = 'manual'",
		"token too old":  "UPDATE cli_tokens SET token_expires_at = '2026-12-22 08:59Z'",
		"account erased": "DELETE FROM cli_tokens",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			c := f.connect(t)
			if why := c.ask(t, "/igloos/"+f.igloo+"/ports/8501"); why != "" {
				t.Fatal(why)
			}
			f.exec(t, set)
			if err := f.Pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			if code := c.closed(t); code != cliapi.SignInEnded {
				t.Errorf("closed with %d, want %d", code, cliapi.SignInEnded)
			}
			eventually(t, func() bool { return slices.Equal(f.heard(), []string{"open", "close signed_out"}) })
		})
	}
}

func TestAStoppingServerSaysToReconnect(t *testing.T) {
	f := newFixture(t)
	c := f.connect(t)
	_ = c.ask(t, "/igloos/"+f.igloo+"/ports/8501")
	close(f.done)
	if code := c.closed(t); code != websocket.StatusServiceRestart {
		t.Errorf("closed with %d", code)
	}
}

// A server that dies closes nothing, so the next pass of any server does.
func TestTunnelsOfADeadServerAreClosed(t *testing.T) {
	f := newFixture(t)
	f.exec(t, "INSERT INTO tunnels (user_id, igloo_id, port, opened_at, seen_at) VALUES ($1, $2, 8501, $3, $3)", f.alice, f.igloo, f.clock)
	f.advance(lostAfter + time.Second)
	if err := f.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.heard(); !slices.Equal(got, []string{"lost server_stopped"}) {
		t.Errorf("heard %q", got)
	}
}

// When nothing can be checked, open tunnels do not stay open unchecked.
func TestTunnelsCloseWhenTheChecksKeepFailing(t *testing.T) {
	f := newFixture(t)
	c := f.connect(t)
	_ = c.ask(t, "/igloos/"+f.igloo+"/ports/8501")
	if err := f.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	f.advance(lostAfter / 2)
	if err := f.Pass(gone); err == nil {
		t.Fatal("the pass did not fail")
	}
	if len(f.heard()) != 1 {
		t.Errorf("closed after one failed check: %q", f.heard())
	}
	f.advance(lostAfter)
	_ = f.Pass(gone)
	if got := f.heard(); !slices.Equal(got, []string{"open", "close unchecked"}) {
		t.Errorf("heard %q", got)
	}
}

func TestKillAndRead(t *testing.T) {
	f := newFixture(t)
	c := f.connect(t)
	_ = c.ask(t, "/igloos/"+f.igloo+"/ports/8501")
	var id pgtype.UUID
	_ = id.Scan(f.one(t, "SELECT id::text FROM tunnels"))
	open, ok, err := f.ByID(t.Context(), id)
	if err != nil || !ok || open.UserID != f.alice || open.Port != 8501 || open.SiteID != "" {
		t.Fatalf("ByID = %+v %v %v", open, ok, err)
	}
	if ok, err := f.Kill(t.Context(), id); err != nil || !ok {
		t.Fatalf("Kill = %v %v", ok, err)
	}
	if err := f.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if ok, err := f.Kill(t.Context(), id); err != nil || ok {
		t.Errorf("a second kill = %v %v", ok, err)
	}
	if why := c.ask(t, "/igloos/"+f.igloo+"/ports/8501"); why != "killed" {
		t.Errorf("the same run opened a killed tunnel again: %q", why)
	}
	if why := f.connect(t).ask(t, "/igloos/"+f.igloo+"/ports/8501"); why != "" {
		t.Errorf("a new run was refused: %q", why)
	}
	if _, ok, err := f.ByID(t.Context(), id); err != nil || ok {
		t.Errorf("a closed tunnel reads as open: %v %v", ok, err)
	}
}

// watched reports the close code its WebSocket ended with.
type watched struct {
	net.Conn
	ended chan websocket.StatusCode
}

func (w watched) Read(p []byte) (int, error) {
	n, err := w.Conn.Read(p)
	if code := websocket.CloseStatus(err); code != -1 {
		select {
		case w.ended <- code:
		default:
		}
	}
	return n, err
}

func (c *client) closed(t *testing.T) websocket.StatusCode {
	t.Helper()
	select {
	case code := <-c.ended:
		return code
	case <-time.After(10 * time.Second):
		t.Fatal("the WebSocket stayed open")
		return 0
	}
}
