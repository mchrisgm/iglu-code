package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/overrides"
	"github.com/mchrisgm/iglu-code/internal/quotas"
)

func TestAnImportPutsBackQuotasBarriersAndOverrides(t *testing.T) {
	s, pool := changeServer(t)
	s.barriers = barriers.New(pool, s.groups)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	signIn(t, s, "microsoft", "nina")
	ctx := t.Context()
	nina, carolID := userID(t, pool, "Nina Nash"), userID(t, pool, "Carol Clark")
	// Barriers need compliance's barriers.manage, in an import too.
	if _, err := pool.Exec(ctx, `INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', $1 FROM roles r WHERE r.name = 'compliance'`, carolID); err != nil {
		t.Fatal(err)
	}
	a, err := s.groups.Create(ctx, groups.Draft{Name: "Advisory", Owners: []string{carolID}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.groups.Create(ctx, groups.Draft{Name: "Trading desk", Owners: []string{carolID}})
	if err != nil {
		t.Fatal(err)
	}
	five := 5
	if _, err := s.quotas.Put(ctx, a.ID, 0, quotas.Limits{RunningIgloos: &five}, carolID); err != nil {
		t.Fatal(err)
	}
	wall, err := s.barriers.Create(ctx, barriers.Draft{Name: "Wall", Mode: barriers.Block, Owner: carolID, Enabled: true, SideA: []string{a.ID}, SideB: []string{b.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.overrides.Put(ctx, nina, 0, overrides.Draft{Fields: map[string]json.RawMessage{"igloos.max_igloos": json.RawMessage(`7`)}, Reason: "Quarter end"}, carolID); err != nil {
		t.Fatal(err)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["groups","barriers","overrides"]}`, carol).Body.Bytes()

	// Since the export: the quota and override went, the barrier was turned off.
	if _, err := s.quotas.Put(ctx, a.ID, 1, quotas.Limits{}, carolID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.barriers.Change(ctx, wall.ID, wall.Version, barriers.Draft{Name: "Wall", Mode: barriers.Block, Owner: carolID, SideA: []string{a.ID}, SideB: []string{b.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := s.overrides.Delete(ctx, nina); err != nil {
		t.Fatal(err)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	rec := propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite"}`, "Put them back", carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s (%v)", rec.Code, rec.Body, v.Problems)
	}
	if q, err := s.quotas.Get(ctx, a.ID); err != nil || q.RunningIgloos == nil || *q.RunningIgloos != 5 {
		t.Errorf("quotas = %+v, %v", q, err)
	}
	if got, err := s.barriers.Get(ctx, wall.ID); err != nil || !got.Enabled {
		t.Errorf("barrier = %+v, %v", got, err)
	}
	if o, err := s.overrides.Get(ctx, nina); err != nil || string(o.Fields["igloos.max_igloos"]) != "7" || o.Reason != "Quarter end" {
		t.Errorf("override = %+v, %v", o, err)
	}
	v = decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	for _, o := range v.Objects {
		if o.Action != "unchanged" {
			t.Errorf("after the import %s = %s", o.Path, o.Action)
		}
	}
}
