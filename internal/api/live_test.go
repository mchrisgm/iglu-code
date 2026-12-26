package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/settings"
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
	if err := wsjson.Write(t.Context(), conn, map[string]any{"type": "subscribe", "topics": []string{"weather"}}); err != nil {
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
	if rec := call(s, http.MethodGet, "/api/admin/live/stream?topics=igloos,weather", jane); rec.Code != http.StatusBadRequest {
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

	// Every operations console is taken, which is no reason to refuse an
	// owner, and an owner's view takes none of them (spec §19.5).
	s.liveSeats = live.Seats{Total: 1}
	if _, err := s.liveSeats.Take("an-admin"); err != nil {
		t.Fatal(err)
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

func TestTheLiveSnapshotCarriesAppsDataSitesAndTemplateFlags(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: ops.live.view everywhere
	signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "nina")

	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, status, vmid, built_at) VALUES
			('base', '1', 'Base', 'base', 'deprecated', 9000, now() - interval '2 days'),
			('base', '2', 'Base', 'base', 'current', 9001, now()),
			('old', '1', 'Old', 'base', 'blocked', 9002, now());
		INSERT INTO igloos (owner_id, name, status, template_id, template_version, apps_json, gpu_json)
			SELECT id, 'bobs', 'running', 'base', '1', '["vscode","jupyter"]'::jsonb, '{"count":2}'::jsonb FROM users WHERE display_name = 'Bob Brown'
			UNION ALL SELECT id, 'ninas', 'stopped', 'old', '1', '[]'::jsonb, '{}'::jsonb FROM users WHERE display_name = 'Nina Nash';
		UPDATE igloos SET practice = true, practice_tutorial = 'welcome' WHERE name = 'ninas';
		INSERT INTO data_sources (slug, name, type, owner_user_ids, environment, classification, auth_modes_allowed, discoverable) VALUES
			('trades', 'Trades', 'postgres', '{}', 'prod', 'internal', '{service}', true),
			('lab', 'Lab', 'postgres', '{}', 'dev', 'internal', '{service}', true);
		INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode)
			SELECT i.id, d.id, 'read', 'service' FROM igloos i, data_sources d WHERE i.name = 'bobs';
		INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure, keep_awake)
			SELECT id, owner_id, 'riskapp', 'live_port', 8501, 'firm', false FROM igloos WHERE name = 'bobs';
		INSERT INTO jobs (igloo_id, owner_id, name, type, workdir, timeout_minutes, argv_json)
			SELECT id, owner_id, 'Nightly VaR', 'run_now', '/home/dev/work', 60, '["true"]' FROM igloos WHERE name = 'bobs';
		INSERT INTO job_runs (job_id, igloo_id, owner_id, status, trigger, started_at, ended_at, igloo_was)
			SELECT j.id, j.igloo_id, j.owner_id, r.status, 'manual', now() - interval '1 hour', r.ended, 'running'
			FROM jobs j, (VALUES ('running', NULL), ('succeeded', now())) r (status, ended);
		INSERT INTO igloo_events (igloo_id, kind, data_json)
			SELECT id, 'clone.failed', '{}' FROM igloos WHERE name = 'ninas'`); err != nil {
		t.Fatal(err)
	}
	s.live = live.NewSampler(live.Sources{
		Resources: proxmox.NewFake(9000).Resources, Workers: func() []live.Worker { return nil },
		SiteAddress: func(_ context.Context, name string) string { return "https://" + name + ".iglu.test" },
		Sessions: func() map[string][]live.Session {
			return map[string][]live.Session{iglooID(t, pool, "bobs"): {{Kind: "browser", UserID: userID(t, pool, "Bob Brown"), User: "Bob Brown", App: "vscode", Since: time.Now()}}}
		},
	}.WithDatabase(store.New(pool)))

	rec := call(s, http.MethodGet, "/api/admin/live/snapshot", jane)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
	dec.DisallowUnknownFields()
	var snap LiveSnapshot
	if err := dec.Decode(&snap); err != nil {
		t.Fatalf("not a LiveSnapshot: %v\n%s", err, rec.Body)
	}
	by := map[string]LiveIgloo{}
	for _, ig := range snap.Igloos {
		by[ig.Name] = ig
	}
	bob, nina := by["bobs"], by["ninas"]
	if strings.Join(bob.Apps, ",") != "vscode,jupyter" || bob.Gpus != 2 {
		t.Errorf("bob apps %v gpus %d", bob.Apps, bob.Gpus)
	}
	if len(bob.DataSources) != 2 || bob.DataSources[0].Name != "Lab" || bob.DataSources[0].Prod || !bob.DataSources[1].Prod {
		t.Errorf("bob data sources = %+v, want Lab then Trades (prod)", bob.DataSources)
	}
	if len(bob.Sites) != 1 || bob.Sites[0].Exposure != LiveSiteExposureFirm || bob.Sites[0].Address != "https://riskapp.iglu.test" {
		t.Errorf("bob sites = %+v", bob.Sites)
	}
	if len(bob.Jobs) != 1 || bob.Jobs[0].Name != "Nightly VaR" || time.Since(bob.Jobs[0].Since) < time.Hour || nina.Jobs == nil {
		t.Errorf("jobs = %+v, nina's %v: want only the one that runs, and an empty list", bob.Jobs, nina.Jobs)
	}
	if len(bob.Sessions) != 1 || bob.Sessions[0].App != "vscode" {
		t.Errorf("bob sessions = %+v", bob.Sessions)
	}
	if !bob.UpdateAvailable || bob.TemplateBlocked || bob.SetupFailed {
		t.Errorf("bob flags update %v blocked %v setup %v", bob.UpdateAvailable, bob.TemplateBlocked, bob.SetupFailed)
	}
	if bob.Practice || !nina.Practice {
		t.Errorf("practice: bob %v, nina %v", bob.Practice, nina.Practice)
	}
	if nina.UpdateAvailable || !nina.TemplateBlocked || !nina.SetupFailed || len(nina.Apps) != 0 || len(nina.Sessions) != 0 {
		t.Errorf("nina = %+v", nina)
	}
}

func TestTheLiveDrawerShowsConnectionsTrafficAndTheAccessLog(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk: ops.live.view, not ops.logs.read
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // viewer: no ops.live.view
	signIn(t, s, "microsoft", "bob")
	if _, err := pool.Exec(ctx, `
		INSERT INTO igloos (owner_id, name, status) SELECT id, 'bobs', 'stopped' FROM users WHERE display_name = 'Bob Brown';
		INSERT INTO data_sources (slug, name, type, owner_user_ids, environment, classification, auth_modes_allowed, discoverable, config_json)
			VALUES ('trades', 'Trades', 'postgres', '{}', 'prod', 'internal', '{service}', true, '{"host":"db.firm.example","port":5432,"database":"trades"}'),
			       ('prices', 'Prices', 'http_api', '{}', 'dev', 'internal', '{service}', true, '{"base_urls":["https://prices.firm.example/"],"auth_style":"none"}');
		INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) SELECT i.id, d.id, 'read', 'service' FROM igloos i, data_sources d;
		INSERT INTO data_usage (igloo_id, user_id, source_id, hour, connections)
			SELECT i.id, i.owner_id, d.id, date_trunc('hour', now()), 7 FROM igloos i, data_sources d WHERE d.slug = 'trades'
			UNION ALL SELECT i.id, i.owner_id, d.id, date_trunc('hour', now()) - interval '1 hour', 50 FROM igloos i, data_sources d;
		INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure, keep_awake)
			SELECT id, owner_id, 'riskapp', 'live_port', 8501, 'firm', false FROM igloos;
		INSERT INTO site_request_hours (site_id, hour, requests, errors) SELECT id, date_trunc('hour', now()), 12, 2 FROM sites`); err != nil {
		t.Fatal(err)
	}
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.hosting = hosting.New(pool, config)
	var site, bob pgtype.UUID
	if err := pool.QueryRow(ctx, `SELECT id, owner_id FROM sites`).Scan(&site, &bob); err != nil {
		t.Fatal(err)
	}
	s.hosting.Count(site, bob, hosting.Request{At: time.Now(), Method: "GET", Path: "/report", Status: 200, Ms: 4, Viewer: "Bob Brown"})
	s.live = live.NewSampler(live.Sources{Resources: proxmox.NewFake(9000).Resources, Workers: func() []live.Worker { return nil },
		SiteAddress: func(_ context.Context, name string) string { return "https://" + name + ".iglu.test/" }}.WithDatabase(store.New(pool)))

	s.dataSources = datasources.NewCatalog(pool, func() []netip.Prefix { return nil })
	s.openData = func(igloo string) map[string]int {
		if igloo != iglooID(t, pool, "bobs") {
			t.Errorf("asked for %s", igloo)
		}
		return map[string]int{"prices": 2}
	}

	path := "/api/admin/igloos/" + iglooID(t, pool, "bobs") + "/live"
	get := func(who *http.Cookie) LiveIglooDetail {
		t.Helper()
		rec := call(s, http.MethodGet, path, who)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d %s", rec.Code, rec.Body)
		}
		dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
		dec.DisallowUnknownFields()
		var d LiveIglooDetail
		if err := dec.Decode(&d); err != nil {
			t.Fatalf("not a LiveIglooDetail: %v\n%s", err, rec.Body)
		}
		return d
	}
	d := get(jane)
	if len(d.Data) != 2 || d.Data[1].Connections != 7 || !d.Data[1].Prod || d.Data[1].Mode != "read" {
		t.Errorf("data = %+v, want Trades with this hour's 7 connections", d.Data)
	}
	// Only the egress proxy counts open connections; Trades is reached directly.
	if d.Data[0].Open == nil || *d.Data[0].Open != 2 || d.Data[1].Open != nil {
		t.Errorf("open = %v and %v, want 2 for Prices and none for Trades", d.Data[0].Open, d.Data[1].Open)
	}
	if len(d.Sites) != 1 || d.Sites[0].Requests != 12 || d.Sites[0].Errors != 2 || d.Sites[0].Address != "https://riskapp.iglu.test/" {
		t.Errorf("sites = %+v", d.Sites)
	}
	if d.Sites[0].Recent != nil {
		t.Errorf("without ops.logs.read the access log shows: %+v", *d.Sites[0].Recent)
	}
	if d := get(carol); d.Sites[0].Recent == nil || len(*d.Sites[0].Recent) != 1 || (*d.Sites[0].Recent)[0].Path != "/report" {
		t.Errorf("admin's access log = %+v", d.Sites[0].Recent)
	}
	if rec := call(s, http.MethodGet, path, erin); rec.Code != http.StatusForbidden {
		t.Errorf("without ops.live.view = %d, want 403", rec.Code)
	}
}

func iglooID(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT id::text FROM igloos WHERE name = $1`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTheLiveConsoleCountsAlertsForThoseWhoReadThem(t *testing.T) {
	s, pool := authServer(t)
	carol, jane := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "jane")
	signIn(t, s, "microsoft", "bob")
	if _, err := pool.Exec(t.Context(), `WITH i AS (INSERT INTO igloos (owner_id, name, status) SELECT id, 'bobs', 'stopped' FROM users WHERE display_name = 'Bob Brown' RETURNING id, owner_id)
		INSERT INTO alerts (rule_id, rule_name, severity, status, user_id, igloo_id, subject_key, subject_json, evidence_json, evidence_at, status_at, first_at, last_at)
		SELECT 'r' || n, 'A rule', x.severity, x.status, i.owner_id, CASE WHEN x.here THEN i.id END, 'k' || n, '{}', '{}', now(), now(), now(), now()
		FROM i, (VALUES (1, 'medium', 'open', true), (2, 'high', 'acknowledged', true), (3, 'critical', 'resolved', true), (4, 'low', 'open', false)) AS x(n, severity, status, here)`); err != nil {
		t.Fatal(err)
	}
	s.live = live.NewSampler(live.Sources{Resources: proxmox.NewFake(9000).Resources, Workers: func() []live.Worker { return nil }}.WithDatabase(store.New(pool)))
	get := func(who *http.Cookie) LiveSnapshot {
		return decode[LiveSnapshot](t, call(s, http.MethodGet, "/api/admin/live/snapshot", who))
	}
	snap := get(carol)
	if got := snap.Header.Alerts; got == nil || *got != (AlertCounts{Low: 1, Medium: 1, High: 1}) {
		t.Errorf("header = %+v", got)
	}
	if ig := snap.Igloos[0]; ig.Alerts != 2 || ig.AlertSeverity != "high" {
		t.Errorf("igloo = %d %q, want 2 and high", ig.Alerts, ig.AlertSeverity)
	}
	if snap := get(jane); snap.Header.Alerts != nil || snap.Igloos[0].Alerts != 0 || snap.Igloos[0].AlertSeverity != "" {
		t.Errorf("without alerts.read = %+v, %d %q", snap.Header.Alerts, snap.Igloos[0].Alerts, snap.Igloos[0].AlertSeverity)
	}
}

func TestTheLiveFeedShowsWhatTheRoleReaches(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "nina")
	bob, nina := userID(t, pool, "Bob Brown"), userID(t, pool, "Nina Nash")
	if _, err := pool.Exec(ctx, `
		UPDATE users SET cost_centre = 'CC-1' WHERE display_name = 'Bob Brown';
		UPDATE users SET cost_centre = 'CC-2' WHERE display_name = 'Nina Nash';
		INSERT INTO igloos (owner_id, name, status) SELECT id, 'bobs', 'running' FROM users WHERE display_name = 'Bob Brown'`); err != nil {
		t.Fatal(err)
	}
	var asked string
	if err := pool.QueryRow(ctx, `INSERT INTO access_requests (user_id, field, value, justification, days)
		VALUES ($1, 'features.docker', 'true', 'Builds', 2) RETURNING id::text`, nina).Scan(&asked); err != nil {
		t.Fatal(err)
	}
	sampler := live.NewSampler(live.Sources{}.WithDatabase(store.New(pool)))
	everyone := live.Reach{Everywhere: true}
	_, start, err := sampler.Feed(ctx, everyone, -1)
	if err != nil {
		t.Fatal(err)
	}
	igloo, change := iglooID(t, pool, "bobs"), "7d3c1a52-6f0e-4c8e-9d0b-2f1a5b6c7d8e"
	alert := func(who string) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO alerts (rule_id, rule_name, severity, user_id, subject_key, subject_json, evidence_json, evidence_at, status_at, first_at, last_at)
			VALUES ('miner_cpu', 'Possible crypto-miner', 'high', $1, $1::uuid::text, '{"igloo_name": "desk"}', '{}', now(), now(), now(), now()) RETURNING id::text`, who).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	raised := func(who string) audit.Event {
		return audit.Event{Action: "alert.raise", TargetType: "alert", TargetID: alert(who), Outcome: audit.Success, Details: map[string]any{"severity": "high"}}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.audit.Record(ctx, tx,
		audit.Event{Action: "igloo.quarantine", TargetType: "igloo", TargetID: igloo, Outcome: audit.Success, Details: map[string]any{"reason": "Odd traffic"}},
		audit.Event{Action: "igloo.quarantine", TargetType: "igloo", TargetID: igloo, Outcome: audit.Success, Details: map[string]any{"retried": true}},
		audit.Event{Action: "igloo.quarantine", TargetType: "igloo", TargetID: igloo, Outcome: audit.Denied},
		audit.Event{Action: "igloo.open", TargetType: "igloo", TargetID: igloo, Outcome: audit.Success},
		audit.Event{Action: "access_request.decide", TargetType: "access_request", TargetID: asked, Outcome: audit.Success, Details: map[string]any{"status": "approved"}},
		audit.Event{Action: "change_request.propose", TargetType: "change_request", TargetID: change, Outcome: audit.Success, Details: map[string]any{"operation": "updatePolicy"}},
		audit.Event{Action: "ops.freeze", TargetType: "freeze", TargetID: change, Outcome: audit.Success, Details: map[string]any{"scope": "all"}},
		raised(bob),
	); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	feed := func(reach live.Reach) string {
		t.Helper()
		got, next, err := sampler.Feed(ctx, reach, start)
		if err != nil {
			t.Fatal(err)
		}
		if again, _, err := sampler.Feed(ctx, reach, next); err != nil || len(again) != 0 {
			t.Errorf("read on from %d = %+v, %v; want nothing", next, again, err)
		}
		var out []string
		for _, e := range got {
			out = append(out, strings.TrimSpace(strings.Join([]string{e.Action, e.Name, e.Detail}, " ")))
		}
		return strings.Join(out, ", ")
	}
	quarantine, decided, proposed, freeze := "igloo.quarantine bobs", "access_request.decide  approved", "change_request.propose  updatePolicy", "ops.freeze  all"
	storm := "alert.raise Possible crypto-miner on desk high"
	alertsOf := func(v alerts.Viewer) live.Reach { return live.Reach{Alerts: &v} }
	for name, c := range map[string]struct {
		reach live.Reach
		want  []string
	}{
		"everyone":                      {everyone, []string{quarantine, decided, proposed, freeze}},
		"a cost centre":                 {live.Reach{CostCentres: []string{"CC-1"}}, []string{quarantine, freeze}},
		"another":                       {live.Reach{CostCentres: []string{"CC-2"}}, []string{decided, freeze}},
		"everyone but across a wall":    {live.Reach{Everywhere: true, Barred: map[string]bool{bob: true}}, []string{decided, proposed, freeze}},
		"a cost centre across the wall": {live.Reach{CostCentres: []string{"CC-1"}, Barred: map[string]bool{bob: true}}, []string{freeze}},
		// Alerts are for alerts.read, whatever else the role watches.
		"alerts everywhere":       {alertsOf(alerts.Viewer{ID: nina, Everywhere: true}), []string{freeze, storm}},
		"alerts of a cost centre": {alertsOf(alerts.Viewer{ID: nina, CostCentres: []string{"CC-1"}}), []string{freeze, storm}},
		"alerts of another":       {alertsOf(alerts.Viewer{ID: nina, CostCentres: []string{"CC-2"}}), []string{freeze}},
		"alerts about oneself":    {alertsOf(alerts.Viewer{ID: bob, Everywhere: true}), []string{freeze}},
		"alerts across the wall":  {alertsOf(alerts.Viewer{ID: nina, Everywhere: true, Barred: []string{bob}}), []string{freeze}},
	} {
		if got := feed(c.reach); got != strings.Join(c.want, ", ") {
			t.Errorf("%s: feed = %q, want %q", name, got, strings.Join(c.want, ", "))
		}
	}
}
