package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestTheLiveSnapshotShowsWhatTheRoleReaches(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: ops.live.view everywhere
	carol := signIn(t, s, "microsoft", "carol")
	alice := signIn(t, s, "microsoft", "alice")
	erin := signIn(t, s, "microsoft", "erin") // viewer: no ops.live.view
	dave := signIn(t, s, "microsoft", "dave") // no role
	signIn(t, s, "microsoft", "bob")          // CC-100
	signIn(t, s, "microsoft", "nina")         // CC-700

	if rec := call(s, http.MethodGet, "/api/admin/live/snapshot", jane); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("without Proxmox = %d, want 503", rec.Code)
	}

	fake := proxmox.NewFake(9000)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-bobs"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		err = fake.Configure(ctx, proxmox.FakeNode, 20001, url.Values{"cores": {"2"}, "memory": {"4096"}})
	}
	if err == nil {
		upid, err = fake.Start(ctx, proxmox.FakeNode, 20001)
	}
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		_, err = pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, status, node, vmid)
			SELECT id, 'bobs', 'running', $1, 20001 FROM users WHERE display_name = 'Bob Brown'
			UNION ALL SELECT id, 'ninas', 'stopped', $1, NULL FROM users WHERE display_name = 'Nina Nash'`, proxmox.FakeNode)
	}
	if err == nil { // Bob joined Rates before Quants; the older membership is his primary group.
		_, err = pool.Exec(ctx, `WITH g AS (INSERT INTO groups (name) VALUES ('Quants'), ('Rates') RETURNING id, name)
			INSERT INTO group_members (group_id, user_id, added_at)
			SELECT g.id, u.id, CASE g.name WHEN 'Rates' THEN now() - interval '1 day' ELSE now() END
			FROM g, users u WHERE u.display_name = 'Bob Brown'`)
	}
	if err != nil {
		t.Fatal(err)
	}
	s.live = live.NewSampler(live.Sources{Resources: fake.Resources, Workers: func() []live.Worker { return nil }}.WithDatabase(store.New(pool)))

	get := func(who *http.Cookie) []string {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/admin/live/snapshot", who)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d %s", rec.Code, rec.Body)
		}
		// The body is the LiveSnapshot schema, and nothing else.
		dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
		dec.DisallowUnknownFields()
		var snap LiveSnapshot
		if err := dec.Decode(&snap); err != nil {
			t.Fatalf("not a LiveSnapshot: %v\n%s", err, rec.Body)
		}
		names := []string{}
		for _, ig := range snap.Igloos {
			names = append(names, ig.Name)
			if ig.Name == "bobs" && (len(ig.Groups) != 2 || ig.Groups[0].Name != "Rates" || ig.Groups[1].Name != "Quants") {
				t.Errorf("bob's groups = %+v, want Rates then Quants", ig.Groups)
			}
			if ig.Name == "ninas" && len(ig.Groups) != 0 {
				t.Errorf("nina's groups = %+v, want none (Everyone is left out)", ig.Groups)
			}
			if ig.Name == "bobs" && (ig.Cpu == nil || ig.MemoryMax == nil || *ig.MemoryMax == 0) {
				t.Errorf("a running igloo has no usage: %+v", ig)
			}
		}
		if snap.Header.Nodes == nil || len(*snap.Header.Nodes) == 0 {
			t.Error("no nodes in the header")
		}
		return names
	}
	if got := get(jane); len(got) != 2 {
		t.Errorf("helpdesk everywhere sees %v", got)
	}
	get(jane)

	rec := send(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+roleNamed(t, s, carol, "helpdesk").Id.String()+
		`","principal_type":"user","principal_id":"`+userID(t, pool, "Alice Adams")+`","scope":{"type":"cost_centres","values":["CC-100"]}}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("giving helpdesk = %d %s", rec.Code, rec.Body)
	}
	if got := get(alice); len(got) != 1 || got[0] != "bobs" {
		t.Errorf("helpdesk for CC-100 sees %v, want only bobs", got)
	}
	for _, who := range []*http.Cookie{erin, dave} {
		if rec := call(s, http.MethodGet, "/api/admin/live/snapshot", who); rec.Code != http.StatusForbidden {
			t.Errorf("without ops.live.view = %d, want 403", rec.Code)
		}
	}

	// Opening is audited once per session, not on every poll.
	var opened int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'live.open'`).Scan(&opened); err != nil {
		t.Fatal(err)
	}
	if opened != 2 {
		t.Errorf("live.open events = %d, want 2 (jane and alice)", opened)
	}
}

func TestTheLiveSocketStreamsToWhoeverMayWatch(t *testing.T) {
	s, pool := authServer(t)
	jane := signIn(t, s, "microsoft", "jane")
	dave := signIn(t, s, "microsoft", "dave")
	s.live = live.NewSampler(live.Sources{Resources: proxmox.NewFake(9000).Resources, Workers: func() []live.Worker { return nil }}.WithDatabase(store.New(pool)))
	s.liveSeats = live.Seats{PerUser: 1}
	srv := httptest.NewServer(s)
	defer srv.Close()
	ws := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/admin/live"
	// dial answers the connection, or the status of a refusal.
	dial := func(who *http.Cookie, origin string) (*websocket.Conn, int, error) {
		h := http.Header{"Cookie": {who.Name + "=" + who.Value}}
		if origin != "" {
			h.Set("Origin", origin)
		}
		conn, resp, err := websocket.Dial(t.Context(), ws, &websocket.DialOptions{HTTPHeader: h})
		status := 0
		if resp != nil {
			status = resp.StatusCode
			if resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
		return conn, status, err
	}

	for name, origin := range map[string]string{"no Origin": "", "another site": "https://evil.example"} {
		if _, status, err := dial(jane, origin); err == nil || status != http.StatusForbidden {
			t.Errorf("%s: err %v, status %d; want 403", name, err, status)
		}
	}
	if _, status, err := dial(dave, srv.URL); err == nil || status != http.StatusForbidden {
		t.Errorf("no role: want 403, got %d", status)
	}

	conn, _, err := dial(jane, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	var first struct {
		Type string       `json:"type"`
		Data LiveSnapshot `json:"data"`
	}
	if err := wsjson.Read(t.Context(), conn, &first); err != nil || first.Type != "snapshot" || first.Data.SampledAt.IsZero() {
		t.Fatalf("first message = %+v, %v", first, err)
	}
	if _, status, err := dial(jane, srv.URL); err == nil || status != http.StatusTooManyRequests {
		t.Errorf("a second console over the limit: want 429, got %d", status)
	}

	// A topic that does not exist yet is refused on the connection, which stays open.
	if err := wsjson.Write(t.Context(), conn, map[string]any{"type": "subscribe", "topics": []string{"logs:data"}}); err != nil {
		t.Fatal(err)
	}
	var refusal struct {
		Type string `json:"type"`
		Data Error  `json:"data"`
	}
	if err := wsjson.Read(t.Context(), conn, &refusal); err != nil || refusal.Type != "error" || refusal.Data.Error != "bad_topic" {
		t.Fatalf("refusal = %+v, %v", refusal, err)
	}

	// Signing out ends the console at its next check.
	s.liveRecheck = 20 * time.Millisecond
	other, _, err := dial(signIn(t, s, "microsoft", "carol"), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.CloseNow() }()
	if err := wsjson.Read(t.Context(), other, &first); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM sessions`); err != nil {
		t.Fatal(err)
	}
	for {
		var m json.RawMessage
		if err = wsjson.Read(t.Context(), other, &m); err != nil {
			break
		}
	}
	if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
		t.Errorf("after signing out: %v, want close 1008", err)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
}

func TestTheLiveStreamIsTheFallback(t *testing.T) {
	s, pool := authServer(t)
	jane := signIn(t, s, "microsoft", "jane")
	s.live = live.NewSampler(live.Sources{Resources: proxmox.NewFake(9000).Resources, Workers: func() []live.Worker { return nil }}.WithDatabase(store.New(pool)))
	if rec := call(s, http.MethodGet, "/api/admin/live/stream?topics=igloos,alerts", jane); rec.Code != http.StatusBadRequest {
		t.Errorf("an unavailable topic = %d, want 400", rec.Code)
	}
	srv := httptest.NewServer(s)
	defer srv.Close()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/api/admin/live/stream?topics=host&hidden=true", nil)
	req.AddCookie(jane)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream = %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	lines := bufio.NewScanner(resp.Body)
	lines.Scan()
	if lines.Text() != "event: snapshot" || !lines.Scan() || !strings.HasPrefix(lines.Text(), `data: {"sampledAt":`) {
		t.Fatalf("first event = %q", lines.Text())
	}
}

func TestOwnersWatchOnlyTheirOwnIgloos(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "nina")
	if _, err := pool.Exec(t.Context(), `INSERT INTO igloos (owner_id, name, status, node, ip)
		SELECT id, 'bobs', 'running', $1, '10.77.0.5'::inet FROM users WHERE display_name = 'Bob Brown'
		UNION ALL SELECT id, 'ninas', 'running', $1, '10.77.0.6'::inet FROM users WHERE display_name = 'Nina Nash'`, proxmox.FakeNode); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s)
	defer srv.Close()
	ws := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/live"
	dial := func(origin string) (*websocket.Conn, int, error) {
		h := http.Header{"Cookie": {bob.Name + "=" + bob.Value}}
		if origin != "" {
			h.Set("Origin", origin)
		}
		conn, resp, err := websocket.Dial(t.Context(), ws, &websocket.DialOptions{HTTPHeader: h})
		status := 0
		if resp != nil {
			status = resp.StatusCode
			if resp.Body != nil {
				_ = resp.Body.Close()
			}
		}
		return conn, status, err
	}
	if _, status, err := dial(srv.URL); err == nil || status != http.StatusServiceUnavailable {
		t.Errorf("without Proxmox: want 503, got %d", status)
	}
	s.live = live.NewSampler(live.Sources{Resources: proxmox.NewFake(9000).Resources, Workers: func() []live.Worker { return nil }}.WithDatabase(store.New(pool)))
	if _, status, err := dial("https://evil.example"); err == nil || status != http.StatusForbidden {
		t.Errorf("another site: want 403, got %d", status)
	}

	conn, _, err := dial(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	var first struct {
		Type string       `json:"type"`
		Data LiveSnapshot `json:"data"`
	}
	if err := wsjson.Read(t.Context(), conn, &first); err != nil || first.Type != "snapshot" {
		t.Fatalf("first message = %+v, %v", first, err)
	}
	if got := first.Data.Igloos; len(got) != 1 || got[0].Name != "bobs" || got[0].Node != "" || got[0].Ip != "" {
		t.Errorf("Bob sees %+v, want only bobs without node or address", got)
	}
	if n := first.Data.Header.Nodes; n != nil && len(*n) != 0 {
		t.Errorf("Bob sees the host: %+v", first.Data.Header)
	}
	// The host and logs are the operators'.
	for _, topic := range []string{"host", "logs:platform"} {
		if err := wsjson.Write(t.Context(), conn, map[string]any{"type": "subscribe", "topics": []string{"igloos", topic}}); err != nil {
			t.Fatal(err)
		}
		var refusal struct {
			Type string `json:"type"`
			Data Error  `json:"data"`
		}
		if err := wsjson.Read(t.Context(), conn, &refusal); err != nil || refusal.Type != "error" || refusal.Data.Error != "bad_topic" {
			t.Fatalf("%s: refusal = %+v, %v", topic, refusal, err)
		}
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
	var opened int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'live.open'`).Scan(&opened); err != nil || opened != 0 {
		t.Errorf("watching one's own igloos was audited: %d, %v", opened, err)
	}
}
