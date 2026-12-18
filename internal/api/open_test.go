package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/workspace"
)

func TestOpenIglooSendsTheOwnerToTheWorkspace(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	var id, short string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status)
		SELECT id, 'alpha', 'running' FROM users WHERE display_name = 'Alice Adams' RETURNING id::text, short_id`).Scan(&id, &short); err != nil {
		t.Fatal(err)
	}
	target := "/api/igloos/" + id + "/open"

	if rec := call(s, http.MethodGet, target); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, target, alice); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "no_workspace_origin") {
		t.Errorf("no origin = %d %s", rec.Code, rec.Body)
	}

	s.workspace = workspace.New(pool, s.identity, workspace.Config{Domain: "ws.firm.example"})
	rec := call(s, http.MethodGet, target, alice)
	if want := "https://" + short + ".ws.firm.example/__iglu/auth?ticket="; rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), want) {
		t.Errorf("open = %d %q, want 303 to %s…", rec.Code, rec.Header().Get("Location"), want)
	}
	if rec := call(s, http.MethodGet, target, dave); rec.Code != http.StatusNotFound {
		t.Errorf("someone else's igloo = %d", rec.Code)
	}
	if _, err := pool.Exec(ctx, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, target, alice); rec.Code != http.StatusNotFound {
		t.Errorf("stopped igloo = %d", rec.Code)
	}
	var opened int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'igloo.open' AND outcome = 'success' AND target_id = $1`, id).Scan(&opened); err != nil || opened != 1 {
		t.Errorf("igloo.open events = %d, %v", opened, err)
	}
}
