package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/home"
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
	// An object setting carries its parts, so a form can be built from them.
	rule := find("data.data_access").Item
	if rule == nil || rule.Label != "Rule" || (*rule.Fields)[0].Key != "source" || !deref((*rule.Fields)[0].Required) || (*rule.Fields)[1].Allowed == nil ||
		!slices.ContainsFunc(*rule.Fields, func(p SettingPart) bool { return p.Key == "conditions" && p.Type == "object" && len(*p.Fields) > 5 }) {
		t.Errorf("data.data_access item = %+v", rule)
	}
	if v := find("runtimes.allowed"); v.Values == nil || v.Values.Type != "list" || deref(v.KeyLabel) != "language name" || v.Fields != nil {
		t.Errorf("runtimes.allowed = %+v", v)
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
	global := slices.DeleteFunc(slices.Clone(registry.All()), func(d registry.Definition) bool { return !d.Global() })
	if len(all) != len(global) || all[0].Key != global[0].Key {
		t.Fatalf("%d values, want all %d with a value for everyone, in registry order", len(all), len(global))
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

func TestAnAdminChangesSettings(t *testing.T) {
	s, pool := authServer(t)
	const path = "/api/admin/settings"
	carol := signIn(t, s, "microsoft", "carol")
	erin := signIn(t, s, "microsoft", "erin") // reads settings, may not change them
	const one = `{"changes":[{"key":"admins.min_admins","value":1}]}`
	if rec := send(s, http.MethodPatch, path, one); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out, PATCH = %d", rec.Code)
	}
	rec := send(s, http.MethodPatch, path, one, erin)
	if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || !strings.Contains(got.Message, "settings.manage") {
		t.Errorf("an auditor, PATCH = %d %+v", rec.Code, got)
	}

	// One wrong change refuses them all, and each is explained by key.
	rec = send(s, http.MethodPatch, path, `{"changes":[
		{"key":"system.auto_migrate","value":false},
		{"key":"admins.min_admins","value":0},
		{"key":"IGLU_BASE_URL","value":"https://elsewhere.example"},
		{"key":"no.such.key","value":1}]}`, carol)
	got := decode[Error](t, rec)
	if rec.Code != http.StatusUnprocessableEntity || got.Error != "invalid" || got.Details == nil || len(*got.Details) != 3 ||
		(*got.Details)["IGLU_BASE_URL"] != "There is no such setting." || // what the host sets is read only here (§6.3)
		(*got.Details)["no.such.key"] != "There is no such setting." || (*got.Details)["admins.min_admins"] == nil {
		t.Errorf("a wrong change = %d %+v (details %v)", rec.Code, got, got.Details)
	}
	if n := count(t, pool, "settings"); n != 0 {
		t.Errorf("%d settings stored by a refused request", n)
	}
	if rec := send(s, http.MethodPatch, path, `{"changes":[]}`, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("no changes, PATCH = %d", rec.Code)
	}

	rec = send(s, http.MethodPatch, path, `{"changes":[
		{"key":"admins.min_admins","value":1},
		{"key":"identity.github_orgs","value":["acme"]}]}`, carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	applied := decode[struct{ Applied []SettingValue }](t, rec).Applied
	if len(applied) != 2 || applied[0].Key != "admins.min_admins" || applied[0].Value != float64(1) || !applied[0].Changed ||
		deref(applied[0].UpdatedBy) != "Carol Clark" || applied[0].UpdatedAt == nil || applied[1].Key != "identity.github_orgs" {
		t.Errorf("applied = %+v", applied)
	}
	// In force at once: the server that took the change answers with it.
	var minimum int
	if err := s.settings.Decode("admins.min_admins", &minimum); err != nil || minimum != 1 {
		t.Errorf("admins.min_admins in force = %d (%v), want 1", minimum, err)
	}

	rec = send(s, http.MethodPatch, path, `{"changes":[{"key":"admins.min_admins","reset":true}]}`, carol)
	applied = decode[struct{ Applied []SettingValue }](t, rec).Applied
	if rec.Code != http.StatusOK || len(applied) != 1 || applied[0].Value != float64(2) || applied[0].Changed || applied[0].UpdatedBy != nil {
		t.Errorf("a reset = %d %+v", rec.Code, applied)
	}
	// "reset": false with a value is an ordinary change.
	rec = send(s, http.MethodPatch, path, `{"changes":[{"key":"admins.min_admins","value":3,"reset":false}]}`, carol)
	if applied = decode[struct{ Applied []SettingValue }](t, rec).Applied; rec.Code != http.StatusOK || len(applied) != 1 || applied[0].Value != float64(3) {
		t.Errorf("a value with reset false = %d %+v", rec.Code, applied)
	}

	// Changing how Iglu runs needs a recent sign-in.
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = NULL`); err != nil {
		t.Fatal(err)
	}
	if got := decode[Error](t, send(s, http.MethodPatch, path, one, carol)); got.Error != "step_up_required" {
		t.Errorf("PATCH with no recent sign-in: %+v", got)
	}
	if err := s.settings.Decode("admins.min_admins", &minimum); err != nil || minimum != 3 {
		t.Errorf("after the refused change admins.min_admins = %d (%v), want 3", minimum, err)
	}
}

func TestAnAdminCannotLockThemselvesOutThroughSettings(t *testing.T) {
	s, pool := authServer(t)
	const path = "/api/admin/settings"
	carol := signIn(t, s, "microsoft", "carol")
	patch := func(change string) (int, Error) {
		rec := send(s, http.MethodPatch, path, `{"changes":[{"key":"system.auto_migrate","value":false},`+change+`]}`, carol)
		return rec.Code, decode[Error](t, rec)
	}
	// A rule her own account does not match would switch her roles off.
	code, got := patch(`{"key":"admins.admin_upn_pattern","value":"^adm-.*@firm\\.example$"}`)
	if code != http.StatusConflict || got.Error != "conflict" || !strings.Contains(got.Message, "carol@firm.example") {
		t.Errorf("a rule that leaves her out = %d %+v", code, got)
	}
	// Roles do not count in a session of another provider (D-040).
	code, got = patch(`{"key":"identity.login_providers","value":["github"]}`)
	if code != http.StatusConflict || got.Error != "conflict" || !strings.Contains(got.Message, "Microsoft") {
		t.Errorf("taking away the provider she signed in with = %d %+v", code, got)
	}
	if n := count(t, pool, "settings"); n != 0 {
		t.Errorf("%d settings stored by refused requests", n)
	}
	// Only her Microsoft account is held to the rule: roles never count in
	// a GitHub session, whatever its name.
	if _, err := pool.Exec(t.Context(), `INSERT INTO identities (provider, subject, user_id, login) VALUES ('github', '4242', $1, 'carol-clark')`,
		userID(t, pool, "Carol Clark")); err != nil {
		t.Fatal(err)
	}
	// A rule that keeps her, whatever the letter case, and a list that keeps
	// Microsoft, are ordinary changes; so are an empty rule and a reset.
	for _, change := range []string{
		`{"key":"admins.admin_upn_pattern","value":"^CAROL@firm\\.example$"}`,
		`{"key":"admins.admin_upn_pattern","value":""}`,
		`{"key":"admins.admin_upn_pattern","reset":true}`,
		`{"key":"identity.login_providers","value":["microsoft"]}`,
		`{"key":"identity.login_providers","reset":true}`,
	} {
		if code, got := patch(change); code != http.StatusOK {
			t.Errorf("%s = %d %+v", change, code, got)
		}
	}
}

func TestEnvironmentValuesAreListedWithoutTheirValues(t *testing.T) {
	s, pool := authServer(t)
	s.environment = Environment(func(name string) string {
		return map[string]string{
			"IGLU_DATABASE_URL":        "db-password",
			"IGLU_ENC_KEYS":            "k1:c2VjcmV0LWtleQ==",
			"IGLU_BASE_URL":            "https://iglu.firm.example",
			"IGLU_ENTRA_CLIENT_SECRET": "entra-secret",
			"ROLE_MAP":                 "",
			"UNRELATED":                "not-listed",
		}[name]
	})
	const path = "/api/admin/settings/system"
	if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out, GET = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, path, signIn(t, s, "microsoft", "dave")); rec.Code != http.StatusForbidden {
		t.Errorf("with no role, GET = %d", rec.Code)
	}
	// Seeing one cost centre's state does not open it: these are the whole platform's.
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
	if rec := call(s, http.MethodGet, path, signIn(t, s, "microsoft", "nina")); rec.Code != http.StatusForbidden {
		t.Errorf("seeing one cost centre's state, GET = %d", rec.Code)
	}

	rec := call(s, http.MethodGet, path, signIn(t, s, "microsoft", "erin"))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	for _, secret := range []string{"db-password", "c2VjcmV0", "iglu.firm.example", "entra-secret", "not-listed", "UNRELATED"} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("the answer holds %q", secret)
		}
	}
	got := decode[struct{ Settings []EnvironmentSetting }](t, rec).Settings
	var names []string
	set := map[string]bool{}
	for _, e := range got {
		names = append(names, e.Name)
		set[e.Name] = e.Set
		if e.Label == "" || e.Help == "" {
			t.Errorf("%s has no label or help", e.Name)
		}
	}
	want := []string{
		"IGLU_BASE_URL", "IGLU_DATABASE_URL", "IGLU_ENC_KEYS", "IGLU_DATA_DIR", "IGLU_SETUP_CODE", "IGLU_ENTRA_CLIENT_SECRET", "IGLU_ENTRA_PUSH_CLIENT_SECRET", "IGLU_OIDC_CLIENT_SECRET", "IGLU_GITHUB_CLIENT_SECRET", "IGLU_GITHUB_APP_KEY_FILE", "IGLU_PVE_TOKEN_SECRET", "IGLU_PVE_CA",
		"IGLU_HOSTD_NODES", "IGLU_HOSTD_CA", "IGLU_HOSTD_CERT", "IGLU_HOSTD_KEY", "IGLU_DATA_AWS_ACCESS_KEY_ID", "IGLU_DATA_AWS_SECRET_ACCESS_KEY",
		"AZURE_KEYVAULT_URL", "AZURE_TENANT_ID", "AZURE_CLIENT_ID", "AZURE_CLIENT_SECRET", "AZURE_CLIENT_CERTIFICATE_PATH",
		"IGLU_VAULT_ADDR", "IGLU_VAULT_MOUNT", "IGLU_VAULT_PREFIX", "IGLU_VAULT_ROLE_ID", "IGLU_VAULT_SECRET_ID_FILE", "IGLU_VAULT_CA_FILE", "IGLU_VAULT_NAMESPACE",
		"IGLU_BOOTSTRAP_ADMIN_UPNS", "ROLE_MAP", "AUDIT_LOG_FILE", "AUDIT_ARCHIVE_DIR", "IGLU_FORENSIC_EXPORT_PATH",
		"IGLU_ALERT_WEBHOOK_SECRET", "IGLU_COLLAB_KEY", "GEOIP_DATABASE_FILE", "METRICS_TOKEN", "METRICS_ALLOW_CIDRS", "IGLU_WORKSPACE_DOMAIN", "IGLU_HOME_PORTS", "IGLU_ALLOW_PATH_WORKSPACES", "IGLU_SHORT_NAME_ADDR", "SSH_GATEWAY_PORT", "IGLU_RELEASE_DIR", "IGLU_MOCK", "IGLU_DEMO", "IGLU_ALLOW_INSECURE_DEV",
	}
	if !slices.Equal(names, want) {
		t.Errorf("names = %v, want %v", names, want)
	}
	// Whoever adds a variable decides whether a backup takes it along (home spec
	// §49.4). Those that stay are about one server, or name a file, a port or a
	// secrets store.
	stay := []string{"IGLU_DATABASE_URL", "IGLU_ENC_KEYS", "IGLU_DATA_DIR", "IGLU_SETUP_CODE", "IGLU_GITHUB_APP_KEY_FILE", "IGLU_HOSTD_NODES", "IGLU_HOSTD_CA", "IGLU_HOSTD_CERT", "IGLU_HOSTD_KEY",
		"AZURE_KEYVAULT_URL", "AZURE_TENANT_ID", "AZURE_CLIENT_ID", "AZURE_CLIENT_SECRET", "AZURE_CLIENT_CERTIFICATE_PATH",
		"IGLU_VAULT_ADDR", "IGLU_VAULT_MOUNT", "IGLU_VAULT_PREFIX", "IGLU_VAULT_ROLE_ID", "IGLU_VAULT_SECRET_ID_FILE", "IGLU_VAULT_CA_FILE", "IGLU_VAULT_NAMESPACE",
		"ROLE_MAP", "AUDIT_LOG_FILE", "AUDIT_ARCHIVE_DIR", "IGLU_FORENSIC_EXPORT_PATH", "GEOIP_DATABASE_FILE", "IGLU_HOME_PORTS", "IGLU_ALLOW_PATH_WORKSPACES", "IGLU_SHORT_NAME_ADDR",
		"SSH_GATEWAY_PORT", "IGLU_RELEASE_DIR", "IGLU_MOCK", "IGLU_DEMO", "IGLU_ALLOW_INSECURE_DEV"}
	for _, name := range want {
		if slices.Contains(home.Carried, name) == slices.Contains(stay, name) {
			t.Errorf("%s: a backup takes it along or it stays, and one of the two lists says which", name)
		}
		if wantSet := slices.Contains([]string{"IGLU_BASE_URL", "IGLU_DATABASE_URL", "IGLU_ENC_KEYS", "IGLU_ENTRA_CLIENT_SECRET"}, name); set[name] != wantSet {
			t.Errorf("%s set = %v, want %v", name, set[name], wantSet)
		}
	}
}

func TestAnAdminSetsAndRemovesACeiling(t *testing.T) {
	s, _ := authServer(t)
	const path = "/api/admin/settings"
	carol := signIn(t, s, "microsoft", "carol")
	rec := send(s, http.MethodPatch, path, `{"changes":[
		{"key":"igloos.cores","value":2},
		{"key":"igloos.cores","value":16,"ceiling":true}]}`, carol)
	applied := decode[struct{ Applied []SettingValue }](t, rec).Applied
	if rec.Code != http.StatusOK || len(applied) != 1 || applied[0].Value != float64(2) || applied[0].Ceiling != float64(16) {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodGet, path+"?category=igloos_resources", "", carol)
	if !strings.Contains(rec.Body.String(), `"ceiling":16`) {
		t.Errorf("GET does not show the ceiling: %s", rec.Body)
	}
	rec = send(s, http.MethodPatch, path, `{"changes":[{"key":"features.docker","value":true,"ceiling":true}]}`, carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusUnprocessableEntity || got.Details == nil || (*got.Details)["features.docker"] != "This setting has no ceiling." {
		t.Errorf("a ceiling on a switch = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPatch, path, `{"changes":[{"key":"igloos.cores","reset":true,"ceiling":true}]}`, carol)
	applied = decode[struct{ Applied []SettingValue }](t, rec).Applied
	if rec.Code != http.StatusOK || len(applied) != 1 || applied[0].Ceiling != nil || applied[0].Value != float64(2) {
		t.Errorf("removing the ceiling = %d %s", rec.Code, rec.Body)
	}

	reg := decode[GetSettingsRegistry200JSONResponse](t, send(s, http.MethodGet, path+"/registry", "", carol))
	for _, d := range reg.Settings {
		def, _ := registry.Lookup(d.Key)
		if d.HasCeiling != def.HasCeiling() {
			t.Errorf("%s: has_ceiling %v", d.Key, d.HasCeiling)
		}
		if d.Key == "igloos.cores" && !d.HasCeiling {
			t.Error("cores has no ceiling")
		}
	}
}
