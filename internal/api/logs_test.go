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

	"github.com/mchrisgm/iglu-code/internal/egress"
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

	audit := decode[logPage](t, call(s, http.MethodGet, "/api/admin/logs/audit?limit=1", erin))
	if len(audit.Lines) != 1 || audit.NextBefore == nil || audit.Lines[0].Event == nil || !strings.HasPrefix(*audit.Lines[0].Event, "auth.") {
		t.Errorf("audit page = %+v", audit)
	}
	if _, has := audit.Lines[0].Line["ip"]; has {
		t.Error("an audit line carries the address")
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
