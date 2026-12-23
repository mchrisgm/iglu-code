package workspace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// wsFrame is one client-to-server WebSocket frame: masked, as browsers send.
func wsFrame(opcode byte, payload int) []byte {
	b := []byte{0x80 | opcode}
	switch {
	case payload < 126:
		b = append(b, 0x80|byte(payload)) //nolint:gosec // G115: payload < 126 here
	case payload < 1<<16:
		b = append(b, 0x80|126, byte(payload>>8), byte(payload)) //nolint:gosec // G115: payload < 65536 here
	default:
		b = append(b, 0x80|127)
		b = binary.BigEndian.AppendUint64(b, uint64(payload))
	}
	b = append(b, 1, 2, 3, 4)
	return append(b, make([]byte, payload)...)
}

func TestOnlyDataFramesBeyondHeartbeatsCountAsActivity(t *testing.T) {
	for _, c := range []struct {
		name   string
		stream []byte
		want   bool
	}{
		{"a keystroke", wsFrame(2, 80), true},
		{"text", wsFrame(1, 40), true},
		{"a ping", wsFrame(9, 4), false},
		{"a pong", wsFrame(10, 4), false},
		{"an app keep-alive", wsFrame(2, 13), false},
		{"a close", wsFrame(8, 2), false},
		{"pings, then a large message", append(append(wsFrame(9, 0), wsFrame(2, 13)...), wsFrame(2, 70000)...), true},
		{"a message of 300 bytes", wsFrame(2, 300), true},
	} {
		var whole, bytewise frames
		got := whole.feed(c.stream)
		one := false
		for _, b := range c.stream {
			one = bytewise.feed([]byte{b}) || one
		}
		if got != c.want || one != c.want {
			t.Errorf("%s: whole %v, byte by byte %v, want %v", c.name, got, one, c.want)
		}
	}
}

// enter signs session into its igloo's workspace and returns the cookie.
func (f *fixture) enter(t *testing.T, s identity.Session, id string) *http.Cookie {
	t.Helper()
	link, err := f.Open(context.Background(), s, id, browser, "")
	if err != nil {
		t.Fatal(err)
	}
	rec := f.do("GET", link, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("exchange = %d", rec.Code)
	}
	return rec.Result().Cookies()[0]
}

func (f *fixture) lastActive(t *testing.T, id string) time.Time {
	t.Helper()
	var at time.Time
	if err := f.pool.QueryRow(context.Background(), `SELECT last_active_at FROM igloos WHERE id = $1`, id).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at.UTC()
}

func TestRequestsMarkTheIglooActiveAtMostOnceAMinute(t *testing.T) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	ada, id, short := f.person(t, "Ada")
	if _, err := f.pool.Exec(context.Background(), `UPDATE igloos SET last_active_at = $2 WHERE id = $1`, id, f.clock.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	cookie := f.enter(t, ada, id)
	host := "https://" + short + ".ws.example"
	get := func(path string) {
		if rec := f.do("GET", host+path, http.Header{"Cookie": {cookie.String()}}); rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
	}

	get("/")
	if got := f.lastActive(t, id); !got.Equal(f.clock) {
		t.Errorf("after a page: last active %v, want %v", got, f.clock)
	}
	first := f.clock
	f.clock = f.clock.Add(30 * time.Second)
	get("/static/app.js")
	if got := f.lastActive(t, id); !got.Equal(first) {
		t.Errorf("within the minute: last active %v, want %v", got, first)
	}
	f.clock = f.clock.Add(2 * time.Minute)
	get("/healthz")
	if got := f.lastActive(t, id); !got.Equal(first) {
		t.Errorf("a health check counted: %v", got)
	}
	get("/static/app.js")
	if got := f.lastActive(t, id); !got.Equal(f.clock) {
		t.Errorf("later: last active %v, want %v", got, f.clock)
	}
}

func TestPortPreviewAndFileReadsFollowTheSettings(t *testing.T) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	ada, id, short := f.person(t, "Ada")
	cookie := f.enter(t, ada, id)
	host := "https://" + short + ".ws.example"
	code := func(path string) int {
		return f.do("GET", host+path, http.Header{"Cookie": {cookie.String()}}).Code
	}
	hosting := false
	f.Hosting = func(context.Context, string) bool { return hosting }

	for _, p := range []string{"/proxy/3000/", "/absproxy/3000/x", "/proxy/8888"} {
		if got := code(p); got != http.StatusForbidden {
			t.Errorf("%s without hosting = %d", p, got)
		}
	}
	read := "/vscode-remote-resource?path=/home/dev/notes/secret.csv"
	for _, p := range []string{read, "/vscode/vscode-remote-resource?path=/home/dev/x", "/vscode-remote-resource?path=/usr/lib/code-server/../../../home/dev/x",
		"/vscode-remote-resource?path=/usr/lib/code-server/a&path=/home/dev/x"} {
		if got := code(p); got != http.StatusForbidden {
			t.Errorf("%s with downloads off = %d", p, got)
		}
	}
	if got := code("/vscode-remote-resource?path=/usr/lib/code-server/lib/vscode/extensions/theme/icon.png"); got != http.StatusOK {
		t.Errorf("a built-in extension's icon = %d", got)
	}

	hosting = true
	if _, err := f.pool.Exec(context.Background(), `UPDATE igloos SET settings_json = '{"features.file_download":"on"}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/proxy/3000/", read} {
		if got := code(p); got != http.StatusOK {
			t.Errorf("%s allowed = %d", p, got)
		}
	}
}

func TestWebSocketMessagesMarkTheIglooActiveButHeartbeatsDoNot(t *testing.T) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	ada, id, short := f.person(t, "Ada")
	before := f.clock.Add(-time.Hour)
	if _, err := f.pool.Exec(context.Background(), `UPDATE igloos SET last_active_at = $2 WHERE id = $1`, id, before); err != nil {
		t.Fatal(err)
	}
	cookie := f.enter(t, ada, id)
	f.clock = f.clock.Add(10 * time.Minute)

	// code-server stands in as anything that accepts the upgrade and reads.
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
	f.Upstream = func(ig store.Igloo, v Visitor) http.Handler { return f.proxyTo(target, ig, v) }
	front := httptest.NewServer(f.Service)
	defer front.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	host := short + ".ws.example"
	_, _ = fmt.Fprintf(conn, "GET /stable HTTP/1.1\r\nHost: %s\r\nOrigin: https://%s\r\nUser-Agent: %s\r\nCookie: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n", host, host, browser, cookie.String())
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %v %v", res, err)
	}
	_ = res.Body.Close()

	_, _ = conn.Write(append(wsFrame(9, 0), wsFrame(2, 13)...))
	time.Sleep(200 * time.Millisecond)
	if got := f.lastActive(t, id); !got.Equal(before) {
		t.Errorf("heartbeats counted: %v", got)
	}
	_, _ = conn.Write(wsFrame(2, 200))
	deadline := time.Now().Add(3 * time.Second)
	for f.lastActive(t, id).Equal(before) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := f.lastActive(t, id); !got.Equal(f.clock) {
		t.Errorf("after a message: last active %v, want %v", got, f.clock)
	}
}

// Recheck closes it at once; without one, the next check does.
func TestAnOpenWebSocketClosesWhenTheSessionEnds(t *testing.T) {
	t.Run("at the next check", func(t *testing.T) { webSocketClosesAfter(t, 50*time.Millisecond, func(*fixture) {}) })
	t.Run("when told", func(t *testing.T) { webSocketClosesAfter(t, time.Hour, func(f *fixture) { f.Recheck() }) })
}

func webSocketClosesAfter(t *testing.T, every time.Duration, tell func(*fixture)) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	f.liveRecheck = every
	ada, id, short := f.person(t, "Ada")
	cookie := f.enter(t, ada, id)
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
	f.Upstream = func(ig store.Igloo, v Visitor) http.Handler { return f.proxyTo(target, ig, v) }
	front := httptest.NewServer(f.Service)
	defer front.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	host := short + ".ws.example"
	_, _ = fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nOrigin: https://%s\r\nUser-Agent: %s\r\nCookie: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n", host, host, browser, cookie.String())
	rd := bufio.NewReader(conn)
	res, err := http.ReadResponse(rd, nil)
	if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("upgrade: %v %v", res, err)
	}
	_ = res.Body.Close()

	// Still signed in: the connection stays, and the live console sees it.
	_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, err := rd.ReadByte(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("while signed in the connection ended: %v", err)
	}
	if open := f.OpenSessions(); len(open) != 1 || open[0].IglooID != id || open[0].App != "vscode" {
		t.Errorf("open sessions = %+v, want one vscode session on %s", open, id)
	}
	// Signed out: it is closed within a re-check, and no longer listed.
	f.sessions.end(ada.Key)
	tell(f)
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := rd.ReadByte(); !errors.Is(err, io.EOF) {
		t.Errorf("after sign-out: %v, want the connection closed", err)
	}
	if open := f.OpenSessions(); len(open) != 0 {
		t.Errorf("after close, open sessions = %+v", open)
	}
}

func TestTheCookieCacheForgetsOldVisits(t *testing.T) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	ada, id, short := f.person(t, "Ada")
	cookie := f.enter(t, ada, id)
	if rec := f.do("GET", "https://"+short+".ws.example/", http.Header{"Cookie": {cookie.String()}}); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	bob, bobID, bobShort := f.person(t, "Bob")
	bobs := f.enter(t, bob, bobID)
	if rec := f.do("GET", "https://"+bobShort+".ws.example/", http.Header{"Cookie": {bobs.String()}}); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	} // and never again
	f.clock = f.clock.Add(2 * recheck)
	if rec := f.do("GET", "https://"+short+".ws.example/", http.Header{"Cookie": {cookie.String()}}); rec.Code != http.StatusOK {
		t.Fatal(rec.Code)
	}
	f.mu.Lock()
	n := len(f.known)
	f.mu.Unlock()
	if n != 1 {
		t.Errorf("%d cookies cached, want only the one in use", n)
	}
}

func TestJupyterDownloadsAreBlockedAtTheProxyUnlessAllowed(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	f.Upstream = func(store.Igloo, Visitor) http.Handler {
		return http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	}
	ada, id, short := f.person(t, "Ada")
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET apps_json = '{"apps":["jupyterlab"]}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	link, err := f.Open(ctx, ada, id, browser, "")
	if err != nil {
		t.Fatal(err)
	}
	cookie := http.Header{"Cookie": {f.do("GET", link, nil).Result().Cookies()[0].String()}}
	code := func(p string) int { return f.do("GET", "https://"+short+"--jupyter.ws.example"+p, cookie).Code }

	blocked := []string{"/files/data.csv", "/FILES/data.csv", "/lab/../files/x", "/nbconvert/html/a.ipynb?download=true",
		"/api/contents/data.csv?download=1"}
	for _, p := range blocked {
		if got := code(p); got != http.StatusForbidden {
			t.Errorf("%s with downloads off = %d", p, got)
		}
	}
	if got := code("/api/contents/a.ipynb?content=1"); got != http.StatusOK {
		t.Errorf("opening a notebook = %d", got)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET settings_json = '{"features.file_download":"on"}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	for _, p := range blocked {
		if got := code(p); got != http.StatusOK {
			t.Errorf("%s with downloads on = %d", p, got)
		}
	}
}

// With downloads on, a file an app sends the browser is still held to the
// blocked types, the size limit and the scan, and does not leave silently
// (spec §16.1).
func TestFilesLeavingThroughAnAppAreCheckedWhenDownloadsAreOn(t *testing.T) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	secret := "TOKEN = \"ghp_" + "8kQ2mZ7xV4nR1tY6uW3pL9sD5fH0jC2bA7eG\"\n"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.WriteHeader(http.StatusPartialContent)
		}
		switch path.Base(r.URL.Path) {
		case "export":
			w.Header().Set("Content-Disposition", `attachment; filename="keys.pem"`)
		case "big.csv":
			_, _ = w.Write(bytes.Repeat([]byte("a"), 2<<20))
			return
		case "conf.txt":
			_, _ = w.Write([]byte(secret))
			return
		}
		_, _ = w.Write([]byte("hello"))
	}))
	t.Cleanup(backend.Close)
	target, _ := url.Parse(backend.URL)
	checks := downloads.New(f.pool, t.TempDir(), nil)
	checks.Policy = func(context.Context, string, string) (downloads.Rules, []string, error) {
		return downloads.Rules{MaxFileMB: 1, AllowedExtensions: []string{".csv"}, BlockedExtensions: []string{".pem"}, DLPScan: "secrets"}, nil, nil
	}
	f.CheckFile = checks.CheckDirect
	var events []audit.Event
	f.Record = func(_ context.Context, e audit.Event) error {
		if e.Action == "download.direct" {
			events = append(events, e)
		}
		return nil
	}
	ig := store.Igloo{Name: "alpha", SettingsJson: []byte(`{"features.file_download":"on"}`)}
	for _, c := range []struct {
		app, path string
		code      int
		body      string
		audited   string // outcome, or empty
	}{
		{"jupyterlab", "/files/notes.md", 200, "hello", "success"},
		{"jupyterlab", "/files/conf.txt", 200, secret, "success"},
		{"jupyterlab", "/files/a/id.PEM", 403, "blocked", "denied"},
		{"jupyterlab", "/files/big.csv", 403, "larger than 1 MB", "denied"},
		{"jupyterlab", "/lab/index.html", 200, "hello", ""},
		{"rstudio", "/export", 403, "keys.pem", "denied"},
		{"vscode", "/vscode-remote-resource?path=/home/dev/work/chart.png", 200, "hello", ""},
		{"vscode", "/vscode-remote-resource?path=/home/dev/work/id.pem", 403, "blocked", "denied"},
		{"vscode", "/vscode-remote-resource?path=/usr/lib/code-server/a.png&path=/home/dev/work/id.pem", 403, "blocked", "denied"},
		{"vscode", "/vscode-remote-resource?path=/usr/lib/code-server/x.pem", 200, "hello", ""},
	} {
		events = nil
		req := httptest.NewRequest("GET", c.path, nil)
		req.Header.Set("Range", "bytes=0-1")
		rec := httptest.NewRecorder()
		f.proxyTo(target, ig, Visitor{Role: Owner, App: c.app}).ServeHTTP(rec, req)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.body) {
			t.Errorf("%s %s = %d %.200q, want %d %q", c.app, c.path, rec.Code, rec.Body, c.code, c.body)
		}
		if c.audited == "" && len(events) > 0 || c.audited != "" && (len(events) != 1 || string(events[0].Outcome) != c.audited) {
			t.Errorf("%s %s audited %+v, want %q", c.app, c.path, events, c.audited)
		}
		if strings.HasSuffix(c.path, "conf.txt") && len(events) == 1 && events[0].Details["findings"] != 1 {
			t.Errorf("a secret on its way out is not noted: %+v", events[0].Details)
		}
	}
}

func TestQuarantineOrANetworkCutClosesTheWorkspace(t *testing.T) {
	for _, halt := range []string{`status = 'quarantined'`, `network_cut_at = now()`} {
		t.Run(halt, func(t *testing.T) {
			f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
			f.liveRecheck = 50 * time.Millisecond
			ada, id, short := f.person(t, "Ada")
			cookie := f.enter(t, ada, id)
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
			f.Upstream = func(ig store.Igloo, v Visitor) http.Handler { return f.proxyTo(target, ig, v) }
			front := httptest.NewServer(f.Service)
			defer front.Close()

			conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			host := short + ".ws.example"
			_, _ = fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: %s\r\nOrigin: https://%s\r\nUser-Agent: %s\r\nCookie: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n", host, host, browser, cookie.String())
			rd := bufio.NewReader(conn)
			res, err := http.ReadResponse(rd, nil)
			if err != nil || res.StatusCode != http.StatusSwitchingProtocols {
				t.Fatalf("upgrade: %v %v", res, err)
			}
			_ = res.Body.Close()
			_ = conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
			if _, err := rd.ReadByte(); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("while running the connection ended: %v", err)
			}

			// An autosave, a clone or patching holds a running igloo in another
			// status for a while: the shell stays.
			if _, err := f.pool.Exec(context.Background(), `UPDATE igloos SET status = 'saving' WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
			_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
			if _, err := rd.ReadByte(); !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("during an autosave the connection ended: %v", err)
			}
			if _, err := f.pool.Exec(context.Background(), `UPDATE igloos SET status = 'running' WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}

			if _, err := f.pool.Exec(context.Background(), `UPDATE igloos SET `+halt+` WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			if _, err := rd.ReadByte(); !errors.Is(err, io.EOF) {
				t.Errorf("after %s: %v, want the connection closed", halt, err)
			}
			if rec := f.do("GET", "https://"+host+"/", http.Header{"Cookie": {cookie.String()}}); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("a request after %s = %d", halt, rec.Code)
			}
		})
	}
}

func TestTheSweepForgetsOldActivity(t *testing.T) {
	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	s := New(nil, nil, Config{})
	old, fresh := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, pgtype.UUID{Bytes: [16]byte{2}, Valid: true}
	s.active[old], s.active[fresh] = now.Add(-activeEvery), now.Add(-activeEvery/2)
	s.sweep(now)
	if _, ok := s.active[old]; ok || len(s.active) != 1 {
		t.Errorf("activity kept after the sweep: %v", s.active)
	}
}

// An answer still streaming is cut like a socket (spec §15.2).
func TestAQuarantineCutsAnAnswerStillStreaming(t *testing.T) {
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	f.liveRecheck = 50 * time.Millisecond
	ada, id, short := f.person(t, "Ada")
	cookie := f.enter(t, ada, id)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hello"))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer backend.Close()
	target, _ := url.Parse(backend.URL)
	f.Upstream = func(ig store.Igloo, v Visitor) http.Handler { return f.proxyTo(target, ig, v) }
	front := httptest.NewServer(f.Service)
	defer front.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, front.URL+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = short + ".ws.example"
	req.Header.Set("User-Agent", browser)
	req.AddCookie(cookie)
	res, err := front.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if _, err := io.ReadFull(res.Body, make([]byte, 5)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // re-checks pass while nothing changed
	if _, err := f.pool.Exec(ctx, `UPDATE igloos SET status = 'quarantined' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(res.Body); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("after quarantine: %v, want the answer cut off", err)
	}
}
