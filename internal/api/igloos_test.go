package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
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
