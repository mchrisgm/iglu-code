package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/ops"
	"github.com/mchrisgm/iglu-code/internal/status"
)

func TestSecurityFreezesAndLiftsAndEveryoneSeesIt(t *testing.T) {
	s, pool := authServer(t)
	s.ops = ops.New(pool)
	s.statusStore = status.NewStore(pool)
	s.status = status.New(status.Sources{
		Checks: func(context.Context) map[string]error { return map[string]error{"database": nil} },
		Freezes: func(ctx context.Context) ([]string, error) {
			all, err := s.ops.Freezes(ctx)
			var in []string
			for _, f := range all {
				if f.InForce(s.ops.Now()) {
					in = append(in, f.Message)
				}
			}
			return in, err
		},
	})
	harry := signIn(t, s, "microsoft", "harry") // security: ops.freeze
	dave := signIn(t, s, "microsoft", "dave")

	const freezes = "/api/admin/freezes"
	all := `{"scope":"all","message":"Upgrading Proxmox, back by 18:00","reason":"Planned host upgrade"}`
	if rec := send(s, http.MethodPost, freezes, all, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("Dave's freeze = %d", rec.Code)
	}
	for body, field := range map[string]string{
		`{"scope":"all","message":"x","reason":""}`:                                                        "reason",
		`{"scope":"groups","message":"x","reason":"r"}`:                                                    "targets",
		`{"scope":"groups","targets":["00000000-0000-4000-8000-000000000000"],"message":"x","reason":"r"}`: "targets",
		`{"scope":"all","message":"x","reason":"r","eta":"2000-01-01T00:00:00Z"}`:                          "eta",
		`{"scope":"all","message":"` + strings.Repeat("x", 281) + `","reason":"r"}`:                        "message",
	} {
		rec := send(s, http.MethodPost, freezes, body, harry)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"field":"`+field+`"`) {
			t.Errorf("POST %s = %d %s, want 400 on %s", body, rec.Code, rec.Body, field)
		}
	}
	rec := send(s, http.MethodPost, freezes, all, harry)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Harry's freeze = %d %s", rec.Code, rec.Body)
	}
	made := decode[Freeze](t, rec)
	if !made.InForce || made.Reason == nil || *made.Reason != "Planned host upgrade" {
		t.Fatalf("made = %+v", made)
	}

	// Everyone signed in sees it, without the reason; the status page too.
	seen := decode[ListFreezes200JSONResponse](t, call(s, http.MethodGet, "/api/freezes", dave))
	if len(seen.Freezes) != 1 || seen.Freezes[0].Message != "Upgrading Proxmox, back by 18:00" || seen.Freezes[0].Reason != nil || seen.Freezes[0].Targets != nil {
		t.Fatalf("Dave sees %+v", seen)
	}
	if rec := call(s, http.MethodGet, "/api/freezes"); rec.Code != http.StatusUnauthorized {
		t.Errorf("anonymous GET /api/freezes = %d", rec.Code)
	}
	if got := statusOf(t, s); got["workspaces"] != "maintenance" || got["workspaces.message"] != "Upgrading Proxmox, back by 18:00" || got["egress"] != "operational" {
		t.Errorf("status page = %v", got)
	}

	lift := freezes + "/" + made.Id.String() + "/lift"
	if rec := send(s, http.MethodPost, lift, "", harry); rec.Code != http.StatusNoContent {
		t.Fatalf("lift = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, lift, "", harry); rec.Code != http.StatusNotFound {
		t.Errorf("lift again = %d", rec.Code)
	}
	if got := statusOf(t, s); got["workspaces"] != "operational" {
		t.Errorf("after the lift: %v", got)
	}
	var events int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action IN ('ops.freeze', 'ops.freeze_lift')`).Scan(&events); err != nil || events != 2 {
		t.Errorf("audit events = %d %v", events, err)
	}
}
