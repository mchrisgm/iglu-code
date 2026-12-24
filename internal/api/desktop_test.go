package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/mchrisgm/iglu-code/internal/commandaudit"
	"github.com/mchrisgm/iglu-code/internal/desktop"
	"github.com/mchrisgm/iglu-code/internal/guac"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/tunnel"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// recordedDesktop answers for the igloos: a password, and that all is recorded.
type recordedDesktop struct{}

func (recordedDesktop) DesktopSignIn(context.Context, store.Igloo) (igloos.SignIn, error) {
	return igloos.SignIn{Password: "aA1-made-up", CertSHA256: strings.Repeat("ab", 32)}, nil
}
func (recordedDesktop) RenewDesktop(context.Context, store.Igloo) error             { return nil }
func (recordedDesktop) SessionRecording(context.Context, store.Igloo) (bool, error) { return true, nil }

// Spec §34: the desktop tunnel requires ownership. §12.18: its recording is for
// command auditors, who say why.
func TestADesktopOpensForItsOwnerAndPlaysForAnAuditor(t *testing.T) {
	s, pool := authServer(t)
	carol, gina := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "gina") // an admin and a command auditor
	alice, bob := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "bob")
	igloo := hostingIgloo(t, s, pool)
	if _, err := pool.Exec(t.Context(), `UPDATE igloos SET status = 'running', ip = '10.0.0.9', workspace_kind = 'vm_windows' WHERE id = $1`, igloo); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = (&guac.Fake{Every: 10 * time.Millisecond}).Serve(ctx, ln) }()
	folder, stopping := t.TempDir(), make(chan struct{})
	s.liveDone = stopping
	s.commands = commandaudit.New(pool, s.audit, func() ([]string, error) { return nil, nil })
	s.tunnels, s.desktops = tunnel.New(pool), desktop.New(pool)
	s.desktops.Igloos, s.desktops.Tunnels, s.desktops.Log = recordedDesktop{}, s.tunnels, s.audit.Write
	s.desktops.May = func(_ context.Context, session identity.Session, ig store.Igloo) (workspace.Visitor, bool, error) {
		return workspace.Visitor{Role: workspace.Owner, Runs: true}, session.UserID == ig.OwnerID.String(), nil
	}
	s.desktops.Session, s.desktops.Used = s.identity.SessionByKey, s.identity.Used
	s.desktops.Settings = func() (string, string, error) { return ln.Addr().String(), folder, nil }
	srv := httptest.NewServer(s)
	defer srv.Close()
	dial := func(who *http.Cookie, origin string) (*websocket.Conn, int) {
		h := http.Header{"Origin": {origin}}
		if who != nil {
			h.Set("Cookie", who.String())
		}
		conn, resp, err := websocket.Dial(t.Context(), srv.URL+"/api/desktop/"+igloo+"?width=1280&height=800&dpi=96&timezone=Europe/London", &websocket.DialOptions{HTTPHeader: h, Subprotocols: []string{"guacamole"}}) //nolint:bodyclose // the library's answer has no body to close
		if resp == nil {
			t.Fatal(err)
		}
		return conn, resp.StatusCode
	}
	for _, c := range []struct {
		name, origin string
		who          *http.Cookie
		want         int
	}{
		{"nobody", srv.URL, nil, http.StatusUnauthorized}, {"another site's page", "https://evil.example", alice, http.StatusForbidden},
		{"someone else", srv.URL, bob, http.StatusNotFound}, {"an administrator", srv.URL, carol, http.StatusNotFound},
	} {
		if _, code := dial(c.who, c.origin); code != c.want {
			t.Errorf("%s: %d, want %d", c.name, code, c.want)
		}
	}
	// A page whose socket did not open asks again without one, and hears why.
	for want, who := range map[int]*http.Cookie{http.StatusNotFound: bob, http.StatusForbidden: alice} {
		if rec := call(s, http.MethodGet, "/api/desktop/"+igloo, who); rec.Code != want {
			t.Errorf("without a socket = %d, want %d", rec.Code, want)
		}
	}
	// reads returns the first instruction with an opcode.
	reads := func(conn *websocket.Conn, opcode string) []string {
		for {
			kind, b, err := conn.Read(t.Context())
			if err != nil || kind != websocket.MessageText {
				t.Fatalf("waiting for %s: %v", opcode, err)
			}
			in, err := guac.Split(b)
			if err != nil {
				t.Fatal(err)
			}
			for _, i := range in {
				if i.Opcode == opcode {
					args, _ := guac.Args(i.Raw)
					return args
				}
			}
		}
	}
	open := func() *websocket.Conn {
		conn, code := dial(alice, srv.URL)
		if conn == nil {
			t.Fatalf("her own desktop is refused: %d", code)
		}
		conn.SetReadLimit(1 << 20)
		if conn.Subprotocol() != "guacamole" {
			t.Errorf("subprotocol %q", conn.Subprotocol())
		}
		reads(conn, "cfill")
		reads(conn, "sync")
		return conn
	}

	// An administrator ends it from the console.
	conn := open()
	var id string
	if err := pool.QueryRow(t.Context(), "SELECT id::text FROM tunnels WHERE closed_at IS NULL").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodDelete, "/api/igloos/"+igloo+"/tunnels/"+id, carol); rec.Code != http.StatusNoContent {
		t.Fatalf("kill = %d %s", rec.Code, rec.Body)
	}
	if err := s.tunnels.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := reads(conn, guac.Notice); !slices.Equal(got[:2], []string{"ended", "killed"}) {
		t.Errorf("the page hears %q", got)
	}
	_ = conn.CloseNow()

	// A server that stops says so.
	conn = open()
	close(stopping)
	if got := reads(conn, guac.Notice); !slices.Equal(got[:2], []string{"ended", "stopping"}) {
		t.Errorf("the page hears %q", got)
	}
	_ = conn.CloseNow()
	for late := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var n int
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM desktop_sessions WHERE ended_at IS NOT NULL").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 2 {
			break
		}
		if time.Now().After(late) {
			t.Fatalf("%d recordings ended", n)
		}
	}

	const why = "Fall 42: ungewöhnlicher Datenverkehr"
	read := func(who *http.Cookie, path, reason string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/admin/command-audit/desktops"+path, nil)
		req.Host = "iglu.firm.example"
		if reason != "" {
			req.Header.Set("Iglu-Read-Reason", url.PathEscape(reason))
		}
		req.AddCookie(who)
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec
	}
	const since = "?from=2020-01-01T00:00:00Z&igloo="
	for _, c := range []struct {
		name         string
		who          *http.Cookie
		path, reason string
		want         int
	}{
		{"an admin lists", carol, since + igloo, why, http.StatusForbidden}, {"the owner lists", alice, since + igloo, why, http.StatusForbidden},
		{"an admin plays", carol, "/" + id, why, http.StatusForbidden}, {"no reason", gina, "/" + id, "", http.StatusBadRequest},
		{"a short reason", gina, "/" + id, "because", http.StatusUnprocessableEntity}, {"no such recording", gina, "/" + igloo, why, http.StatusNotFound},
		{"nobody's", gina, "?from=2020-01-01T00:00:00Z", why, http.StatusUnprocessableEntity},
	} {
		if rec := read(c.who, c.path, c.reason); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	var page struct {
		Recordings []DesktopRecording `json:"recordings"`
		Next       string             `json:"next_before"`
	}
	rec := read(gina, since+igloo+"&limit=1", why)
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Recordings) != 1 || page.Recordings[0].OwnerName != "Alice Adams" || page.Recordings[0].EndedAt == nil || page.Next == "" {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	if rec := read(gina, "/"+id, why); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "4.sync,") || rec.Header().Get("Content-Type") != "application/octet-stream" || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Errorf("play = %d %v", rec.Code, rec.Header())
	}
	if rec := call(s, http.MethodGet, "/api/admin/command-audit/igloos?user="+userID(t, pool, "Alice Adams"), gina); !strings.Contains(rec.Body.String(), igloo) {
		t.Errorf("the igloo is not among those to choose from: %s", rec.Body)
	}
	got := events(t, pool)
	aliceID, carolID, ginaID := userID(t, pool, "Alice Adams"), userID(t, pool, "Carol Clark"), userID(t, pool, "Gina Gray")
	for _, want := range []string{"desktop_session.open success " + aliceID, "desktop_session.kill success " + carolID, "desktop_session.close success " + aliceID,
		"session_recording.list success " + ginaID, "session_recording.read success " + ginaID} {
		if !slices.ContainsFunc(got, func(e string) bool { return strings.HasPrefix(e, want) }) {
			t.Errorf("no audit event %q in\n%s", want, strings.Join(got, "\n"))
		}
	}
	if strings.Contains(strings.Join(got, "\n"), "aA1-made-up") {
		t.Error("the audit log has the password")
	}

	// One Windows igloo, and no licence in Settings.
	if got := warningCodes(t, s, carol); !slices.Contains(got, "windows_licences") {
		t.Errorf("warnings %q", got)
	}
	if err := s.settings.Set(t.Context(), "windows.licences", json.RawMessage("1")); err != nil {
		t.Fatal(err)
	}
	if got := warningCodes(t, s, carol); slices.Contains(got, "windows_licences") {
		t.Errorf("warnings with enough licences %q", got)
	}
}
