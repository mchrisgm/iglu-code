package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// shortLogs is the mock agent with a stream that ends after its lines.
type shortLogs struct{ agentapi.Fake }

// shortLogsSince is the start the last stream asked shortLogs for.
var shortLogsSince time.Time

func (shortLogs) LogStream(_ context.Context, unit string, since time.Time, _ bool, fn func(agentapi.LogLine) error) error {
	shortLogsSince = since
	return fn(agentapi.LogLine{TS: time.Now(), Level: "WARN", Unit: unit, Msg: "token=[masked] expired"})
}

func TestWorkspaceLogsAreASessionWithAReason(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	harry := signIn(t, s, "microsoft", "harry") // security: ops.logs.read_workspace and forensics.export
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk: neither
	bob := signIn(t, s, "microsoft", "bob")
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return shortLogs{} }
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, ip)
		SELECT id, 'bobs', 'stopped', '10.77.0.9' FROM users WHERE display_name = 'Bob Brown' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	sealed, err := keys.Seal([]byte("control"), []byte("igloos.agent_control_sealed:"+id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET agent_control_sealed = $2 WHERE id = $1", id, sealed); err != nil {
		t.Fatal(err)
	}
	path := "/api/admin/igloos/" + id + "/workspace-logs"
	const ok = `{"unit":"code-server","reason":"Owner reports the editor crashing"}`
	for _, c := range []struct {
		name, body string
		who        *http.Cookie
		want       int
	}{
		{"a unit outside the list", `{"unit":"sshd","reason":"Owner reports the editor crashing"}`, harry, http.StatusBadRequest},
		{"a short reason", `{"unit":"code-server","reason":"because"}`, harry, http.StatusBadRequest},
		{"a start in the future", `{"unit":"code-server","reason":"Owner reports the editor crashing","since":"2999-01-01T00:00:00Z"}`, harry, http.StatusBadRequest},
		{"helpdesk", ok, jane, http.StatusForbidden},
		{"the owner", ok, bob, http.StatusForbidden},
		{"stopped", ok, harry, http.StatusConflict},
	} {
		if rec := send(s, http.MethodPost, path, c.body, c.who); rec.Code != c.want {
			t.Errorf("%s = %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET status = 'running' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodPost, path, ok, harry)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("stream = %d %s", rec.Code, rec.Body)
	}
	sc := bufio.NewScanner(rec.Body)
	var lines []LogLine
	for sc.Scan() {
		var l LogLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, l)
	}
	if len(lines) != 1 || lines[0].Msg != "token=[masked] expired" || lines[0].Level != "WARN" || lines[0].Seq != 1 || lines[0].Line["unit"] != "code-server" {
		t.Fatalf("lines = %+v", lines)
	}
	got := notices(t, s, bob, "")
	if got.Unread != 1 || got.Notifications[0].Kind != "igloo.workspace_logs" || !strings.Contains(got.Notifications[0].Title, "Harry Hill is reading the logs of bobs") {
		t.Fatalf("Bob's notices = %+v", got)
	}

	// A security investigation is audited but not told to the owner.
	if !shortLogsSince.IsZero() {
		t.Errorf("without since the stream starts at %v, want the backlog", shortLogsSince)
	}
	if rec := send(s, http.MethodPost, path, `{"unit":"iglu-agent","reason":"Investigating a reported data leak","security_investigation":true,"since":"2026-12-19T08:00:00Z"}`, harry); rec.Code != http.StatusOK {
		t.Fatalf("investigation = %d %s", rec.Code, rec.Body)
	}
	if want := time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC); !shortLogsSince.Equal(want) {
		t.Errorf("the investigation read from %v, want %v", shortLogsSince, want)
	}
	if got := notices(t, s, bob, ""); got.Unread != 1 {
		t.Errorf("the owner was told of an investigation: %+v", got)
	}
	rows, err := pool.Query(ctx, `SELECT details_json->>'reason', (details_json->>'security_investigation')::bool, (details_json->>'notified')::bool
		FROM audit_events WHERE action = 'workspace_logs.open' AND target_id = $1 ORDER BY id`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var audited []string
	for rows.Next() {
		var reason string
		var investigation, notified bool
		if err := rows.Scan(&reason, &investigation, &notified); err != nil {
			t.Fatal(err)
		}
		audited = append(audited, reason+map[bool]string{true: " (investigation)"}[investigation]+map[bool]string{true: " notified"}[notified])
	}
	if strings.Join(audited, "; ") != "Owner reports the editor crashing notified; Investigating a reported data leak (investigation)" {
		t.Errorf("audited = %v", audited)
	}
}
