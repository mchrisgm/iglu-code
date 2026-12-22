package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/coder/websocket"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/cliapi"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
)

func TestTunnelsOpenWithACLITokenAndAdminsKillThem(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // an admin
	alice, bob := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "bob")
	igloo := hostingIgloo(t, s, pool)
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET status = 'running', ip = '10.0.0.9', settings_json = settings_json || '{"features.file_download": "on"}' WHERE id = $1`, igloo); err != nil {
		t.Fatal(err)
	}
	s.tunnels = tunnel.New(pool)
	s.tunnels.Hosting = s.hosting
	s.tunnels.Dial = func(context.Context, store.Igloo, int) (agentapi.Stream, error) {
		return agentapi.Pipe(http.NotFoundHandler()), nil
	}
	before := s.hosting.Entitlements
	s.hosting.Entitlements = func(ctx context.Context, user string) (map[string]json.RawMessage, error) {
		held, err := before(ctx, user)
		held["hosting.local_forward"] = json.RawMessage("true")
		return held, err
	}
	srv := httptest.NewServer(s)
	defer srv.Close()
	dial := func(h http.Header) (*websocket.Conn, int) {
		conn, resp, err := websocket.Dial(t.Context(), srv.URL+cliapi.TunnelPath, &websocket.DialOptions{HTTPHeader: h}) //nolint:bodyclose // the library's answer has no body to close
		if resp == nil {
			t.Fatal(err)
		}
		return conn, resp.StatusCode
	}
	for name, h := range map[string]http.Header{
		"a browser's session":       {"Cookie": {alice.String()}, "Origin": {srv.URL}},
		"a token that only lists":   {"Authorization": {"Bearer " + cliSignIn(t, s, alice, "igloos:read").Access}},
		"a token from another site": {"Authorization": {"Bearer " + cliSignIn(t, s, alice, "").Access}, "Origin": {"https://evil.example"}},
	} {
		if _, code := dial(h); code != http.StatusForbidden {
			t.Errorf("%s opened a tunnel: %d", name, code)
		}
	}
	if _, code := dial(nil); code != http.StatusUnauthorized {
		t.Errorf("nobody opened a tunnel: %d", code)
	}

	conn, code := dial(http.Header{"Authorization": {"Bearer " + cliSignIn(t, s, alice, "").Access}})
	if conn == nil {
		t.Fatalf("the command's tunnel was refused: %d", code)
	}
	h2, err := cliapi.OpenTunnel(t.Context(), websocket.NetConn(t.Context(), conn, websocket.MessageBinary))
	if err != nil {
		t.Fatal(err)
	}
	ask := func() int {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPut, "http://iglu/igloos/"+igloo+"/ports/8501", http.NoBody)
		resp, err := h2.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if code := ask(); code != http.StatusNoContent {
		t.Fatalf("port 8501 = %d", code)
	}
	var id string
	if err := pool.QueryRow(t.Context(), "SELECT id::text FROM tunnels").Scan(&id); err != nil {
		t.Fatal(err)
	}
	kill := "/api/igloos/" + igloo + "/tunnels/" + id
	for _, c := range []struct {
		name string
		who  *http.Cookie
		to   string
		want int
	}{
		{"someone else", bob, kill, http.StatusNotFound},
		{"a tunnel of another igloo", carol, "/api/igloos/" + igloo + "/tunnels/" + igloo, http.StatusNotFound},
		{"an administrator", carol, kill, http.StatusNoContent},
	} {
		if rec := call(s, http.MethodDelete, c.to, c.who); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	if err := s.tunnels.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if code := ask(); code != http.StatusForbidden {
		t.Errorf("a killed tunnel opened again: %d", code)
	}
	if rec := call(s, http.MethodDelete, kill, alice); rec.Code != http.StatusNotFound {
		t.Errorf("kill a closed tunnel = %d", rec.Code)
	}
	got := events(t, pool)
	aliceID, carolID := userID(t, pool, "Alice Adams"), userID(t, pool, "Carol Clark")
	for _, want := range []string{"tunnel.open success " + aliceID, "tunnel.kill success " + carolID, "tunnel.close success " + aliceID} {
		if !slices.ContainsFunc(got, func(e string) bool { return strings.HasPrefix(e, want) }) {
			t.Errorf("no audit event %q in\n%s", want, strings.Join(got, "\n"))
		}
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
}
