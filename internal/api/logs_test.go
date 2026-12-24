package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

type logPage struct {
	Lines      []LogLine
	NextUntil  *time.Time `json:"next_until"`
	NextBefore *int64     `json:"next_before"`
}

func TestLogPagesNeedTheirPermission(t *testing.T) {
	s, pool := authServer(t)
	harry := signIn(t, s, "microsoft", "harry") // security: ops.logs.read
	erin := signIn(t, s, "microsoft", "erin")   // auditor: audit.read
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk: neither
	ring := platformlog.New(100)
	s.platformLogs = platformlog.NewArchive(ring, pool)
	_, _ = fmt.Fprintf(ring, `{"ts":%q,"level":"WARN","event":"disk.low","msg":"old"}`+"\n", time.Now().Add(-time.Hour).Format(time.RFC3339Nano))
	if err := s.platformLogs.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		_, _ = fmt.Fprintf(ring, `{"level":"INFO","event":"http.request","msg":"r%d"}`+"\n", i)
	}
	_, _ = fmt.Fprintf(ring, `{"level":"INFO","event":"provision.step_done","msg":"step clone done"}`+"\n")
	s.egressLogs = platformlog.New(100)
	decided := egress.DecisionLog(NewLogger(s.egressLogs), 100)
	decided(egress.Igloo{ID: "ig1"}, "pypi.org", 443, "")
	decided(egress.Igloo{ID: "ig1"}, "evil.example", 443, egress.DenyNotAllowed)

	for who, want := range map[*http.Cookie][2]int{harry: {200, 403}, erin: {403, 200}, jane: {403, 403}} {
		if rec := call(s, http.MethodGet, "/api/admin/logs/platform", who); rec.Code != want[0] {
			t.Errorf("platform = %d, want %d", rec.Code, want[0])
		}
		if rec := call(s, http.MethodGet, "/api/admin/logs/audit", who); rec.Code != want[1] {
			t.Errorf("audit = %d, want %d", rec.Code, want[1])
		}
		if rec := call(s, http.MethodGet, "/api/admin/logs/egress", who); rec.Code != want[0] {
			t.Errorf("egress = %d, want %d", rec.Code, want[0])
		}
	}

	// Newest first from memory; the next page comes from the table.
	page := decode[logPage](t, call(s, http.MethodGet, "/api/admin/logs/platform?limit=2&q=request", harry))
	if len(page.Lines) != 2 || page.Lines[0].Msg != "r2" || page.NextUntil == nil || page.Lines[0].Line["event"] != "http.request" {
		t.Fatalf("first page = %+v", page)
	}
	older := decode[logPage](t, call(s, http.MethodGet, "/api/admin/logs/platform?until="+page.NextUntil.Format(time.RFC3339Nano)+"&level=WARN", harry))
	if len(older.Lines) != 1 || older.Lines[0].Msg != "old" || older.Lines[0].Seq != 0 {
		t.Errorf("older page = %+v", older)
	}
	if got := decode[logPage](t, call(s, http.MethodGet, "/api/admin/logs/platform?q=R1", harry)); len(got.Lines) != 1 || got.Lines[0].Msg != "r1" {
		t.Errorf("search = %+v", got)
	}

	// Provisioning is the platform log's provision.* events, from memory and the table.
	if got := decode[logPage](t, call(s, http.MethodGet, "/api/admin/logs/platform?event=provision.", harry)); len(got.Lines) != 1 || got.Lines[0].Msg != "step clone done" {
		t.Errorf("provisioning = %+v", got)
	}
	if rec := call(s, http.MethodGet, "/api/admin/logs/platform?event=PROVISION%25", harry); rec.Code != http.StatusBadRequest {
		t.Errorf("an event outside the pattern = %d, want 400", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/admin/logs/egress?q="+strings.Repeat("a", 201), harry); rec.Code != http.StatusBadRequest {
		t.Errorf("a 201-character search = %d, want 400", rec.Code)
	}

	// Egress decisions, newest first; refusals are WARN.
	eg := decode[logPage](t, call(s, http.MethodGet, "/api/admin/logs/egress?limit=1", harry))
	if len(eg.Lines) != 1 || eg.Lines[0].Msg != "deny evil.example:443 (not_allowed)" || eg.Lines[0].Level != "WARN" || eg.NextBefore == nil {
		t.Fatalf("egress page = %+v", eg)
	}
	if got := decode[logPage](t, call(s, http.MethodGet, fmt.Sprintf("/api/admin/logs/egress?before=%d", *eg.NextBefore), harry)); len(got.Lines) != 1 || got.Lines[0].Msg != "allow pypi.org:443" {
		t.Errorf("older egress = %+v", got)
	}
	if got := decode[logPage](t, call(s, http.MethodGet, "/api/admin/logs/egress?until=2000-01-01T00:00:00Z", harry)); len(got.Lines) != 0 {
		t.Errorf("egress before 2000 = %+v", got)
	}

	events := decode[logPage](t, call(s, http.MethodGet, "/api/admin/logs/audit?limit=1", erin))
	if len(events.Lines) != 1 || events.NextBefore == nil || events.Lines[0].Event == nil || !strings.HasPrefix(*events.Lines[0].Event, "auth.") {
		t.Errorf("audit page = %+v", events)
	}
	if _, has := events.Lines[0].Line["ip"]; has {
		t.Error("an audit line carries the address")
	}
}

// Spec §19.5: the drawer reads one igloo's lines, for whoever's role reaches
// its owner; everyone's lines need the whole organisation.
func TestOneIgloosLogsNeedItsOwnerInReach(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor: audit.read
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk: no logs, but may see igloos
	bob := signIn(t, s, "microsoft", "bob")     // the igloo's owner
	signIn(t, s, "microsoft", "nina")
	made(t, s, carol, `{"name":"desk_watch","permissions":["ops.live.view","ops.logs.read"]}`)
	if _, err := pool.Exec(ctx, `
		UPDATE users SET cost_centre = 'CC-1' WHERE display_name = 'Bob Brown';
		INSERT INTO igloos (owner_id, name, status) SELECT id, lower(split_part(display_name, ' ', 1)) || 's', 'stopped' FROM users WHERE display_name IN ('Bob Brown', 'Nina Nash');
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
			SELECT r.id, 'user', u.id::text, '{"type":"cost_centres","values":["CC-1"]}'::jsonb FROM roles r, users u WHERE r.name = 'desk_watch' AND u.display_name = 'Nina Nash'`); err != nil {
		t.Fatal(err)
	}
	nina := signIn(t, s, "microsoft", "nina")
	bobs, ninas := iglooID(t, pool, "bobs"), iglooID(t, pool, "ninas")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	ring := platformlog.New(100)
	s.platformLogs = platformlog.NewArchive(ring, pool)
	s.egressLogs, s.dataLogs, s.edgeLogs = platformlog.New(100), platformlog.New(100), platformlog.New(100)
	for _, r := range []*platformlog.Ring{ring, s.egressLogs, s.dataLogs, s.edgeLogs} {
		for _, id := range []string{bobs, ninas, ""} {
			NewLogger(r).Info("about "+id, "event", "test.line", "igloo_id", id)
		}
	}
	if err := s.platformLogs.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	s.record(ctx, audit.Event{Action: "igloo.stop", TargetType: "igloo", TargetID: bobs, Outcome: audit.Success})
	s.record(ctx, audit.Event{Action: "igloo.stop", TargetType: "igloo", TargetID: ninas, Outcome: audit.Success})

	read := func(path string, who *http.Cookie, want string) {
		t.Helper()
		rec := call(s, http.MethodGet, path, who)
		if want == "" {
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s = %d %s, want 403", path, rec.Code, rec.Body)
			}
			return
		}
		if got := decode[logPage](t, rec); rec.Code != http.StatusOK || len(got.Lines) != 1 || !strings.Contains(got.Lines[0].Msg, want) {
			t.Errorf("%s = %d %s, want one line about %s", path, rec.Code, rec.Body, want)
		}
	}
	until := "&until=" + time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for _, source := range []string{"platform", "egress", "data", "edge"} {
		path := "/api/admin/logs/" + source
		read(path+"?igloo="+bobs, nina, bobs)
		read(path+"?igloo="+bobs+until, nina, bobs) // the platform log's from the table
		read(path+"?igloo="+bobs, carol, bobs)
		read(path, nina, "")                 // everyone's
		read(path+"?igloo="+ninas, nina, "") // her own, but outside what she looks after
		read(path+"?igloo="+bobs, jane, "")
		read(path+"?igloo="+bobs, bob, "")
		read(path+"?igloo=00000000-0000-4000-8000-000000000000", nina, "")
	}
	read("/api/admin/logs/audit?igloo="+bobs, erin, bobs)
	read("/api/admin/logs/audit?igloo="+bobs, nina, "")

	// The same rules on the console's topics.
	watch := func(name string, topic string) live.LogSource {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `SELECT id::text FROM users WHERE display_name = $1`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		src, err := s.liveLog(ctx, identity.Session{UserID: id, AuthProvider: identity.Microsoft, Company: true}, topic)
		if err != nil {
			t.Fatal(err)
		}
		return src
	}
	if watch("Nina Nash", "logs:edge") != nil || watch("Nina Nash", "logs:edge:"+ninas) != nil || watch("Nina Nash", "logs:audit:"+bobs) != nil {
		t.Error("a scoped reader follows more than the igloos in reach")
	}
	src := watch("Nina Nash", "logs:edge:"+bobs)
	if src == nil {
		t.Fatal("an igloo in reach is refused")
	}
	if lines, _, _, err := src.Since(ctx, 0, 10); err != nil || len(lines) != 1 || lines[0].Igloo != bobs {
		t.Errorf("one igloo's lines = %+v, %v", lines, err)
	}
	if lines, _, _, err := watch("Erin Evans", "logs:audit:"+bobs).Since(ctx, 0, 10); err != nil || len(lines) != 1 {
		t.Errorf("one igloo's audit events = %+v, %v", lines, err)
	}
}

func TestTheConsoleFollowsLogsItsViewerMayRead(t *testing.T) {
	s, pool := authServer(t)
	harry := signIn(t, s, "microsoft", "harry") // security: ops.live.view and ops.logs.read, not audit.read
	ring := platformlog.New(100)
	s.platformLogs = platformlog.NewArchive(ring, pool)
	s.live = live.NewSampler(live.Sources{Resources: proxmox.NewFake(9000).Resources, Workers: func() []live.Worker { return nil }}.WithDatabase(store.New(pool)))
	s.liveEvery = 20 * time.Millisecond
	srv := httptest.NewServer(s)
	defer srv.Close()
	conn, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/admin/live",
		&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {harry.Name + "=" + harry.Value}, "Origin": {srv.URL}}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Body != nil {
		_ = resp.Body.Close()
	}
	defer func() { _ = conn.CloseNow() }()
	s.egressLogs = platformlog.New(100)
	decided := egress.DecisionLog(NewLogger(s.egressLogs), 1000)
	if err := wsjson.Write(t.Context(), conn, map[string]any{"type": "subscribe", "topics": []string{"logs:platform", "logs:audit", "logs:egress", "logs:provisioning"}}); err != nil {
		t.Fatal(err)
	}
	type message struct {
		Type string `json:"type"`
		Data struct {
			Error, Topic string
			Lines        []LogLine
		} `json:"data"`
	}
	var refused, logged, egressed, provisioned bool
	deadline := time.Now().Add(5 * time.Second)
	for (!refused || !logged || !egressed || !provisioned) && time.Now().Before(deadline) {
		_, _ = fmt.Fprintf(ring, `{"level":"INFO","event":"test.line","msg":"hello"}`+"\n")
		_, _ = fmt.Fprintf(ring, `{"level":"INFO","event":"provision.step_done","msg":"step clone done"}`+"\n")
		decided(egress.Igloo{ID: "ig1"}, "pypi.org", 443, "")
		var m message
		if err := wsjson.Read(t.Context(), conn, &m); err != nil {
			t.Fatal(err)
		}
		switch {
		case m.Type == "error" && m.Data.Topic == "logs:audit" && m.Data.Error == "forbidden":
			refused = true
		case m.Type == "log" && m.Data.Topic == "logs:platform" && len(m.Data.Lines) > 0 && m.Data.Lines[0].Msg == "hello":
			logged = true
		case m.Type == "log" && m.Data.Topic == "logs:egress" && len(m.Data.Lines) > 0 && m.Data.Lines[0].Msg == "allow pypi.org:443":
			egressed = true
		case m.Type == "log" && m.Data.Topic == "logs:provisioning":
			for _, l := range m.Data.Lines {
				if l.Msg != "step clone done" {
					t.Fatalf("provisioning carried %q", l.Msg)
				}
			}
			provisioned = len(m.Data.Lines) > 0
		}
	}
	if !refused || !logged || !egressed || !provisioned {
		t.Fatalf("refused audit %v, followed platform %v, egress %v, provisioning %v", refused, logged, egressed, provisioned)
	}
}
