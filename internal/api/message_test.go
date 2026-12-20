package api

import (
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestAnAdminMessagesAnIgloosOwner(t *testing.T) {
	s, pool := authServer(t)
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: igloos.control everywhere
	erin := signIn(t, s, "microsoft", "erin") // viewer: may see igloos, not act
	bob := signIn(t, s, "microsoft", "bob")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var id string
	if err := pool.QueryRow(t.Context(), `INSERT INTO igloos (owner_id, name, status)
		SELECT id, 'bobs', 'running' FROM users WHERE display_name = 'Bob Brown' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	path := "/api/admin/igloos/" + id + "/message"

	for _, c := range []struct {
		name, body string
		who        *http.Cookie
		want       int
	}{
		{"empty", `{"text":"   "}`, jane, http.StatusBadRequest},
		{"too long", `{"text":"` + repeat("a", 1001) + `"}`, jane, http.StatusBadRequest},
		{"a viewer", `{"text":"hi"}`, erin, http.StatusForbidden},
		{"not an admin", `{"text":"hi"}`, bob, http.StatusForbidden},
		{"no such igloo", `{"text":"hi"}`, jane, http.StatusNotFound},
	} {
		target := path
		if c.name == "no such igloo" {
			target = "/api/admin/igloos/00000000-0000-4000-8000-000000000000/message"
		}
		if rec := send(s, http.MethodPost, target, c.body, c.who); rec.Code != c.want {
			t.Errorf("%s = %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}

	rec := send(s, http.MethodPost, path, `{"text":"Please save your work: this node restarts at 6 pm."}`, jane)
	if got := decode[SendIglooMessage200JSONResponse](t, rec); rec.Code != http.StatusOK || !got.Delivered {
		t.Fatalf("send = %d %s", rec.Code, rec.Body)
	}
	got := notices(t, s, bob, "")
	if got.Unread != 1 || got.Notifications[0].Kind != "igloo.admin_message" ||
		got.Notifications[0].Title != "Jane Jones wrote about bobs" || got.Notifications[0].Link != "/igloos/"+id {
		t.Fatalf("Bob's notices = %+v", got)
	}
	var text string
	var delivered bool
	if err := pool.QueryRow(t.Context(), `SELECT details_json->>'text', (details_json->>'delivered')::bool FROM audit_events
		WHERE action = 'igloo.message' AND target_id = $1`, id).Scan(&text, &delivered); err != nil || !delivered || text == "" {
		t.Fatalf("audit: %q %v %v", text, delivered, err)
	}

	// A muted kind is not delivered, and the sender is told.
	if rec := send(s, http.MethodPut, "/api/notifications/kinds/igloo.admin_message", `{"muted":true}`, bob); rec.Code >= 300 {
		t.Fatalf("mute = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, path, `{"text":"Again"}`, jane)
	if got := decode[SendIglooMessage200JSONResponse](t, rec); rec.Code != http.StatusOK || got.Delivered {
		t.Errorf("muted send = %d %s", rec.Code, rec.Body)
	}
}

func repeat(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for range n {
		out = append(out, s...)
	}
	return string(out)
}
