package workspace

import (
	"context"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Spec §15.4: where the agent cannot start an editor for them, support staff
// use the owner's, as before.
func TestSupportStaffWithAnOlderAgent(t *testing.T) {
	s, ip := New(nil, nil, Config{}), netip.MustParseAddr("10.80.0.7")
	for protocol, own := range map[int32]bool{0: false, agentapi.ProtocolGuests: true} {
		ig := store.Igloo{Ip: &ip, AgentVersion: "v1.0.0", AgentProtocol: protocol}
		p, ok := s.proxy(ig, Visitor{Role: Support, App: "vscode"}).(*httputil.ReverseProxy)
		if !ok || (p.Transport == s.people) != own {
			t.Errorf("protocol %d: their own editor: %v, want %v", protocol, !own, own)
		}
	}
}

// Spec §20: support staff open someone's workspace while they may, in their
// own name, and take no file and no port of the owner's with them.
func TestSupportOpensAWorkspaceOnlyWhileItMay(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, Config{Domain: "ws.example", BaseURL: "https://iglu.example"})
	f.clock = time.Now()
	_, id, short := f.person(t, "Ada")
	carol, _, _ := f.person(t, "Carol")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE igloos SET settings_json = '{"features.file_download":"on"}' WHERE id = $1`, id)
	f.Hosting = func(context.Context, string) bool { return true }
	var events []audit.Event
	f.Record = func(_ context.Context, e audit.Event) error { events = append(events, e); return nil }
	may := false
	f.Supports = func(_ context.Context, who identity.Session, igloo pgtype.UUID) (bool, error) {
		return may && who.UserID == carol.UserID && igloo.String() == id, nil
	}

	if _, err := f.Open(ctx, carol, id, browser, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open without support access: %v", err)
	}
	may = true
	exec(`INSERT INTO support_sessions (igloo_id, user_id, level, reason, security_investigation, created_at, expires_at)
		VALUES ($1, $2, 'workspace', 'Her editor will not start', false, now(), now() + interval '1 hour')`, id, carol.UserID)
	cookie := f.enter(t, carol, id)
	host := "https://" + short + ".ws.example"
	code := func(path string) int {
		t.Helper()
		return f.do("GET", host+path, http.Header{"Cookie": {cookie.String()}}).Code
	}
	if len(events) != 1 || events[0].Actor.UserID != carol.UserID || events[0].Details["support"] != true {
		t.Fatalf("the start names %+v", events)
	}
	for path, want := range map[string]int{"/": http.StatusOK, "/proxy/3000/": http.StatusForbidden, "/vscode-remote-resource?path=/home/dev/notes/secret.csv": http.StatusForbidden} {
		if got := code(path); got != want {
			t.Errorf("%s = %d, want %d", path, got, want)
		}
	}
	if err := f.EndSessions(ctx); err != nil || len(events) != 1 {
		t.Fatalf("a session in force was ended: %v %+v", err, events)
	}

	// The access ends: half a minute later the workspace is closed to her.
	may = false
	exec(`DELETE FROM support_sessions`)
	f.clock = f.clock.Add(socketRecheck)
	if got := code("/"); got != http.StatusNotFound {
		t.Errorf("after the access ended = %d", got)
	}
	if err := f.EndSessions(ctx); err != nil || len(events) != 2 || events[1].Actor.UserID != carol.UserID || events[1].Details["reason"] != "access_ended" {
		t.Errorf("the end = %v %+v", err, events)
	}
}
