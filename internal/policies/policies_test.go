package policies

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newService(t *testing.T) (*Service, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := groups.Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := Sync(ctx, pool); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	return New(pool), pool
}

func code(t *testing.T, err error) string {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) {
		t.Fatalf("err = %v, want a Problem", err)
	}
	return p.Code
}

func fields(pairs ...string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for pair := range slices.Chunk(pairs, 2) {
		out[pair[0]] = json.RawMessage(pair[1])
	}
	return out
}

func TestSyncAttachesNoAccessToEveryoneOnce(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Name != NoAccess || !all[0].Builtin || all[0].Kind != Grant || len(all[0].Fields) != 0 || all[0].Attached != 1 {
		t.Fatalf("after Sync = %+v, want only no-access, built in, granting nothing, on Everyone", all)
	}
	// Admins may take no-access off Everyone; a restart does not put it back.
	if _, err := pool.Exec(ctx, `DELETE FROM group_policies`); err != nil {
		t.Fatal(err)
	}
	if err := Sync(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if all, _ = s.List(ctx); len(all) != 1 || all[0].Attached != 0 {
		t.Errorf("after a second Sync = %+v, want no-access still detached", all)
	}
}

func TestSyncRefusesACustomPolicyWithTheBuiltInName(t *testing.T) {
	_, pool := newService(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `DELETE FROM group_policies; DELETE FROM policies; INSERT INTO policies (name, kind) VALUES ('NO-ACCESS', 'grant')`); err != nil {
		t.Fatal(err)
	}
	if err := Sync(ctx, pool); err == nil {
		t.Error("Sync accepted a custom policy named like the built-in one")
	}
}

func TestCreateChangeAndDeleteAPolicy(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	p, err := s.Create(ctx, Draft{Name: " Dev standard ", Description: "For developers.", Kind: Grant,
		Fields: fields("igloos.max_igloos", "3", "network.network_mode", `"allowlist"`)})
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Dev standard" || p.Version != 1 || string(p.Fields["igloos.max_igloos"]) != "3" {
		t.Fatalf("created = %+v", p)
	}
	p, err = s.Change(ctx, p.ID, 1, Draft{Name: "Dev standard", Kind: Restrict, Fields: fields("igloos.max_igloos", "2")})
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != 2 || p.Kind != Restrict || len(p.Fields) != 1 {
		t.Fatalf("changed = %+v", p)
	}
	if _, err := s.Change(ctx, p.ID, 1, Draft{Name: "Dev standard", Kind: Grant}); code(t, err) != "conflict" {
		t.Errorf("a change from an old version: %v", err)
	}
	if err := s.Delete(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, p.ID); code(t, err) != "not_found" {
		t.Errorf("after delete: %v", err)
	}
}

func TestAPolicysFieldsAreCheckedAgainstTheRegistryAndItsKind(t *testing.T) {
	s, _ := newService(t)
	ctx := context.Background()
	for _, c := range []struct {
		name string
		d    Draft
		want string
	}{
		{"no name", Draft{Name: " ", Kind: Grant}, "invalid"},
		{"long name", Draft{Name: string(make([]byte, 81)), Kind: Grant}, "invalid"},
		{"kind", Draft{Name: "a", Kind: "allow"}, "invalid"},
		{"unknown field", Draft{Name: "a", Kind: Grant, Fields: fields("igloos.colour", `"blue"`)}, "invalid_field"},
		{"global only", Draft{Name: "a", Kind: Grant, Fields: fields("admins.min_admins", "3")}, "invalid_field"},
		{"bad value", Draft{Name: "a", Kind: Grant, Fields: fields("igloos.max_igloos", "-1")}, "invalid_field"},
		{"limits in a grant", Draft{Name: "a", Kind: Grant, Fields: fields("data.data_access_restrict", "[]")}, "wrong_kind"},
		{"rules in a restrict", Draft{Name: "a", Kind: Restrict, Fields: fields("data.data_access", "[]")}, "wrong_kind"},
		{"preference in a restrict", Draft{Name: "a", Kind: Restrict, Fields: fields("workspace.default_app", `"vscode"`)}, "wrong_kind"},
		{"defaults in a restrict", Draft{Name: "a", Kind: Restrict, Fields: fields("defaults.dialog", "{}")}, "wrong_kind"},
		{"built-in name", Draft{Name: "No-Access", Kind: Grant}, "name_taken"},
	} {
		if _, err := s.Create(ctx, c.d); err == nil || code(t, err) != c.want {
			t.Errorf("%s: err = %v, want %s", c.name, err, c.want)
		}
	}
}

func TestBuiltInAndAttachedPoliciesAreProtected(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	all, _ := s.List(ctx)
	noAccess := all[0]
	if _, err := s.Change(ctx, noAccess.ID, noAccess.Version, Draft{Name: "x", Kind: Grant}); code(t, err) != "builtin" {
		t.Errorf("changing no-access: %v", err)
	}
	if err := s.Delete(ctx, noAccess.ID); code(t, err) != "builtin" {
		t.Errorf("deleting no-access: %v", err)
	}
	p, err := s.Create(ctx, Draft{Name: "Attached", Kind: Grant})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO group_policies SELECT id, $1::uuid FROM groups`, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, p.ID); code(t, err) != "attached" {
		t.Errorf("deleting an attached policy: %v", err)
	}
	if _, err := s.Create(ctx, Draft{Name: "attached", Kind: Grant}); code(t, err) != "name_taken" {
		t.Errorf("a name taken in another case: %v", err)
	}
}

func TestPoliciesAreAttachedToGroupsAndTakenOff(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	var everyone string
	if err := pool.QueryRow(ctx, `SELECT id::text FROM groups WHERE is_builtin`).Scan(&everyone); err != nil {
		t.Fatal(err)
	}
	dev, err := s.Create(ctx, Draft{Name: "Dev standard", Kind: Grant})
	if err != nil {
		t.Fatal(err)
	}
	ceiling, err := s.Create(ctx, Draft{Name: "Firm ceiling", Kind: Restrict})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // attaching twice is the same as once
		if err := s.Attach(ctx, everyone, dev.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Attach(ctx, everyone, ceiling.ID); err != nil {
		t.Fatal(err)
	}
	names := func() []string {
		t.Helper()
		on, err := s.OfGroup(ctx, everyone)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range on {
			out = append(out, p.Name)
		}
		return out
	}
	if got := names(); !slices.Equal(got, []string{NoAccess, "Dev standard", "Firm ceiling"}) {
		t.Errorf("on Everyone = %v", got)
	}
	if err := s.Detach(ctx, everyone, dev.ID); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{NoAccess, "Firm ceiling"}) {
		t.Errorf("after detaching = %v", got)
	}
	if err := s.Detach(ctx, everyone, dev.ID); code(t, err) != "not_attached" {
		t.Errorf("detaching what is not attached: %v", err)
	}
	const nobody = "00000000-0000-0000-0000-000000000000"
	for _, c := range []struct {
		name          string
		group, policy string
		want          string
	}{
		{"no group", nobody, dev.ID, "group_not_found"},
		{"bad group id", "x", dev.ID, "group_not_found"},
		{"no policy", everyone, nobody, "not_found"},
		{"bad policy id", everyone, "x", "not_found"},
	} {
		if err := s.Attach(ctx, c.group, c.policy); err == nil || code(t, err) != c.want {
			t.Errorf("%s: err = %v, want %s", c.name, err, c.want)
		}
	}
	if _, err := s.OfGroup(ctx, nobody); code(t, err) != "group_not_found" {
		t.Errorf("policies of no group: %v", err)
	}
}
