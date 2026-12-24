package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestHelpdeskQuarantinesSecurityReleasesAndTheHoldNeedsASecondAdmin(t *testing.T) {
	ctx := context.Background()
	s, pool := changeServer(t)
	fake := proxmox.NewFake(9000)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-x"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk: igloos.control
	harry := signIn(t, s, "microsoft", "harry") // security: igloos.quarantine, igloos.legal_hold
	carol := signIn(t, s, "microsoft", "carol") // admin
	dave := signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "alice")
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, vmid, node)
		SELECT id, 'alpha', 'stopped', 20001, $1 FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`, proxmox.FakeNode).Scan(&id); err != nil {
		t.Fatal(err)
	}
	base := "/api/admin/igloos/" + id

	if rec := send(s, http.MethodPost, base+"/quarantine", `{"reason":"Odd traffic"}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("Dave = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, base+"/quarantine", `{"reason":" "}`, jane); rec.Code != http.StatusBadRequest {
		t.Errorf("no reason = %d", rec.Code)
	}
	rec := send(s, http.MethodPost, base+"/quarantine", `{"reason":"Odd traffic"}`, jane)
	if rec.Code != http.StatusOK {
		t.Fatalf("Jane's quarantine = %d %s", rec.Code, rec.Body)
	}
	q := decode[QuarantinedIgloo](t, rec)
	if !q.LegalHold || q.Was != "stopped" || len(q.Snapshots) != 1 || q.OwnerName != "Alice Adams" {
		t.Errorf("quarantined = %+v", q)
	}
	list := decode[ListQuarantined200JSONResponse](t, call(s, http.MethodGet, "/api/admin/quarantine", jane))
	if len(list.Igloos) != 1 {
		t.Errorf("list = %+v", list)
	}
	if rec := send(s, http.MethodPost, base+"/release", `{"reason":"ok"}`, jane); rec.Code != http.StatusForbidden {
		t.Errorf("helpdesk release = %d", rec.Code)
	}
	if rec := send(s, http.MethodPut, base+"/quota-exclusion", `{"excluded":true}`, harry); rec.Code != http.StatusNoContent {
		t.Errorf("exclude = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, base+"/destroy", `{"reason":"done","confirm":"alpha"}`, harry); rec.Code != http.StatusConflict {
		t.Errorf("destroy on hold = %d %s", rec.Code, rec.Body)
	}
	// Removing the hold waits for a second admin even with approval off.
	if rec := propose(s, http.MethodDelete, base+"/legal-hold", "", "", harry); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("remove without a reason = %d %s", rec.Code, rec.Body)
	}
	if rec := emergency(s, http.MethodDelete, base+"/legal-hold", "", "Now", carol); rec.Code != http.StatusForbidden {
		t.Errorf("remove as an emergency = %d %s", rec.Code, rec.Body)
	}
	if rec := propose(s, http.MethodDelete, base+"/legal-hold", "", "Case closed", harry); rec.Code != http.StatusAccepted {
		t.Errorf("remove = %d %s", rec.Code, rec.Body)
	}
	if ig, _ := s.igloos.Get(ctx, id); !ig.LegalHold {
		t.Error("the hold went without a second admin")
	}
	if rec := send(s, http.MethodPost, base+"/release", `{"reason":"False positive"}`, harry); rec.Code != http.StatusNoContent {
		t.Fatalf("release = %d %s", rec.Code, rec.Body)
	}
	if ig, _ := s.igloos.Get(ctx, id); ig.Status != "saved" {
		t.Errorf("after release: %s", ig.Status)
	}
	if rec := send(s, http.MethodPost, base+"/release", `{"reason":"again"}`, harry); rec.Code != http.StatusConflict {
		t.Errorf("release twice = %d", rec.Code)
	}
}

func TestAnIglooBeingDeletedCannotBePutOnHold(t *testing.T) {
	s, pool := changeServer(t)
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	harry := signIn(t, s, "microsoft", "harry")
	var id string
	if err := pool.QueryRow(t.Context(), `INSERT INTO igloos (owner_id, name, status) SELECT id, 'going', 'deleting' FROM users WHERE display_name LIKE 'Harry%' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPut, "/api/admin/igloos/"+id+"/legal-hold", `{"reason":"Case 7"}`, harry); rec.Code != http.StatusConflict {
		t.Errorf("hold = %d %s", rec.Code, rec.Body)
	}
}
