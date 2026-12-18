package api

import (
	"context"
	"net/http"
	"testing"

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
