package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/ops"
)

func TestSecurityStopsEveryIglooAfterTypingTheConfirmation(t *testing.T) {
	ctx := context.Background()
	s, pool := authServer(t)
	s.ops = ops.New(pool)
	s.ops.Audit = s.audit
	halted := make(chan string, 4)
	s.ops.Halt = func(_ context.Context, id, mode string, _ audit.Event) (bool, error) {
		halted <- id + " " + mode
		return true, nil
	}
	harry := signIn(t, s, "microsoft", "harry") // security: ops.emergency_stop
	dave := signIn(t, s, "microsoft", "dave")
	daveID := userID(t, pool, "Dave Diaz")
	var igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, vmid) VALUES ($1, 'daves-box', 'running', 20001) RETURNING id::text`, daveID).Scan(&igloo); err != nil {
		t.Fatal(err)
	}

	const stops = "/api/admin/emergency-stop"
	draft := `{"scope":"all","mode":"hard_stop","reason":"Ransomware on a laptop"`
	if rec := send(s, http.MethodPost, stops+"/preview", draft+`}`, dave); rec.Code != http.StatusForbidden {
		t.Fatalf("Dave's preview = %d", rec.Code)
	}
	preview := decode[PreviewEmergencyStop200JSONResponse](t, send(s, http.MethodPost, stops+"/preview", draft+`}`, harry))
	if preview.Confirm != "STOP ALL" || preview.Igloos != 1 || preview.Owners != 1 {
		t.Fatalf("preview = %+v", preview)
	}
	for body, field := range map[string]string{
		draft + `}`:                      "confirm",
		draft + `,"confirm":"stop all"}`: "confirm",
		`{"scope":"all","mode":"pause","reason":"r","confirm":"STOP ALL"}`:                                                   "mode",
		`{"scope":"users","targets":["00000000-0000-4000-8000-000000000000"],"mode":"hard_stop","reason":"r","confirm":"x"}`: "targets",
	} {
		rec := send(s, http.MethodPost, stops, body, harry)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"field":"`+field+`"`) {
			t.Errorf("POST %s = %d %s, want 400 on %s", body, rec.Code, rec.Body, field)
		}
	}
	rec := send(s, http.MethodPost, stops, draft+`,"confirm":"STOP ALL"}`, harry)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("stop = %d %s", rec.Code, rec.Body)
	}
	stop := decode[EmergencyStop](t, rec)
	if got := <-halted; got != igloo+" hard_stop" {
		t.Errorf("halted %q", got)
	}
	var got EmergencyStop
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if got = decode[EmergencyStop](t, call(s, http.MethodGet, stops+"/"+stop.Id.String(), harry)); got.FinishedAt != nil {
			break
		}
	}
	if got.Done != 1 || got.Remaining != 0 || got.Items == nil || len(*got.Items) != 1 || (*got.Items)[0].Name != "daves-box" {
		t.Fatalf("progress = %+v", got)
	}
	if rec := call(s, http.MethodGet, stops+"/"+stop.Id.String(), dave); rec.Code != http.StatusForbidden {
		t.Errorf("Dave's GET = %d", rec.Code)
	}
	list := decode[ListEmergencyStops200JSONResponse](t, call(s, http.MethodGet, stops, harry))
	if len(list.Stops) != 1 || list.Stops[0].Items != nil {
		t.Errorf("list = %+v", list)
	}

	// The freeze stays on: Dave cannot start anything until it is lifted.
	var owner pgtype.UUID
	_ = owner.Scan(daveID)
	if msg, _ := s.ops.Frozen(ctx, owner, "base"); msg == "" {
		t.Error("no freeze after the stop")
	}
	if rec := send(s, http.MethodPost, stops+"/"+stop.Id.String()+"/restore-network", `{"reason":"all clear"}`, harry); rec.Code != http.StatusConflict {
		t.Errorf("restore after a hard stop = %d", rec.Code)
	}
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'ops.emergency_stop'`).Scan(&events); err != nil || events != 1 {
		t.Errorf("audit events = %d %v", events, err)
	}
}

func TestKillSwitchAndQuarantineDefaultsAreSettings(t *testing.T) {
	s, pool := authServer(t)
	s.ops = ops.New(pool)
	s.ops.Audit, s.ops.Settings = s.audit, s.settings
	s.ops.Halt = func(context.Context, string, string, audit.Event) (bool, error) { return false, nil }
	for k, v := range map[string]string{
		"ops.stop_default_mode": `"network_cut"`, "ops.stop_freeze_message": `"Ring the desk."`, "quarantine.stop_by_default": `true`,
	} {
		if err := s.settings.Set(t.Context(), k, json.RawMessage(v)); err != nil {
			t.Fatal(err)
		}
	}
	harry := signIn(t, s, "microsoft", "harry")
	list := decode[ListEmergencyStops200JSONResponse](t, call(s, http.MethodGet, "/api/admin/emergency-stop", harry))
	if list.DefaultMode != "network_cut" {
		t.Errorf("default mode = %q", list.DefaultMode)
	}
	if q := decode[ListQuarantined200JSONResponse](t, call(s, http.MethodGet, "/api/admin/quarantine", harry)); !q.StopByDefault {
		t.Error("stop_by_default is not passed on")
	}
	rec := send(s, http.MethodPost, "/api/admin/emergency-stop", `{"scope":"all","mode":"hard_stop","reason":"r","confirm":"STOP ALL"}`, harry)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("stop = %d %s", rec.Code, rec.Body)
	}
	freezes, err := s.ops.Freezes(t.Context())
	if err != nil || len(freezes) != 1 || freezes[0].Message != "Ring the desk." {
		t.Errorf("freezes = %+v %v", freezes, err)
	}
}
