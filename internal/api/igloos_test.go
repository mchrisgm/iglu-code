package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

func TestOrphanContainersAreListedForClusterAdmins(t *testing.T) {
	s, pool := authServer(t)
	const path = "/api/admin/igloos/orphans"
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor: no cluster.manage

	// Before Proxmox is connected the list is empty.
	if rec := call(s, http.MethodGet, path, carol); rec.Code != http.StatusOK || len(decode[struct{ Orphans []IglooOrphan }](t, rec).Orphans) != 0 {
		t.Fatalf("not connected: %d %s", rec.Code, rec.Body)
	}

	s.igloos = igloos.New(pool, proxmox.NewFake(), nil, nil, 20000, 29999)
	if _, err := pool.Exec(context.Background(), "INSERT INTO igloo_orphans (vmid, node, name, tags) VALUES (20007, 'pve1', 'iglu-old', 'iglu;iglu-0badf00d')"); err != nil {
		t.Fatal(err)
	}
	rec := call(s, http.MethodGet, path, carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	got := decode[struct{ Orphans []IglooOrphan }](t, rec).Orphans
	if len(got) != 1 || got[0].Vmid != 20007 || got[0].Node != "pve1" || got[0].Name != "iglu-old" || got[0].Tags != "iglu;iglu-0badf00d" || got[0].FirstSeen.IsZero() {
		t.Errorf("orphans = %+v", got)
	}
	if rec := call(s, http.MethodGet, path, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor got %d", rec.Code)
	}
}

// sendKeyed sends a POST with an Idempotency-Key, as a browser on the Iglu
// origin would.
func sendKeyed(s *Server, target, key string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, nil)
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Idempotency-Key", key)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// settled waits for an igloo to leave a transitional status.
func settled(t *testing.T, pool *pgxpool.Pool, id, from string) string {
	t.Helper()
	var status string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := pool.QueryRow(t.Context(), "SELECT status FROM igloos WHERE id = $1", id).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status != from {
			return status
		}
	}
	t.Fatalf("the igloo is still %s", status)
	return ""
}

func TestIglooActionsAreForTheOwnerAndWhoeverControlsIgloos(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave") // no role
	erin := signIn(t, s, "microsoft", "erin") // auditor: igloos.read_all
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: igloos.control

	fake := proxmox.NewFake(9000)
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-alpha"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		_, err = fake.Start(ctx, proxmox.FakeNode, 20001)
	}
	var id string
	if err == nil {
		err = pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, node, vmid)
			SELECT id, 'alpha', 'running', $1, 20001 FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`, proxmox.FakeNode).Scan(&id)
	}
	if err != nil {
		t.Fatal(err)
	}

	if got := decode[struct{ Igloos []Igloo }](t, call(s, http.MethodGet, "/api/igloos", alice)).Igloos; len(got) != 1 || got[0].Name != "alpha" || got[0].Status != IglooStatusRunning {
		t.Errorf("Alice's igloos %+v", got)
	}
	if got := decode[struct{ Igloos []Igloo }](t, call(s, http.MethodGet, "/api/igloos", dave)).Igloos; len(got) != 0 {
		t.Errorf("Dave sees %+v", got)
	}
	for who, want := range map[*http.Cookie]int{alice: 200, erin: 200, jane: 200, dave: 404} {
		if rec := call(s, http.MethodGet, "/api/igloos/"+id, who); rec.Code != want {
			t.Errorf("GET as %s = %d, want %d", who.Value[:4], rec.Code, want)
		}
	}
	if rec := call(s, http.MethodGet, "/api/igloos/"+id); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}

	refresh := "/api/igloos/" + id + "/refresh-secrets"
	if rec := call(s, http.MethodPost, refresh, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave refreshing secrets = %d", rec.Code)
	}
	if rec := call(s, http.MethodPost, refresh, alice); rec.Code != http.StatusAccepted {
		t.Errorf("Alice refreshing secrets = %d %s", rec.Code, rec.Body)
	}

	pins := "/api/igloos/" + id + "/languages/refresh"
	if rec := call(s, http.MethodPost, pins, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave checking pins = %d", rec.Code)
	}
	if rec := call(s, http.MethodPost, pins, erin); rec.Code != http.StatusForbidden {
		t.Errorf("Erin checking pins = %d", rec.Code)
	}

	stop := "/api/igloos/" + id + "/stop"
	if rec := call(s, http.MethodPost, stop, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave stopping = %d", rec.Code)
	}
	if rec := call(s, http.MethodPost, stop, erin); rec.Code != http.StatusForbidden {
		t.Errorf("Erin stopping = %d %s", rec.Code, rec.Body)
	}
	if rec := sendKeyed(s, stop, "has space", alice); rec.Code != http.StatusBadRequest {
		t.Errorf("a bad key = %d", rec.Code)
	}

	first := sendKeyed(s, stop, "stop-1", alice)
	if first.Code != http.StatusAccepted || decode[Igloo](t, first).Status != IglooStatusStopping {
		t.Fatalf("Alice stopping = %d %s", first.Code, first.Body)
	}
	if status := settled(t, pool, id, "stopping"); status != "stopped" {
		t.Fatalf("after the stop: %s", status)
	}
	if rec := call(s, http.MethodPost, "/api/igloos/"+id+"/restart", alice); rec.Code != http.StatusConflict {
		t.Errorf("restarting a stopped igloo = %d %s", rec.Code, rec.Body)
	}
	// Patch now (spec §12.7) needs a running igloo, and is the owner's or a controller's.
	if rec := call(s, http.MethodPost, "/api/igloos/"+id+"/patch", alice); rec.Code != http.StatusConflict {
		t.Errorf("patching a stopped igloo = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodPost, "/api/igloos/"+id+"/patch", dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave patching = %d %s", rec.Code, rec.Body)
	}
	// Move to new template (spec §12.7) is the owner's alone, from a running igloo.
	move := "/api/igloos/" + id + "/move"
	for who, want := range map[*http.Cookie]int{dave: http.StatusNotFound, jane: http.StatusForbidden, alice: http.StatusConflict} {
		if rec := sendJSONKeyed(s, move, "", `{"name":"alpha-2"}`, who); rec.Code != want {
			t.Errorf("moving as %s = %d %s, want %d", who.Value[:4], rec.Code, rec.Body, want)
		}
	}
	if rec := sendJSONKeyed(s, move, "", `{}`, alice); rec.Code != http.StatusBadRequest {
		t.Errorf("a move with no name = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodPost, refresh, alice); rec.Code != http.StatusConflict {
		t.Errorf("refreshing a stopped igloo's secrets = %d %s", rec.Code, rec.Body)
	}
	again := sendKeyed(s, stop, "stop-1", alice)
	if again.Code != http.StatusAccepted || again.Body.String() != first.Body.String() {
		t.Errorf("the repeat = %d %s, want the first answer", again.Code, again.Body)
	}
	if rec := sendKeyed(s, "/api/igloos/"+id+"/start", "stop-1", alice); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("the key reused for a start = %d", rec.Code)
	}

	// Starting someone else's igloo is an admin action: it needs a fresh sign-in.
	start := "/api/igloos/" + id + "/start"
	if _, err := pool.Exec(ctx, `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodPost, start, jane); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "step_up_required" {
		t.Errorf("Jane, signed in long ago = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}
	// Within the owner's running limit only.
	if rec := call(s, http.MethodPost, start, jane); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "running_limit" {
		t.Errorf("Jane starting, Alice may run none = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant', '{"igloos.max_running_igloos": 1}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodPost, start, jane); rec.Code != http.StatusAccepted {
		t.Errorf("Jane starting = %d %s", rec.Code, rec.Body)
	}
	// The igloo has no agent credentials, so the start ends in error.
	settled(t, pool, id, "starting")

	var stops, starts int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE action = 'igloo.stop'),
		count(*) FILTER (WHERE action = 'igloo.start') FROM audit_events WHERE outcome = 'success'`).Scan(&stops, &starts); err != nil {
		t.Fatal(err)
	}
	if stops != 1 || starts != 1 {
		t.Errorf("audit: %d stops, %d starts", stops, starts)
	}
}

func sendJSONKeyed(s *Server, target, key, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestSavePointsThroughTheAPI(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	fake := proxmox.NewFake(9000)
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-alpha"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		_, err = fake.Snapshot(ctx, proxmox.FakeNode, 20001, "base", "first configure")
	}
	var id string
	if err == nil {
		err = pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, node, vmid)
			SELECT id, 'alpha', 'stopped', $1, 20001 FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`, proxmox.FakeNode).Scan(&id)
	}
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/igloos/" + id

	list := func() []SavePoint {
		t.Helper()
		rec := call(s, http.MethodGet, base+"/save-points", alice)
		if rec.Code != http.StatusOK {
			t.Fatalf("list = %d %s", rec.Code, rec.Body)
		}
		return decode[struct {
			SavePoints []SavePoint `json:"save_points"`
		}](t, rec).SavePoints
	}
	if got := list(); len(got) != 1 || got[0].Name != "base" || got[0].Kind != SavePointKindBase || got[0].Note != "first configure" || got[0].TakenAt == nil {
		t.Errorf("save points %+v", got)
	}
	if rec := call(s, http.MethodGet, base+"/save-points", dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave listing = %d", rec.Code)
	}

	// The policy allows no named save points until an admin says so.
	if rec := sendJSONKeyed(s, base+"/snapshot", "", `{"note":"x"}`, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "save_points_full" {
		t.Errorf("a save with none allowed = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('saving.save_points_max', '3')
		ON CONFLICT (key) DO UPDATE SET value_json = EXCLUDED.value_json`); err != nil {
		t.Fatal(err)
	}
	s.entitlements = entitlements.NewService(pool, settings.New(pool))
	if rec := sendJSONKeyed(s, base+"/snapshot", "", `{"note":"line\nbreak"}`, alice); rec.Code != http.StatusBadRequest {
		t.Errorf("a note with a line break = %d", rec.Code)
	}
	if rec := sendJSONKeyed(s, base+"/snapshot", "snap-1", `{"note":"before the refactor"}`, alice); rec.Code != http.StatusAccepted {
		t.Fatalf("snapshot = %d %s", rec.Code, rec.Body)
	}
	settled(t, pool, id, "saving")
	got := list()
	if len(got) != 2 || got[1].Kind != SavePointKindSave || got[1].Note != "before the refactor" {
		t.Fatalf("after the snapshot %+v", got)
	}

	// Reset asks for confirmation, naming what goes; then it goes.
	rec := sendJSONKeyed(s, base+"/reset", "reset-1", `{}`, alice)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an unconfirmed reset = %d %s", rec.Code, rec.Body)
	}
	if e := decode[Error](t, rec); e.Error != "confirmation_required" || e.Details == nil || fmt.Sprint((*e.Details)["discards"]) != "["+got[1].Name+"]" {
		t.Errorf("unconfirmed: %+v", e)
	}
	if rec := sendJSONKeyed(s, base+"/reset", "reset-1", `{"confirm":true}`, alice); rec.Code != http.StatusAccepted {
		t.Fatalf("a confirmed reset with the same key = %d %s", rec.Code, rec.Body)
	}
	settled(t, pool, id, "restoring")
	if got := list(); len(got) != 1 || got[0].Name != "base" {
		t.Errorf("after the reset %+v", got)
	}
	if rec := sendJSONKeyed(s, base+"/restore", "", `{"name":"save-none","confirm":true}`, alice); rec.Code != http.StatusNotFound || decode[Error](t, rec).Error != "no_save_point" {
		t.Errorf("restoring nothing = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodDelete, base+"/save-points/base", alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "kept" {
		t.Errorf("deleting base = %d %s", rec.Code, rec.Body)
	}
}

// The switches Save points and Reset are on unless a policy, or the igloo's own
// settings, turn them off, and then they hold (spec §5.4, §12.6).
func TestThePolicySwitchesSavePointsAndResetOff(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.entitlements = entitlements.NewService(pool, settings.New(pool))
	var id string
	if err := pool.QueryRow(ctx, `WITH m AS (INSERT INTO settings (key, value_json) VALUES ('saving.save_points_max', '3'))
		INSERT INTO igloos (owner_id, name, status) SELECT id, 'alpha', 'saved' FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
		s.entitlements = entitlements.NewService(pool, settings.New(pool))
	}
	may := func(want bool) {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/igloos/"+id+"/save-points", alice)
		if got := decode[ListSavePoints200JSONResponse](t, rec); got.MayRestore != want || got.MayReset != want {
			t.Errorf("the list says restore %t, reset %t; want %t", got.MayRestore, got.MayReset, want)
		}
		for path, off := range map[string]string{"snapshot": "save_points_off", "restore": "save_points_off", "reset": "reset_off"} {
			rec := sendJSONKeyed(s, "/api/igloos/"+id+"/"+path, "", `{"name":"auto-20261224-090000"}`, alice)
			if refused := rec.Code == http.StatusForbidden && decode[Error](t, rec).Error == off; refused == want {
				t.Errorf("%s = %d %s; want it allowed: %t", path, rec.Code, rec.Body, want)
			}
		}
	}
	may(true)
	exec(`UPDATE igloos SET settings_json = '{"features.snapshots": false, "features.reset": false}'`)
	may(false)
	exec(`UPDATE igloos SET settings_json = '{"features.snapshots": true, "features.reset": true}'`)
	may(true)
	exec(`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('No way back', 'restrict', '{"features.snapshots": false, "features.reset": false}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`)
	may(false)
}

func TestDeletingAnIglooNeedsItsNameTyped(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: igloos.control, not igloos.delete_any
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status)
		SELECT id, 'alpha', 'stopped' FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	target := "/api/igloos/" + id
	if rec := call(s, http.MethodDelete, target+"?confirm=alpha", jane); rec.Code != http.StatusForbidden {
		t.Errorf("Jane deleting = %d %s", rec.Code, rec.Body)
	}
	for _, q := range []string{"", "?confirm=beta"} {
		if rec := call(s, http.MethodDelete, target+q, alice); rec.Code != http.StatusBadRequest || decode[Error](t, rec).Error != "confirmation_required" {
			t.Errorf("DELETE %q = %d %s", q, rec.Code, rec.Body)
		}
	}
	if rec := call(s, http.MethodDelete, target+"?confirm=alpha", alice); rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Status != IglooStatusDeleting {
		t.Fatalf("DELETE = %d %s", rec.Code, rec.Body)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if rec := call(s, http.MethodGet, target, alice); rec.Code == http.StatusNotFound {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the igloo is still there")
		}
	}
}

func TestFinishWorkThroughTheAPI(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	fake := proxmox.NewFake(9000)
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-alpha"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		upid, err = fake.Start(ctx, proxmox.FakeNode, 20001)
	}
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	var id string
	if err == nil {
		err = pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, node, vmid)
			SELECT id, 'alpha', 'running', $1, 20001 FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`, proxmox.FakeNode).Scan(&id)
	}
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/igloos/" + id

	// An agent that cannot be reached tells nothing either way.
	rec := call(s, http.MethodGet, base+"/unsaved-work", alice)
	if got := decode[UnsavedWork](t, rec); rec.Code != http.StatusOK || got.Checked || len(got.Repos) != 0 {
		t.Errorf("unsaved work = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, base+"/unsaved-work", dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave asking = %d", rec.Code)
	}
	if rec := sendJSONKeyed(s, base+"/finish", "", `{"note":"line\nbreak"}`, alice); rec.Code != http.StatusBadRequest {
		t.Errorf("a note with a line break = %d", rec.Code)
	}
	if rec := sendJSONKeyed(s, base+"/finish", "", `{}`, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave finishing = %d", rec.Code)
	}
	rec = sendJSONKeyed(s, base+"/finish", "finish-1", `{"note":"end of day"}`, alice)
	if rec.Code != http.StatusAccepted || decode[Igloo](t, rec).Status != IglooStatusSaving {
		t.Fatalf("finish = %d %s", rec.Code, rec.Body)
	}
	if got := settled(t, pool, id, "saving"); got != "saved" {
		t.Fatalf("after finishing the igloo is %s", got)
	}
	rec = call(s, http.MethodGet, base+"/save-points", alice)
	points := decode[struct {
		SavePoints []SavePoint `json:"save_points"`
	}](t, rec).SavePoints
	if len(points) != 1 || points[0].Kind != SavePointKindAuto || points[0].Note != "end of day" {
		t.Errorf("save points after finishing with none named allowed: %+v", points)
	}
	if rec := sendJSONKeyed(s, base+"/finish", "", `{}`, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "busy" {
		t.Errorf("finishing a saved igloo = %d %s", rec.Code, rec.Body)
	}
	// Restoring a saved igloo resumes it from that save point, within the running limit.
	resume := `{"name":"` + points[0].Name + `","confirm":true}`
	if rec := sendJSONKeyed(s, base+"/restore", "", resume, alice); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "running_limit" {
		t.Errorf("resuming with no running igloos allowed = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(ctx, `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant', '{"igloos.max_running_igloos": 1}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	if rec := sendJSONKeyed(s, base+"/restore", "resume-1", resume, alice); rec.Code != http.StatusAccepted {
		t.Fatalf("resuming from %s = %d %s", points[0].Name, rec.Code, rec.Body)
	}
	// The igloo has no agent credentials, so the resume ends in error once restored.
	settled(t, pool, id, "restoring")
	var resumed int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'igloo.restore' AND outcome = 'success'`).Scan(&resumed); err != nil || resumed != 1 {
		t.Errorf("resumes audited: %d, %v", resumed, err)
	}
}
