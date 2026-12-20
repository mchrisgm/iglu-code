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

	for who, want := range map[*http.Cookie][2]int{harry: {200, 403}, erin: {403, 200}, jane: {403, 403}} {
		if rec := call(s, http.MethodGet, "/api/admin/logs/platform", who); rec.Code != want[0] {
			t.Errorf("platform = %d, want %d", rec.Code, want[0])
		}
		if rec := call(s, http.MethodGet, "/api/admin/logs/audit", who); rec.Code != want[1] {
			t.Errorf("audit = %d, want %d", rec.Code, want[1])
		}
	}

	// Newest first from memory; the next page comes from the table.
	page := decode[logPage](t, call(s, http.MethodGet, "/api/admin/logs/platform?limit=2", harry))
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
	if err := wsjson.Write(t.Context(), conn, map[string]any{"type": "subscribe", "topics": []string{"logs:platform", "logs:audit"}}); err != nil {
		t.Fatal(err)
	}
	type message struct {
		Type string `json:"type"`
		Data struct {
			Error, Topic string
			Lines        []LogLine
		} `json:"data"`
	}
	var refused, logged bool
	deadline := time.Now().Add(5 * time.Second)
	for (!refused || !logged) && time.Now().Before(deadline) {
		_, _ = fmt.Fprintf(ring, `{"level":"INFO","event":"test.line","msg":"hello"}`+"\n")
		var m message
		if err := wsjson.Read(t.Context(), conn, &m); err != nil {
			t.Fatal(err)
		}
		switch {
		case m.Type == "error" && m.Data.Topic == "logs:audit" && m.Data.Error == "forbidden":
			refused = true
		case m.Type == "log" && m.Data.Topic == "logs:platform" && len(m.Data.Lines) > 0 && m.Data.Lines[0].Msg == "hello":
			logged = true
		}
	}
	if !refused || !logged {
		t.Fatalf("refused audit %v, followed platform %v", refused, logged)
	}
}
