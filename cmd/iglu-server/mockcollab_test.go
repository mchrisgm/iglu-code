package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/workspace"
)

// §12.19, §30, §33: the fake collaboration server takes only Iglu's own
// passes, and a watch guest cannot edit.
func TestTheFakeCollaborationServerKeepsWatchersReading(t *testing.T) {
	pass := func(role, key string, until time.Time) string {
		s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.HS256, Key: []byte(key)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := jwt.Signed(s).Claims(map[string]any{"email": role, "exp": until.Unix()}).Serialize()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	soon := time.Now().Add(time.Hour)
	ip := netip.MustParseAddr("10.20.0.9")
	ig := store.Igloo{ID: pgtype.UUID{Bytes: [16]byte{9}, Valid: true}, Name: "risk-model", Ip: &ip}
	editors := &mockEditors{rooms: mockRooms{key: mockCollabKey}}
	agent := editors.dial(netip.AddrPortFrom(ip, agentapi.Port), "", "")
	in := agentapi.Collab{Server: mockCollabURL, Token: pass("owner", mockCollabKey, soon), People: []agentapi.CollabPerson{
		{ID: "bob", Role: agentapi.CollabPair, Editor: true, Token: pass("pair", mockCollabKey, soon)},
		{ID: "dave", Role: agentapi.CollabWatch, Editor: true, Token: pass("watch", mockCollabKey, soon)},
		{ID: "erin", Role: agentapi.CollabPair, Editor: true, Token: pass("pair", "some other key that is long enough", soon)},
		{ID: "gina", Role: agentapi.CollabPair, Editor: true, Token: pass("pair", mockCollabKey, soon.Add(-2*time.Hour))},
	}}
	if err := agent.SetCollab(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if st, err := agent.Status(context.Background()); err != nil || st.CollabHash != agentapi.CollabHash(in) {
		t.Errorf("the agent says %q, %v", st.CollabHash, err)
	}
	ask := func(who, role, method, text string) (int, string) {
		req := httptest.NewRequest(method, "/", strings.NewReader(url.Values{"note": {text}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		editors.page(ig, workspace.Visitor{ID: who, Role: role, App: "vscode"}).ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := ask("bob", workspace.Pair, "POST", "Bob was here"); code != http.StatusOK || !strings.Contains(body, "Bob was here") {
		t.Errorf("a pair saves = %d %s", code, body)
	}
	if code, body := ask("alice", workspace.Owner, "GET", ""); code != http.StatusOK || !strings.Contains(body, "Bob was here") || strings.Contains(body, " readonly") {
		t.Errorf("the owner reads = %d %s", code, body)
	}
	if code, body := ask("dave", workspace.Watch, "GET", ""); code != http.StatusOK || !strings.Contains(body, "Bob was here") || !strings.Contains(body, " readonly") {
		t.Errorf("a watcher reads = %d %s", code, body)
	}
	if code, body := ask("dave", workspace.Watch, "POST", "Dave was here"); code != http.StatusForbidden || strings.Contains(body, "Bob") {
		t.Errorf("a watcher saves = %d %s", code, body)
	}
	for _, who := range []string{"erin", "gina"} {
		if code, _ := ask(who, workspace.Pair, "GET", ""); code != http.StatusForbidden {
			t.Errorf("%s's pass is not good, and gets %d", who, code)
		}
	}
	if code, body := ask("hugo", workspace.Pair, "GET", ""); code != http.StatusServiceUnavailable || !strings.Contains(body, "Your editor is starting") {
		t.Errorf("somebody the agent has not heard of = %d %s", code, body)
	}
}
