package api

import (
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

func TestCreatingAnIglooChecksTheEntitlementAgain(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.igloos.Repos = oneRepo{}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES
			('base', '1', 'Base', 'base', 'current', 9000), ('gpu', '1', 'GPU', 'base', 'current', 9001), ('old', '1', 'Old', 'base', 'blocked', 9002);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 2, "igloos.max_running_igloos": 1, "igloos.cores": 4, "igloos.allowed_templates": ["base", "old"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	s.egressSets = egress.NewSets(pool)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO egress_sets (id, name, description, domains, review_due_at) VALUES
			('python-docs', 'Python docs', 'Manuals', '{docs.python.org}', '2030-01-01'), ('cran', 'CRAN', '', '{cran.r-project.org}', '2030-01-01');
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Py', 'grant', '{"network.egress_sets": ["python-docs", "gone"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}

	// No profile yet: an empty list, never null, so the dialog can map it.
	s.profiles = packages.NewProfiles(pool)
	if rec := send(s, http.MethodGet, "/api/igloos/choices", "", dave); !strings.Contains(rec.Body.String(), `"package_profiles":[]`) {
		t.Fatalf("no profiles = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO package_registries (id, name, ecosystem, url) VALUES ('nexus-pypi', 'Nexus PyPI', 'pip', 'https://nexus.firm.example/simple/');
		INSERT INTO package_profiles (id, name, description, entries_json) VALUES
			('ds', 'Data science', 'Python through Nexus', '{"pip": ["nexus-pypi"]}'), ('web', 'Web', '', '{"pip": ["nexus-pypi"]}');
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Pkg', 'grant', '{"packages.package_profiles": ["ds", "gone"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	s.secretsCatalog = secrets.NewCatalog(pool)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO secrets_catalog (id, name, description, keyvault_secret_name, env_var_name) VALUES
			('market-data', 'Market data', 'Vendor feed key', 'market-data', 'MARKET_DATA_KEY'), ('trades-prod', 'Trades', '', 'trades-prod', 'TRADES_KEY');
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Sec', 'grant', '{"secrets.secret_names": ["market-*"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodGet, "/api/igloos/choices", "", dave)
	choices := decode[IglooChoices](t, rec)
	if rec.Code != http.StatusOK || choices.Counts.MaxIgloos != 2 || choices.Counts.MaxRunning != 1 || choices.Counts.Igloos != 0 || len(choices.Templates) != 3 {
		t.Fatalf("choices = %d %+v", rec.Code, choices)
	}
	allowed := map[string]bool{}
	for _, c := range choices.Templates {
		allowed[c.Id] = c.Allowed
	}
	if !allowed["base"] || allowed["gpu"] || allowed["old"] {
		t.Errorf("allowed templates = %v, want base only (old is blocked)", allowed)
	}
	// Only the sets the person is entitled to, by name; an id naming no set is left out.
	if len(choices.EgressSets) != 1 || choices.EgressSets[0] != (EgressSetChoice{Id: "python-docs", Name: "Python docs", Description: "Manuals"}) {
		t.Errorf("egress sets = %+v, want python-docs only", choices.EgressSets)
	}
	if len(choices.PackageProfiles) != 1 || choices.PackageProfiles[0] != (PackageProfileChoice{Id: "ds", Name: "Data science", Description: "Python through Nexus"}) {
		t.Errorf("package profiles = %+v, want ds only", choices.PackageProfiles)
	}
	// Catalogue entries the patterns match, by name.
	if len(choices.Secrets) != 1 || choices.Secrets[0] != (SecretChoice{Id: "market-data", Name: "Market data", Description: "Vendor feed key"}) {
		t.Errorf("secrets = %+v, want market-data only", choices.Secrets)
	}
	for _, f := range choices.Fields {
		if f.Key == "igloos.max_igloos" {
			t.Errorf("a count limit is not an igloo setting")
		}
	}

	// Beyond the entitlement: refused with each violation, and recorded.
	rec = sendJSONKeyed(s, "/api/igloos", "", `{"name":"risk-model","template_id":"gpu","settings":{"igloos.cores":8}}`, dave)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"igloos.cores"`) || !strings.Contains(rec.Body.String(), `"field":"template_id"`) {
		t.Fatalf("tampered = %d %s", rec.Code, rec.Body)
	}
	var tampered int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events WHERE action = 'settings.tamper' AND outcome = 'denied'").Scan(&tampered); err != nil || tampered != 1 {
		t.Fatalf("%d settings.tamper events, %v", tampered, err)
	}

	body := `{"name":"risk-model","template_id":"base","repos":[{"provider":"github","repo":"firm/app"}],"settings":{"igloos.cores":2}}`
	rec = sendJSONKeyed(s, "/api/igloos", "new-1", body, dave)
	made := decode[Igloo](t, rec)
	if rec.Code != http.StatusAccepted || made.Status != IglooStatusQueued || made.TemplateId != "base" ||
		len(made.Repos) != 1 || made.Repos[0].Repo != "firm/app" || made.Settings["igloos.cores"] != 2.0 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if again := sendJSONKeyed(s, "/api/igloos", "new-1", body, dave); again.Code != http.StatusAccepted || decode[Igloo](t, again).Id != made.Id {
		t.Fatalf("repeat = %d %s", again.Code, again.Body)
	}
	if other := sendJSONKeyed(s, "/api/igloos", "new-1", strings.Replace(body, "risk-model", "other", 1), dave); other.Code != http.StatusUnprocessableEntity {
		t.Errorf("same key, other body = %d %s", other.Code, other.Body)
	}
	var cores string
	if err := pool.QueryRow(t.Context(), "SELECT settings_json->>'igloos.cores' FROM igloos WHERE name = 'risk-model'").Scan(&cores); err != nil || cores != "2" {
		t.Fatalf("stored cores %q, %v", cores, err)
	}

	for _, c := range []struct {
		body string
		want int
	}{
		{`{"name":"second","template_id":"base","settings":{}}`, http.StatusConflict}, // one running already
		{`{"name":"Bad Name","template_id":"base","settings":{}}`, http.StatusBadRequest},
		{`{"name":"third","template_id":"base","repos":[{"provider":"github","repo":"firm/secret"}],"settings":{}}`, http.StatusNotFound},
		{`{"name":"third","template_id":"base","settings":[]}`, http.StatusBadRequest},
	} {
		if rec := sendJSONKeyed(s, "/api/igloos", "", c.body, dave); rec.Code != c.want {
			t.Errorf("%s = %d %s, want %d", c.body, rec.Code, rec.Body, c.want)
		}
	}
}

func TestAProfileNeedingASecretThePersonMayNotUseIsShownLockedAndRefused(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.igloos.Secrets = &secrets.Delivery{Catalog: secrets.NewCatalog(pool), Vault: secrets.Fake{}}
	s.profiles = packages.NewProfiles(pool)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		INSERT INTO package_registries (id, name, ecosystem, url, auth_type, auth_secret_name) VALUES
			('nexus-pypi', 'Nexus PyPI', 'pip', 'https://nexus.firm.example/simple/', 'basic', 'nexus-pypi-cred'),
			('trades-npm', 'Trades npm', 'npm', 'https://npm.trades.example/', 'bearer', 'trades-npm-token');
		INSERT INTO package_profiles (id, name, entries_json) VALUES
			('ds', 'Data science', '{"pip": ["nexus-pypi"]}'), ('trades', 'Trades', '{"npm": ["trades-npm"]}');
		INSERT INTO secrets_catalog (id, name, keyvault_secret_name, env_var_name) VALUES
			('nexus-pypi', 'Nexus', 'nexus-pypi-cred', 'NEXUS'), ('trades-npm', 'Trades npm', 'trades-npm-token', 'TRADES');
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Pkg', 'grant',
			'{"igloos.max_igloos": 2, "igloos.max_running_igloos": 2, "igloos.allowed_templates": ["base"], "packages.package_profiles": ["ds", "trades"], "secrets.secret_names": ["nexus-*"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	choices := decode[IglooChoices](t, send(s, http.MethodGet, "/api/igloos/choices", "", dave))
	why := map[string]string{}
	for _, p := range choices.PackageProfiles {
		why[p.Id] = ""
		if p.Unavailable != nil {
			why[p.Id] = *p.Unavailable
		}
	}
	if len(why) != 2 || why["ds"] != "" || why["trades"] != "Needs credentials for Trades npm, which you may not use." {
		t.Fatalf("profiles %q", why)
	}
	rec := sendJSONKeyed(s, "/api/igloos", "", `{"name":"web","template_id":"base","settings":{"packages.package_profiles":["trades"]}}`, dave)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"packages.package_profiles"`) || !strings.Contains(rec.Body.String(), "Trades npm") {
		t.Fatalf("locked profile = %d %s", rec.Code, rec.Body)
	}
	if rec = sendJSONKeyed(s, "/api/igloos", "", `{"name":"ds-model","template_id":"base","settings":{"packages.package_profiles":["ds"]}}`, dave); rec.Code != http.StatusAccepted {
		t.Fatalf("usable profile = %d %s", rec.Code, rec.Body)
	}
}
