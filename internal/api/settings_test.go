package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

func TestTheSettingsRegistryIsServedAsData(t *testing.T) {
	s, pool := authServer(t)
	const path = "/api/admin/settings/registry"
	erin := signIn(t, s, "microsoft", "erin") // auditor: reads the platform's state
	dave := signIn(t, s, "microsoft", "dave") // no role
	if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out, GET = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Errorf("with no role, GET = %d", rec.Code)
	}
	// Reading roles does not open it; seeing the platform's state does, for
	// any part of the organisation, since the definitions hold no values.
	carol := signIn(t, s, "microsoft", "carol")
	made(t, s, carol, `{"name":"role_reader","permissions":["roles.read"]}`)
	made(t, s, carol, `{"name":"desk_watcher","permissions":["system.read"]}`)
	signIn(t, s, "microsoft", "nina")
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', u.id::text,
			CASE r.name WHEN 'desk_watcher' THEN '{"type":"cost_centres","values":["CC-700"]}'::jsonb ELSE '{"type":"global"}'::jsonb END
		FROM roles r JOIN users u ON (r.name, u.display_name) IN (('role_reader', 'Dave Diaz'), ('desk_watcher', 'Nina Nash'))`); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, path, signIn(t, s, "microsoft", "dave")); rec.Code != http.StatusForbidden {
		t.Errorf("reading roles only, GET = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, path, signIn(t, s, "microsoft", "nina")); rec.Code != http.StatusOK {
		t.Errorf("seeing one cost centre's state, GET = %d %s", rec.Code, rec.Body)
	}
	rec := call(s, http.MethodGet, path, erin)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	got := decode[struct {
		Categories []SettingCategory
		Settings   []SettingDefinition
	}](t, rec)

	// The 27 categories, in the order of the dashboard's navigation.
	if len(got.Categories) != 27 || got.Categories[0] != (SettingCategory{Id: "general", Name: "General"}) || got.Categories[26].Id != "system" {
		t.Errorf("categories = %+v", got.Categories)
	}
	if len(got.Settings) != len(registry.All()) {
		t.Fatalf("%d settings, want %d", len(got.Settings), len(registry.All()))
	}
	find := func(key string) SettingDefinition {
		t.Helper()
		i := slices.IndexFunc(got.Settings, func(d SettingDefinition) bool { return d.Key == key })
		if i < 0 {
			t.Fatalf("no setting %s", key)
		}
		return got.Settings[i]
	}

	m := find("admins.min_admins")
	if m.Label != "Minimum number of admins" || m.Help == "" || m.Type != "int" || m.Default != float64(2) || deref(m.Min) != 1 || deref(m.Max) != 20 ||
		m.Category != "admins_roles" || m.Subcategory != "Admin accounts" || !slices.Equal(m.Scopes, []SettingDefinitionScopes{"global"}) ||
		m.Control != "hard" || m.Restart != "none" || m.Sensitive || !m.FourEyes || m.Since != "0.1.0" || deref(m.EnvSeed) != "MIN_ADMINS" ||
		m.Elem != nil || m.Allowed != nil || m.Pattern != nil || m.Unit != nil || m.Merge != nil || m.DocsLink != nil {
		t.Errorf("admins.min_admins = %+v", m)
	}
	p := find("system.trusted_proxy_cidrs")
	if list, ok := p.Default.([]any); p.Type != "list" || deref(p.Elem) != "cidr" || !ok || len(list) != 0 || !p.FourEyes || p.Min != nil {
		t.Errorf("system.trusted_proxy_cidrs = %+v", p)
	}
	// Not four-eyes unless its category or the setting says so.
	if a := find("system.auto_migrate"); a.FourEyes || a.Restart != "server" || a.Default != true {
		t.Errorf("system.auto_migrate = %+v", a)
	}
	l := find("identity.login_providers")
	if l.Allowed == nil || !slices.Contains(*l.Allowed, "microsoft") {
		t.Errorf("identity.login_providers = %+v", l)
	}
}

func TestSettingValuesAreReadByThoseWhoSeeThePlatform(t *testing.T) {
	s, pool := authServer(t)
	const path = "/api/admin/settings"
	carol := signIn(t, s, "microsoft", "carol")
	erin := signIn(t, s, "microsoft", "erin")
	dave := signIn(t, s, "microsoft", "dave")
	if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out, GET = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusForbidden {
		t.Errorf("with no role, GET = %d", rec.Code)
	}
	// Values describe the whole platform, so seeing one cost centre's state
	// is not enough, though it is for the definitions.
	made(t, s, carol, `{"name":"desk_watcher","permissions":["system.read"]}`)
	signIn(t, s, "microsoft", "nina")
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT r.id, 'user', u.id::text, '{"type":"cost_centres","values":["CC-700"]}'::jsonb
		FROM roles r, users u WHERE r.name = 'desk_watcher' AND u.display_name = 'Nina Nash'`); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, path, signIn(t, s, "microsoft", "nina")); rec.Code != http.StatusForbidden {
		t.Errorf("seeing one cost centre's state, GET = %d", rec.Code)
	}
	made(t, s, carol, `{"name":"role_reader","permissions":["roles.read"]}`)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO role_assignments (role_id, principal_type, principal_id)
		SELECT r.id, 'user', u.id::text FROM roles r, users u WHERE r.name = 'role_reader' AND u.display_name = 'Dave Diaz'`); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, path, signIn(t, s, "microsoft", "dave")); rec.Code != http.StatusForbidden {
		t.Errorf("reading roles only, GET = %d", rec.Code)
	}

	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json, updated_by, updated_at) VALUES ('admins.min_admins', '3', $1, '2026-03-04T05:06:07Z')`,
		userID(t, pool, "Carol Clark")); err != nil {
		t.Fatal(err)
	}
	type values struct{ Settings []SettingValue }
	rec := call(s, http.MethodGet, path, erin)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	all := decode[values](t, rec).Settings
	if len(all) != len(registry.All()) || all[0].Key != registry.All()[0].Key {
		t.Fatalf("%d values, want all %d in registry order", len(all), len(registry.All()))
	}

	rec = call(s, http.MethodGet, path+"?category=admins_roles", erin)
	some := decode[values](t, rec).Settings
	if rec.Code != http.StatusOK || len(some) == 0 || len(some) >= len(all) {
		t.Fatalf("one category: %d, %d of %d values", rec.Code, len(some), len(all))
	}
	i := slices.IndexFunc(some, func(v SettingValue) bool { return v.Key == "admins.min_admins" })
	if i < 0 {
		t.Fatal("admins.min_admins is not in its category")
	}
	got := some[i]
	if got.Value != float64(3) || !got.Changed || got.DiffersFromSeed || deref(got.UpdatedBy) != "Carol Clark" ||
		got.UpdatedAt == nil || got.UpdatedAt.UTC().Format("2006-01-02T15:04:05Z") != "2026-03-04T05:06:07Z" {
		t.Errorf("admins.min_admins = %+v", got)
	}
	j := slices.IndexFunc(some, func(v SettingValue) bool { return v.Key == "admins.activation_max_hours" })
	if untouched := some[j]; untouched.Value != float64(4) || untouched.Changed || untouched.UpdatedBy != nil || untouched.UpdatedAt != nil {
		t.Errorf("an untouched setting = %+v", untouched)
	}

	rec = call(s, http.MethodGet, path+"?category=no_such_category", erin)
	if got := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || got.Error != "invalid" {
		t.Errorf("an unknown category = %d %+v", rec.Code, got)
	}
}

func TestASensitiveValueIsNeverServed(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	stored := settings.Value{Key: "x.token", Value: json.RawMessage(`"hunter2"`), Changed: true, DiffersFromSeed: true, UpdatedBy: "Carol Clark", UpdatedAt: &at}
	shown := settingValue(registry.Definition{Key: "x.token"}, stored)
	if shown.Value != "hunter2" || !shown.Changed || !shown.DiffersFromSeed || deref(shown.UpdatedBy) != "Carol Clark" || !shown.UpdatedAt.Equal(at) {
		t.Errorf("an ordinary value = %+v", shown)
	}
	masked := settingValue(registry.Definition{Key: "x.token", Sensitive: true}, stored)
	body, err := json.Marshal(masked)
	if err != nil || masked.Value != nil || strings.Contains(string(body), "hunter2") || strings.Contains(string(body), `"value"`) {
		t.Errorf("a sensitive value was served: %s (%v)", body, err)
	}
	if !masked.Changed || deref(masked.UpdatedBy) != "Carol Clark" {
		t.Errorf("a sensitive setting lost who changed it: %+v", masked)
	}
}
