package settings

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

func valueOf(t *testing.T, values []Value, key string) Value {
	t.Helper()
	for _, v := range values {
		if v.Key == key {
			return v
		}
	}
	t.Fatalf("no value for %s", key)
	return Value{}
}

func TestValuesShowsEveryDefaultWhenNothingIsStored(t *testing.T) {
	s := loaded(t, newPool(t))
	all, err := s.Values(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	// Only settings with a value for everyone; restrict-only policy fields have none.
	var defs []registry.Definition
	for _, def := range registry.All() {
		if slices.Contains(def.Scopes, registry.ScopeGlobal) {
			defs = append(defs, def)
		}
	}
	if len(defs) == len(registry.All()) {
		t.Fatal("expected a setting with no value for everyone")
	}
	if len(all) != len(defs) {
		t.Fatalf("%d values, want one for each of the %d settings", len(all), len(defs))
	}
	for i, def := range defs { // registry order, so screens need not sort
		v := all[i]
		if v.Key != def.Key || v.Changed || v.DiffersFromSeed || v.UpdatedAt != nil || v.UpdatedBy != "" {
			t.Errorf("value %d = %+v, want the untouched default of %s", i, v, def.Key)
		}
	}
	if got := string(valueOf(t, all, "admins.min_admins").Value); got != "2" {
		t.Errorf("admins.min_admins = %s, want the default 2", got)
	}
}

func TestValuesOfOneCategory(t *testing.T) {
	s := loaded(t, newPool(t))
	some, err := s.Values(context.Background(), "admins_roles")
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, def := range registry.All() {
		if def.Category == "admins_roles" {
			want++
		}
	}
	if len(some) != want || want == 0 {
		t.Fatalf("%d values, want %d", len(some), want)
	}
	for _, v := range some {
		if def, _ := registry.Lookup(v.Key); def.Category != "admins_roles" {
			t.Errorf("%s is in %s", v.Key, def.Category)
		}
	}
}

func TestValuesSaysWhatWasChangedByWhomAndWhen(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	var carol string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Carol Clark') RETURNING id::text`).Scan(&carol); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO settings (key, value_json, updated_by, updated_at) VALUES
			('admins.min_admins', '3', $1, '2026-03-04T05:06:07Z'),
			('admins.activation_max_hours', ' 4', NULL, now()), -- stored, but the default
			('identity.github_orgs', '[ "acme" ]', NULL, now()),
			('identity.login_providers', '["microsoft","github"]', NULL, now()), -- the default; the database respells it
			('system.auto_migrate', '"broken"', $1, now())`, carol); err != nil {
		t.Fatal(err)
	}
	all, err := loaded(t, pool).Values(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	changed := valueOf(t, all, "admins.min_admins")
	if string(changed.Value) != "3" || !changed.Changed || changed.UpdatedBy != "Carol Clark" ||
		changed.UpdatedAt == nil || changed.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z") != "2026-03-04T05:06:07Z" {
		t.Errorf("a changed value = %+v", changed)
	}
	// A first-start value has a time and no person.
	if seeded := valueOf(t, all, "identity.github_orgs"); !seeded.Changed || seeded.UpdatedBy != "" || seeded.UpdatedAt == nil {
		t.Errorf("a value nobody signed = %+v", seeded)
	}
	if same := valueOf(t, all, "admins.activation_max_hours"); same.Changed || string(same.Value) != "4" {
		t.Errorf("a stored value equal to the default = %+v, want it not marked changed", same)
	}
	if same := valueOf(t, all, "identity.login_providers"); same.Changed {
		t.Errorf("a stored list equal to the default = %+v, want it not marked changed", same)
	}
	// What Load refuses, Values must not show as in force.
	if bad := valueOf(t, all, "system.auto_migrate"); string(bad.Value) != "true" || bad.Changed || bad.UpdatedBy != "" || bad.UpdatedAt != nil {
		t.Errorf("a stored value that is not valid = %+v, want the default", bad)
	}
}

func TestValuesFlagsAValueThatLeftItsEnvironmentSeed(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	s := New(pool)
	env := map[string]string{"MIN_ADMINS": "3", "ADMIN_SESSION_HOURS": "2", "LOGIN_PROVIDERS": "github,microsoft"}
	if problems := s.Seed(ctx, func(name string) string { return env[name] }); len(problems) > 0 {
		t.Fatal(problems)
	}
	if err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, "admins.min_admins", json.RawMessage(`4`)); err != nil {
		t.Fatal(err)
	}
	// Changed with no seed in the environment: nothing to differ from.
	if err := s.Set(ctx, "admins.activation_max_hours", json.RawMessage(`6`)); err != nil {
		t.Fatal(err)
	}
	all, err := s.Values(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]bool{"admins.min_admins": true, "admins.admin_session_hours": false, "admins.activation_max_hours": false, "identity.login_providers": false} {
		if got := valueOf(t, all, key).DiffersFromSeed; got != want {
			t.Errorf("%s differs from its seed = %v, want %v", key, got, want)
		}
	}
}
