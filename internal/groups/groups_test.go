package groups

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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
	if err := Sync(ctx, pool); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	return New(pool), pool
}

// person adds a user and returns their id.
func person(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// code is the Problem code of err, or the error's text when it is not one.
func code(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.Code
	}
	if err == nil {
		return ""
	}
	return "error: " + err.Error()
}

func must(t *testing.T) func(Group, error) Group {
	return func(g Group, err error) Group {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
}

func names(refs []Ref) []string {
	out := []string{}
	for _, r := range refs {
		out = append(out, r.Name)
	}
	return out
}

func TestEveryoneExistsFromTheStartAndOnlyOnce(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	if err := Sync(ctx, pool); err != nil {
		t.Fatalf("second Sync: %v", err)
	}
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Name != "Everyone" || !all[0].Builtin || len(all[0].Owners) != 0 || all[0].Description == "" {
		t.Fatalf("groups = %+v", all)
	}
	// A built-in group stays as it ships.
	owner := person(t, pool, "Olga Owner")
	if _, err := s.Change(ctx, all[0].ID, all[0].Version, Draft{Name: "All", Owners: []string{owner}}); code(err) != "builtin" {
		t.Errorf("change Everyone = %v", err)
	}
	if err := s.Delete(ctx, all[0].ID); code(err) != "builtin" {
		t.Errorf("delete Everyone = %v", err)
	}
	// Everyone already holds every person, so nesting it means nothing.
	if _, err := s.Create(ctx, Draft{Name: "Staff", Owners: []string{owner}, Parents: []string{all[0].ID}}); code(err) != "builtin_parent" {
		t.Errorf("Everyone as a parent = %v", err)
	}
	// A custom group cannot take its name, however it is spelled.
	if _, err := s.Create(ctx, Draft{Name: "everyone", Owners: []string{owner}}); code(err) != "name_taken" {
		t.Errorf("a second everyone = %v", err)
	}
}

func TestAGroupNeedsANameAndAnOwner(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	olga, omar := person(t, pool, "Olga Owner"), person(t, pool, "Omar Owner")

	g := must(t)(s.Create(ctx, Draft{Name: "  Quant Developers ", Description: " Desk quants ", CostCentre: " CC-700 ", Owners: []string{omar, olga, olga}}))
	if g.Name != "Quant Developers" || g.Description != "Desk quants" || g.CostCentre != "CC-700" || g.Builtin || g.Version != 1 {
		t.Errorf("created = %+v", g)
	}
	if got := names(g.Owners); !slices.Equal(got, []string{"Olga Owner", "Omar Owner"}) {
		t.Errorf("owners = %v", got)
	}
	read := must(t)(s.Get(ctx, g.ID))
	if read.Name != g.Name || len(read.Owners) != 2 || read.Owners[0].ID != olga {
		t.Errorf("read back = %+v", read)
	}

	for name, tc := range map[string]struct {
		d    Draft
		want string
	}{
		"no name":            {Draft{Name: "  ", Owners: []string{olga}}, "invalid"},
		"a name too long":    {Draft{Name: strings.Repeat("n", 81), Owners: []string{olga}}, "invalid"},
		"a name on 2 lines":  {Draft{Name: "Quant\nDevs", Owners: []string{olga}}, "invalid"},
		"a long description": {Draft{Name: "Ops", Description: strings.Repeat("d", 501), Owners: []string{olga}}, "invalid"},
		"a long cost centre": {Draft{Name: "Ops", CostCentre: strings.Repeat("c", 65), Owners: []string{olga}}, "invalid"},
		"no owner":           {Draft{Name: "Ops"}, "no_owner"},
		"an unknown owner":   {Draft{Name: "Ops", Owners: []string{"00000000-0000-4000-8000-000000000000"}}, "unknown_owner"},
		"an owner not an id": {Draft{Name: "Ops", Owners: []string{"olga"}}, "unknown_owner"},
		"the same name":      {Draft{Name: "quant developers", Owners: []string{olga}}, "name_taken"},
		"an unknown parent":  {Draft{Name: "Ops", Owners: []string{olga}, Parents: []string{"00000000-0000-4000-8000-000000000000"}}, "unknown_parent"},
		"a parent not an id": {Draft{Name: "Ops", Owners: []string{olga}, Parents: []string{"staff"}}, "unknown_parent"},
	} {
		if _, err := s.Create(ctx, tc.d); code(err) != tc.want {
			t.Errorf("%s: %v, want %s", name, err, tc.want)
		}
	}
	// Nothing of a refused group was kept.
	if all, _ := s.List(ctx); len(all) != 2 {
		t.Errorf("%d groups, want Everyone and one more", len(all))
	}
	// A name of 80 characters is the longest.
	if _, err := s.Create(ctx, Draft{Name: strings.Repeat("n", 80), Owners: []string{olga}}); err != nil {
		t.Errorf("80 characters: %v", err)
	}
	// An owner cannot be deleted from under their group.
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, olga); err == nil {
		t.Error("an owner was deleted")
	}
}

func TestGroupsNestWithoutCyclesFiveDeep(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	owner := []string{person(t, pool, "Olga Owner")}

	staff := must(t)(s.Create(ctx, Draft{Name: "All Staff", Owners: owner}))
	tech := must(t)(s.Create(ctx, Draft{Name: "Technology", Owners: owner, Parents: []string{staff.ID}}))
	risk := must(t)(s.Create(ctx, Draft{Name: "Risk", Owners: owner, Parents: []string{staff.ID}}))
	// More than one parent is fine.
	quants := must(t)(s.Create(ctx, Draft{Name: "Quant Developers", Owners: owner, Parents: []string{tech.ID, risk.ID, tech.ID}}))
	if got := names(quants.Parents); !slices.Equal(got, []string{"Risk", "Technology"}) {
		t.Errorf("parents = %v", got)
	}
	if got := names(must(t)(s.Get(ctx, staff.ID)).Children); !slices.Equal(got, []string{"Risk", "Technology"}) {
		t.Errorf("children of All Staff = %v", got)
	}

	// A group cannot be its own parent or its own ancestor; the message names the loop.
	draft := func(g Group, parents ...string) Draft {
		return Draft{Name: g.Name, Owners: owner, Parents: parents}
	}
	if _, err := s.Change(ctx, staff.ID, staff.Version, draft(staff, staff.ID)); code(err) != "cycle" {
		t.Errorf("own parent = %v", err)
	}
	_, err := s.Change(ctx, staff.ID, staff.Version, draft(staff, quants.ID))
	if code(err) != "cycle" || !strings.Contains(err.Error(), "All Staff → Quant Developers → ") || !strings.HasSuffix(err.Error(), "→ All Staff.") {
		t.Errorf("own ancestor = %v", err)
	}
	if got := must(t)(s.Get(ctx, staff.ID)); len(got.Parents) != 0 || got.Version != staff.Version {
		t.Errorf("a refused change was kept: %+v", got)
	}

	// All Staff → Technology → Quant Developers → Rates → Swaps is five groups, the deepest chain.
	rates := must(t)(s.Create(ctx, Draft{Name: "Rates", Owners: owner, Parents: []string{quants.ID}}))
	swaps := must(t)(s.Create(ctx, Draft{Name: "Swaps", Owners: owner, Parents: []string{rates.ID}}))
	if _, err := s.Create(ctx, Draft{Name: "Vanilla Swaps", Owners: owner, Parents: []string{swaps.ID}}); code(err) != "too_deep" {
		t.Errorf("a sixth level below = %v", err)
	}
	// The chain is as deep counted from above: a new parent on top is a sixth level too.
	firm := must(t)(s.Create(ctx, Draft{Name: "Firm", Owners: owner}))
	if _, err := s.Change(ctx, staff.ID, staff.Version, draft(staff, firm.ID)); code(err) != "too_deep" {
		t.Errorf("a sixth level above = %v", err)
	}
	// Beside the chain there is room.
	if _, err := s.Create(ctx, Draft{Name: "Options", Owners: owner, Parents: []string{rates.ID}}); err != nil {
		t.Errorf("a sibling at the fifth level: %v", err)
	}

	// The list starts with Everyone and goes on by name, whatever the case.
	must(t)(s.Create(ctx, Draft{Name: "alpha desk", Owners: owner}))
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range all {
		got = append(got, g.Name)
	}
	want := []string{"Everyone", "All Staff", "alpha desk", "Firm", "Options", "Quant Developers", "Rates", "Risk", "Swaps", "Technology"}
	if !slices.Equal(got, want) {
		t.Errorf("list = %v, want %v", got, want)
	}
}

func TestAGroupIsChangedByVersionAndDeletedWhenNothingHangsBelow(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	olga, omar := person(t, pool, "Olga Owner"), person(t, pool, "Omar Owner")
	staff := must(t)(s.Create(ctx, Draft{Name: "All Staff", Owners: []string{olga}}))
	tech := must(t)(s.Create(ctx, Draft{Name: "Technology", Description: "Builders", CostCentre: "CC-1", Owners: []string{olga}, Parents: []string{staff.ID}}))

	changed := must(t)(s.Change(ctx, tech.ID, tech.Version, Draft{Name: "Engineering", Owners: []string{omar}}))
	if changed.Name != "Engineering" || changed.Description != "" || changed.CostCentre != "" || changed.Version != 2 || len(changed.Parents) != 0 {
		t.Errorf("changed = %+v", changed)
	}
	if got := names(changed.Owners); !slices.Equal(got, []string{"Omar Owner"}) {
		t.Errorf("owners = %v", got)
	}
	// Someone who read the group before that change does not write over it.
	if _, err := s.Change(ctx, tech.ID, tech.Version, Draft{Name: "Tech", Owners: []string{olga}}); code(err) != "conflict" {
		t.Errorf("stale version = %v", err)
	}
	// Keeping its own name is not a clash; taking another group's is.
	if _, err := s.Change(ctx, tech.ID, 2, Draft{Name: "ENGINEERING", Owners: []string{omar}}); err != nil {
		t.Errorf("own name respelled: %v", err)
	}
	if _, err := s.Change(ctx, tech.ID, 3, Draft{Name: "all staff", Owners: []string{omar}}); code(err) != "name_taken" {
		t.Errorf("another group's name = %v", err)
	}
	if _, err := s.Change(ctx, tech.ID, 3, Draft{Name: "Engineering"}); code(err) != "no_owner" {
		t.Errorf("no owner = %v", err)
	}
	for _, id := range []string{"00000000-0000-4000-8000-000000000000", "nope"} {
		if _, err := s.Change(ctx, id, 1, Draft{Name: "X", Owners: []string{olga}}); code(err) != "not_found" {
			t.Errorf("change %s = %v", id, err)
		}
		if _, err := s.Get(ctx, id); code(err) != "not_found" {
			t.Errorf("get %s = %v", id, err)
		}
		if err := s.Delete(ctx, id); code(err) != "not_found" {
			t.Errorf("delete %s = %v", id, err)
		}
	}

	// A group with groups below it stays until they are moved or deleted.
	child := must(t)(s.Create(ctx, Draft{Name: "Platform", Owners: []string{olga}, Parents: []string{tech.ID}}))
	if err := s.Delete(ctx, tech.ID); code(err) != "has_children" {
		t.Errorf("delete a parent = %v", err)
	}
	if err := s.Delete(ctx, child.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	// A group that a role is given to stays until the role is taken away:
	// nothing else would clear the assignment.
	if _, err := pool.Exec(ctx, `WITH r AS (INSERT INTO roles (name) VALUES ('desk') RETURNING id)
		INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'iglu_group', $1 FROM r`, tech.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, tech.ID); code(err) != "has_roles" {
		t.Errorf("delete a group that holds a role = %v", err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM role_assignments WHERE principal_id = $1", tech.ID); err != nil {
		t.Fatal(err)
	}
	// A group that is a data source's barrier side stays too: the source
	// names it without a foreign key, and without it has no side (§5.9).
	if _, err := pool.Exec(ctx, `INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable, barrier_side)
		VALUES ('trades', 'Trades', 'postgres', 'uat', 'internal', '{service}', true, $1)`, tech.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, tech.ID); code(err) != "is_side" {
		t.Errorf("delete a group that is a data source's side = %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE data_sources SET barrier_side = ''"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, tech.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	all, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Everyone first, then by name.
	var got []string
	for _, g := range all {
		got = append(got, g.Name)
	}
	if !slices.Equal(got, []string{"Everyone", "All Staff"}) {
		t.Errorf("groups = %v", got)
	}
	// Its owner is free again.
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, omar); err != nil {
		t.Errorf("delete a former owner: %v", err)
	}
}

// meanwhile runs after once, when the first query is through.
type meanwhile struct {
	store.DBTX
	after func()
}

func (m *meanwhile) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := m.DBTX.Query(ctx, sql, args...)
	if after := m.after; after != nil {
		m.after = nil
		after()
	}
	return rows, err
}

// It used to end the whole server, when a stream checked its reader again.
func TestAGroupMadeWhileTheGroupsAreRead(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	owner := person(t, pool, "Ada")
	desk := must(t)(s.Create(ctx, Draft{Name: "Desk", Owners: []string{owner}}))
	all, err := load(ctx, store.New(&meanwhile{pool, func() {
		must(t)(s.Create(ctx, Draft{Name: "New", Owners: []string{owner}, Parents: []string{desk.ID}}))
	}}))
	if err != nil || len(all) != 2 || len(all[desk.ID].Owners) != 1 || len(all[desk.ID].Children) != 0 {
		t.Errorf("read %v, %v; want the groups as they were before", all, err)
	}
	if all, err = load(ctx, store.New(pool)); err != nil || len(all) != 3 || len(all[desk.ID].Children) != 1 {
		t.Errorf("the next read has %v, %v", all, err)
	}
}

func TestACustomGroupCannotHoldABuiltInName(t *testing.T) {
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO groups (name, description) VALUES ('everyone', 'Ours')`); err != nil {
		t.Fatal(err)
	}
	if err := Sync(ctx, pool); err == nil || !strings.Contains(err.Error(), "rename it") {
		t.Errorf("Sync = %v", err)
	}
	var description string
	var builtin bool
	if err := pool.QueryRow(ctx, `SELECT description, is_builtin FROM groups`).Scan(&description, &builtin); err != nil || description != "Ours" || builtin {
		t.Errorf("the custom group became %q, built-in %v (%v)", description, builtin, err)
	}
}
