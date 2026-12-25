package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/cliapi"
)

// server is Iglu as the command sees it.
type server struct {
	*httptest.Server
	mu       sync.Mutex
	access   string
	refresh  string
	renewals int
	signIns  int
	lives    time.Duration // of an access token
	version  string
	refuse   *cliapi.Refusal // of every tunnel
	status   []string        // the igloo's, one for each look
	ended    bool            // the sign-in
	scopes   string          // that the sign-in asked for
	older    bool            // than the scope mcp:work
	noMCP    *cliapi.Refusal // of the assistant's tools
	sockets  []*websocket.Conn
	asked    []string
}

const (
	iglooID = "3e0c1a52-0000-4000-8000-000000000001"
	siteID  = "5c1d0e20-0000-4000-8000-000000000001"
)

func newServer(t *testing.T) *server {
	t.Helper()
	s := &server{lives: 12 * time.Hour, status: []string{"running"}}
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /api/device/code", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("client_id") != "iglu-cli" || r.FormValue("client_version") == "0.0.1" {
			answer(w, 400, map[string]string{"error": "invalid_client", "error_description": "This iglu command is too old for this server."})
			return
		}
		if s.older && strings.Contains(r.FormValue("scope"), "mcp:work") {
			answer(w, 400, map[string]string{"error": "invalid_scope", "error_description": "There is no such scope."})
			return
		}
		s.with(func() { s.scopes = r.FormValue("scope") })
		answer(w, 200, map[string]any{"device_code": "dc", "user_code": "BCDF-GHJK", "verification_uri": s.URL + "/device", "verification_uri_complete": s.URL + "/device?code=BCDF-GHJK", "expires_in": 600, "interval": 1})
	})
	mux.HandleFunc("POST /api/device/token", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if g := r.FormValue("grant_type"); g == "refresh_token" {
			if s.ended || r.FormValue("refresh_token") != s.refresh {
				s.ended = true
				answer(w, 400, map[string]string{"error": "invalid_grant", "error_description": "This sign-in has ended."})
				return
			}
			s.renewals++
		} else {
			s.signIns++
		}
		s.access, s.refresh = fmt.Sprintf("at-%d-%d", s.signIns, s.renewals), fmt.Sprintf("rt-%d-%d", s.signIns, s.renewals)
		answer(w, 200, map[string]any{"access_token": s.access, "refresh_token": s.refresh, "token_type": "Bearer", "expires_in": int(s.lives.Seconds()), "server_version": s.version})
	})
	mux.HandleFunc("POST /api/device/revoke", func(_ http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.FormValue("token") == s.refresh {
			s.ended = true
		}
	})
	signedIn := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			ok := !s.ended && r.Header.Get("Authorization") == "Bearer "+s.access && strings.HasPrefix(r.UserAgent(), "iglu/")
			s.asked = append(s.asked, r.Method+" "+r.URL.Path)
			s.mu.Unlock()
			if !ok {
				answer(w, 401, cliapi.Refusal{Code: "unauthenticated", Message: "This sign-in has ended. Run iglu login."})
				return
			}
			h(w, r)
		}
	}
	look := func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		now := s.status[0]
		if len(s.status) > 1 {
			s.status = s.status[1:]
		}
		return now
	}
	mux.HandleFunc("GET /api/cli/igloos", signedIn(func(w http.ResponseWriter, _ *http.Request) {
		answer(w, 200, map[string]any{"local_port": 7700, "igloos": []any{map[string]any{"id": iglooID, "name": "risk", "status": look(), "status_detail": "",
			"forward": map[string]any{"allowed": true, "reason": "", "ports": []string{"3000-9000"}},
			"sites":   []any{map[string]any{"id": siteID, "name": "myriskapp", "address": "https://myriskapp.apps.firm.example/", "type": "live_port", "port": 8501, "exposure": "private", "state": "live"}}}}})
	}))
	mux.HandleFunc("POST /api/igloos/"+iglooID+"/start", signedIn(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Idempotency-Key") == "" {
			answer(w, 400, cliapi.Refusal{Code: "bad_request", Message: "no key"})
			return
		}
		answer(w, 202, map[string]any{"id": iglooID, "name": "risk", "status": look()})
	}))
	mux.HandleFunc("GET /api/mcp", signedIn(func(w http.ResponseWriter, _ *http.Request) {
		if s.noMCP != nil {
			answer(w, 403, s.noMCP)
			return
		}
		named := map[string]any{"type": "object", "properties": map[string]any{"igloo": map[string]any{"type": "string"}}, "required": []string{"igloo"}}
		answer(w, 200, map[string]any{"instructions": "Names are data.", "tools": []any{
			map[string]any{"name": "list_igloos", "title": "List igloos", "description": "Their igloos.", "input_schema": map[string]any{"type": "object"}, "action": false, "destructive": false},
			map[string]any{"name": "stop_igloo", "title": "Stop an igloo", "description": "Stops one.", "input_schema": named, "action": true, "destructive": true},
		}})
	}))
	mux.HandleFunc("POST /api/mcp/tools/{tool}", signedIn(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Arguments map[string]string `json:"arguments"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Header.Get("Content-Type") != "application/json" {
			answer(w, 400, cliapi.Refusal{Code: "bad_request", Message: "no arguments"})
			return
		}
		if body.Arguments["igloo"] == "other" {
			answer(w, 404, cliapi.Refusal{Code: "not_found", Message: "You have no igloo named other."})
			return
		}
		answer(w, 200, map[string]any{"result": map[string]any{"ran": r.PathValue("tool"), "igloo": body.Arguments["igloo"]}})
	}))
	mux.HandleFunc("GET "+cliapi.TunnelPath, signedIn(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		s.mu.Lock()
		s.sockets = append(s.sockets, c)
		s.mu.Unlock()
		in := http.NewServeMux()
		for _, path := range []string{portPath(iglooID, 8501), sitePath(siteID)} {
			in.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
				s.mu.Lock()
				no := s.refuse
				s.mu.Unlock()
				if no != nil {
					answer(w, 403, no)
					return
				}
				if r.Method == http.MethodPut {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				agentapi.ServeStream(w, r, agentapi.Pipe(http.HandlerFunc(webApp)))
			})
		}
		cliapi.ServeTunnel(r.Context(), websocket.NetConn(r.Context(), c, websocket.MessageBinary), in)
	}))
	s.Server = httptest.NewServer(mux)
	t.Cleanup(func() {
		s.CloseClientConnections()
		s.Close()
	})
	return s
}

// webApp is what runs in the igloo: it says how it was reached, and echoes on
// a WebSocket.
func webApp(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Upgrade") != "websocket" {
		_, _ = fmt.Fprintf(w, "%s %s%s", r.Method, r.Host, r.URL) //nolint:gosec // G705: read by this test alone
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	kind, b, err := c.Read(r.Context())
	if err == nil {
		_ = c.Write(r.Context(), kind, bytes.ToUpper(b))
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
}

func (s *server) with(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// safe is a buffer that a running command writes while the test reads.
type safe struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safe) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *safe) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type rig struct {
	*app
	out, err *safe
	opened   []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{out: &safe{}, err: &safe{}}
	r.app = &app{out: r.out, err: r.err, dir: filepath.Join(t.TempDir(), "iglu"), version: "1.2.0", browse: func(a string) error {
		r.opened = append(r.opened, a)
		return nil
	}}
	return r
}

// do runs one command to its end.
func (r *rig) do(t *testing.T, args ...string) (code int, out, errs string) {
	t.Helper()
	r.out.b.Reset()
	r.err.b.Reset()
	code = r.run(t.Context(), args)
	return code, r.out.String(), r.err.String()
}

func (r *rig) must(t *testing.T, args ...string) string {
	t.Helper()
	code, out, errs := r.do(t, args...)
	if code != 0 {
		t.Fatalf("iglu %s = %d: %s%s", strings.Join(args, " "), code, out, errs)
	}
	return out
}

func signedIn(t *testing.T) (*server, *rig) {
	t.Helper()
	s, r := newServer(t), newRig(t)
	r.must(t, "login", s.URL)
	return s, r
}

func TestLoginListAndLogout(t *testing.T) {
	s, r := newServer(t), newRig(t)
	if code, _, errs := r.do(t, "ls"); code != 1 || !strings.Contains(errs, "Run iglu login") {
		t.Errorf("ls before signing in = %d %q", code, errs)
	}
	if code, _, _ := r.do(t, "login"); code != 2 {
		t.Errorf("login without an address = %d", code)
	}
	s.version = "v1.3.1"
	out := r.must(t, "login", s.URL)
	if !strings.Contains(out, "BCDF-GHJK") || !strings.Contains(out, s.URL+"/device ") || !slices.Equal(r.opened, []string{s.URL + "/device?code=BCDF-GHJK"}) {
		t.Errorf("login said %q and opened %q", out, r.opened)
	}
	if errs := r.err.String(); strings.Count(errs, "older than your Iglu server") != 1 || !strings.Contains(errs, cliapi.DownloadURL) {
		t.Errorf("one minor version behind: %q", errs)
	}
	if info, err := os.Stat(r.file()); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the sign-in's file: %v %v", info, err)
	}
	if left, _ := filepath.Glob(filepath.Join(r.dir, "sign-in-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	if out := r.must(t, "ls"); !strings.Contains(out, "risk  running  myriskapp") {
		t.Errorf("ls = %q", out)
	}
	if out := r.must(t, "sites"); !strings.Contains(out, "https://myriskapp.apps.firm.example/") || !strings.Contains(out, "http://myriskapp.localhost:7700") {
		t.Errorf("sites = %q", out)
	}
	if out := r.must(t, "status", "RISK"); !strings.Contains(out, "ports 3000-9000") {
		t.Errorf("status = %q", out)
	}
	if out := r.must(t, "hosts"); !strings.HasSuffix(out, "\n127.0.0.1 myriskapp.localhost\n") {
		t.Errorf("hosts = %q", out)
	}
	r.must(t, "open", "myriskapp")
	if last := r.opened[len(r.opened)-1]; last != "https://myriskapp.apps.firm.example/" {
		t.Errorf("opened %q", last)
	}
	if code, _, errs := r.do(t, "status", "nope"); code != 1 || !strings.Contains(errs, "Yours are risk") {
		t.Errorf("status of no igloo = %d %q", code, errs)
	}
	r.must(t, "logout")
	if b, _ := os.ReadFile(r.file()); !s.ended || strings.Contains(string(b), "token") || !strings.Contains(string(b), s.URL) {
		t.Errorf("after signing out: ended %v, file %s", s.ended, b)
	}
	s.with(func() { s.ended = false })
	r.must(t, "login") // the address is remembered
}

func TestLoginRefusals(t *testing.T) {
	r := newRig(t)
	for address, want := range map[string]string{
		"http://iglu.firm.example":  "unencrypted",
		"ftp://iglu.firm.example":   "not an address",
		"https://":                  "not an address",
		"http://127.0.0.1:1":        "unable to reach http://127.0.0.1:1",
		"http://localhost.evil.com": "unencrypted",
	} {
		if code, _, errs := r.do(t, "login", address); code != 1 || !strings.Contains(errs, want) {
			t.Errorf("login %s = %d %q, want %q", address, code, errs, want)
		}
	}
	s := newServer(t)
	r.version = "0.0.1"
	if code, _, errs := r.do(t, "login", s.URL); code != 1 || !strings.Contains(errs, "too old for this server") {
		t.Errorf("a command that is too old = %d %q", code, errs)
	}
	if _, err := os.Stat(r.file()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a failed sign-in left a file: %v", err)
	}
}

// Several commands share one refresh token, which works once: only one of
// them may use it.
func TestCommandsRenewTheSignInOnce(t *testing.T) {
	s, r := signedIn(t)
	old, _ := r.load()
	old.Expires = time.Now()
	if err := r.locked(func(_ signIn, save func(signIn) error) error { return save(old) }); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			c, err := r.client()
			if err == nil {
				_, err = c.account(t.Context())
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if s.renewals != 1 {
		t.Errorf("renewed %d times", s.renewals)
	}
}

func TestStartWaits(t *testing.T) {
	startEvery = time.Millisecond
	s, r := signedIn(t)
	if out := r.must(t, "start", "risk"); !strings.Contains(out, "risk is running.") || slices.Contains(s.asked, "POST /api/igloos/"+iglooID+"/start") {
		t.Errorf("starting a running igloo: %q %v", out, s.asked)
	}
	s.status = []string{"stopped", "queued", "starting", "starting", "running"}
	if out := r.must(t, "start", "risk"); out != "risk is queued…\nrisk is starting…\nrisk is running.\n" {
		t.Errorf("start said %q", out)
	}
	s.status = []string{"stopped", "starting", "error"}
	if code, _, errs := r.do(t, "start", "risk"); code != 1 || !strings.Contains(errs, "did not start") {
		t.Errorf("a failed start = %d %q", code, errs)
	}
}

// background runs a command that goes on, and returns what waits for text in
// its output and what stops it.
func (r *rig) background(t *testing.T, args ...string) (await func(text string) string, stop func() int) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan int, 1)
	go func() { done <- r.run(ctx, args) }()
	await = func(text string) string {
		t.Helper()
		for range 1000 {
			if all := r.out.String() + r.err.String(); strings.Contains(all, text) {
				return all
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("never said %q: %s%s", text, r.out, r.err)
		return ""
	}
	stop = func() int {
		t.Helper()
		cancel()
		select {
		case code := <-done:
			return code
		case <-time.After(10 * time.Second):
			t.Fatal("it did not stop")
			return 0
		}
	}
	return await, stop
}

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

func body(t *testing.T, req *http.Request) (int, string) {
	t.Helper()
	resp, err := (&http.Transport{DisableKeepAlives: true}).RoundTrip(req)
	if err != nil {
		return 0, err.Error()
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func get(t *testing.T, address string) (int, string) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, address, http.NoBody)
	return body(t, req)
}

func TestForward(t *testing.T) {
	s, r := signedIn(t)
	port := freePort(t)
	await, stop := r.background(t, "forward", "risk", "8501:"+port)
	await("http://localhost:" + port + " is port 8501 in risk")
	if code, got := get(t, "http://127.0.0.1:"+port+"/a?b=1"); code != 200 || got != "GET 127.0.0.1:"+port+"/a?b=1" {
		t.Fatalf("got %d %q", code, got)
	}
	// Another port in use is said plainly.
	if code, _, errs := newRigLike(r).do(t, "forward", "risk", "8501:"+port); code != 1 || !strings.Contains(errs, "port "+port+" on this computer cannot be used") {
		t.Errorf("a taken port = %d %q", code, errs)
	}
	// Iglu restarts: the same command goes on, with a renewed sign-in when
	// Iglu says that the old one ended.
	s.with(func() { s.access = "gone" })
	_ = s.sockets[0].Close(cliapi.SignInEnded, "")
	await("Connected to Iglu again")
	if code, got := get(t, "http://127.0.0.1:"+port+"/"); code != 200 {
		t.Fatalf("after connecting again: %d %q", code, got)
	}
	if s.renewals != 1 {
		t.Errorf("renewed %d times", s.renewals)
	}
	// A refusal that may pass is told and the command goes on.
	s.with(func() { s.refuse = &cliapi.Refusal{Code: "not_running", Message: "risk is not running."} })
	if code, _ := get(t, "http://127.0.0.1:"+port+"/"); code != 0 {
		t.Errorf("a refused connection answered %d", code)
	}
	await("risk is not running.")
	s.with(func() { s.refuse = nil })
	if code, _ := get(t, "http://127.0.0.1:"+port+"/"); code != 200 {
		t.Errorf("after the refusal: %d", code)
	}
	if code := stop(); code != 0 {
		t.Errorf("Ctrl+C = %d %s", code, r.err)
	}
}

// newRigLike is a second terminal of the same person.
func newRigLike(r *rig) *rig {
	n := &rig{out: &safe{}, err: &safe{}}
	n.app = &app{out: n.out, err: n.err, dir: r.dir, version: r.version, browse: r.browse}
	return n
}

func TestForwardEndsWhenItCannotGoOn(t *testing.T) {
	s, r := signedIn(t)
	port := freePort(t)
	for _, args := range [][]string{{"forward"}, {"forward", "risk", "http"}, {"forward", "risk", "0"}, {"forward", "risk", "1:70000"}} {
		if code, _, _ := r.do(t, args...); code != 2 {
			t.Errorf("%v = %d", args, code)
		}
	}
	s.with(func() {
		s.refuse = &cliapi.Refusal{Code: "port_not_allowed", Message: "Port 8501 is not one your policies allow."}
	})
	if code, out, errs := r.do(t, "forward", "risk", "8501:"+port); code != 1 || out != "" || !strings.Contains(errs, "not one your policies allow") {
		t.Errorf("a refused port = %d %q %q", code, out, errs)
	}
	s.with(func() { s.refuse = nil })
	await, stop := r.background(t, "forward", "risk", "8501:"+port)
	for range 200 {
		if code, _ := get(t, "http://127.0.0.1:"+port+"/"); code == 200 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.with(func() { s.refuse = &cliapi.Refusal{Code: "killed", Message: "Iglu closed this tunnel."} })
	_, _ = get(t, "http://127.0.0.1:"+port+"/")
	await("iglu: Iglu closed this tunnel.")
	if code := stop(); code != 1 {
		t.Errorf("a killed tunnel = %d", code)
	}
	// Signed out on the Profile page while it runs.
	s.with(func() { s.refuse = nil })
	r.out.b.Reset()
	await, stop = r.background(t, "forward", "risk", "8501:"+port)
	await("is port 8501 in risk")
	s.with(func() { s.ended = true })
	_ = s.sockets[len(s.sockets)-1].Close(cliapi.SignInEnded, "")
	await("sign-in has ended. Run iglu login")
	if code := stop(); code != 1 {
		t.Errorf("a lost sign-in = %d", code)
	}
}

func TestUpRoutesByName(t *testing.T) {
	_, r := signedIn(t)
	port := freePort(t)
	await, stop := r.background(t, "up", "--port", port)
	await("http://myriskapp.localhost:" + port + "  live")
	await("Ctrl+C")
	self := "myriskapp.localhost:" + port
	for _, c := range []struct {
		name, host string
		method     string
		header     map[string]string
		want       int
	}{
		{"the site", self, "GET", nil, 200},
		{"in capitals", "MyRiskApp.LOCALHOST:" + port, "GET", nil, 200},
		{"its own page", self, "POST", map[string]string{"Origin": "http://" + self, "Sec-Fetch-Site": "same-origin"}, 200},
		{"an address typed", self, "GET", map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, 200},
		{"a link elsewhere", self, "GET", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, 200},
		{"no such site", "nope.localhost:" + port, "GET", nil, 404},
		{"no name", "localhost:" + port, "GET", nil, 421},
		{"the address", "127.0.0.1:" + port, "GET", nil, 421},
		{"a name that points here", "myriskapp.evil.example:" + port, "GET", nil, 421},
		{"another website reads", self, "GET", map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "cors"}, 403},
		{"another website, an old browser", self, "GET", map[string]string{"Origin": "https://evil.example"}, 403},
		{"another website posts a form", self, "POST", map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "document"}, 403},
		{"in another website's frame", self, "GET", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "navigate", "Sec-Fetch-Dest": "iframe"}, 403},
		{"another website's script tag", self, "GET", map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Mode": "no-cors", "Sec-Fetch-Dest": "script"}, 403},
	} {
		req, _ := http.NewRequestWithContext(t.Context(), c.method, "http://127.0.0.1:"+port+"/x?y=1", http.NoBody)
		req.Host = c.host
		for k, v := range c.header {
			req.Header.Set(k, v)
		}
		code, got := body(t, req)
		if code != c.want || code == 200 && got != c.method+" "+c.host+"/x?y=1" {
			t.Errorf("%s: %d %q, want %d", c.name, code, got, c.want)
		}
	}
	// WebSockets pass too, for the site's own pages alone.
	for origin, ok := range map[string]bool{"http://" + self: true, "https://evil.example": false} {
		c, _, err := websocket.Dial(t.Context(), "ws://127.0.0.1:"+port+"/ws", &websocket.DialOptions{Host: self, HTTPHeader: http.Header{"Origin": {origin}}}) //nolint:bodyclose // the library's answer has no body to close
		if (err == nil) != ok {
			t.Errorf("a WebSocket from %s: %v", origin, err)
		}
		if err != nil {
			continue
		}
		_ = c.Write(t.Context(), websocket.MessageText, []byte("hello"))
		if _, b, err := c.Read(t.Context()); string(b) != "HELLO" {
			t.Errorf("the WebSocket answered %q, %v", b, err)
		}
		_ = c.CloseNow()
	}
	if code := stop(); code != 0 {
		t.Errorf("Ctrl+C = %d %s", code, r.err)
	}
}

func TestHelpAndUnknownCommands(t *testing.T) {
	r := newRig(t)
	if out := r.must(t, "--version"); out != "iglu 1.2.0\n" {
		t.Errorf("version = %q", out)
	}
	help := r.must(t, "help")
	lines := bufio.NewScanner(strings.NewReader(help))
	for lines.Scan() {
		if n := len([]rune(lines.Text())); n > 110 {
			t.Errorf("a line of help is %d characters: %s", n, lines.Text())
		}
	}
	if code, _, errs := r.do(t, "frobnicate"); code != 2 || !strings.Contains(errs, "Usage: iglu") {
		t.Errorf("an unknown command = %d %q", code, errs)
	}
	if code, _, errs := r.do(t); code != 2 || errs != usage {
		t.Errorf("no command = %d %q", code, errs)
	}
}
