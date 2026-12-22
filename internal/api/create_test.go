package api

import (
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"net/http"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

func TestCreatingAnIglooChecksTheEntitlementAgain(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.igloos.Repos = oneRepo{}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES
			('base', '1', 'Base', 'base', 'current', 9000), ('gpu', '1', 'GPU', 'python-data', 'current', 9001), ('old', '1', 'Old', 'base', 'blocked', 9002);
		-- A newer base that is blocked: new igloos still get version 1.
		INSERT INTO templates (id, version, name, flavour, status, vmid, built_at) VALUES ('base', '2', 'Base', 'base', 'blocked', 9003, now() + interval '1 day');
		UPDATE templates SET scanned_at = now(), vuln_summary_json = '{"scanner":"trivy","counts":{"high":2,"low":5},"fixable":{},"top":[]}' WHERE id = 'base' AND version = '1';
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

	s.runtimes = runtimes.New(pool)
	if _, err := pool.Exec(t.Context(), strings.ReplaceAll(`
		INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at) VALUES
			('python', '3.12.8', 'current', $1, $1, false, now()), ('python', '3.13.1', 'supported', $1, $1, false, now()),
			('python', '3.11.11', 'deprecated', $1, $1, false, now()), ('python', '3.12.7', 'blocked', $1, $1, false, now()),
			('node', '22.12.0', 'supported', $1, $1, false, NULL);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Langs', 'grant',
			'{"runtimes.allowed": {"python": ["3.12.*", "3.13"], "node": ["22"]}, "runtimes.defaults": {"python": "3.12"}}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`, "$1", "'"+strings.Repeat("b", 64)+"'")); err != nil {
		t.Fatal(err)
	}

	rec := send(s, http.MethodGet, "/api/igloos/choices", "", dave)
	choices := decode[IglooChoices](t, rec)
	// Allowed, published and not blocked: 3.11 is not allowed, 3.12.7 is
	// blocked and Node 22 unpublished.
	if len(choices.Languages) != 1 || choices.Languages[0].Lang != "python" || choices.Languages[0].Default == nil || *choices.Languages[0].Default != "3.12.8" ||
		len(choices.Languages[0].Versions) != 2 || choices.Languages[0].Versions[0].Version != "3.13.1" {
		t.Errorf("languages = %+v", choices.Languages)
	}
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
	for _, c := range choices.Templates {
		switch c.Id {
		case "base":
			if c.Version != "1" || c.Status != "current" || c.ForAnalysts || c.Vulnerabilities == nil || c.Vulnerabilities.High != 2 || c.Vulnerabilities.Low != 5 {
				t.Errorf("base = %+v, want version 1 (2 is blocked) with its scan", c)
			}
		case "gpu":
			if !c.ForAnalysts || c.Vulnerabilities != nil {
				t.Errorf("gpu = %+v, want for analysts (python-data) and no scan", c)
			}
		}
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
	rec = sendJSONKeyed(s, "/api/igloos", "", `{"name":"risk-model","template_id":"gpu","settings":{"igloos.cores":8},"runtimes":{"python":"3.11.11"}}`, dave)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"field":"igloos.cores"`) || !strings.Contains(rec.Body.String(), `"field":"template_id"`) ||
		!strings.Contains(rec.Body.String(), `"field":"runtimes"`) {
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
	var cores, chosen string
	if err := pool.QueryRow(t.Context(), "SELECT settings_json->>'igloos.cores', runtimes_json::text FROM igloos WHERE name = 'risk-model'").Scan(&cores, &chosen); err != nil ||
		cores != "2" || chosen != `{"python": {"source": "policy", "version": "3.12.8"}}` {
		t.Fatalf("stored cores %q, languages %s, %v", cores, chosen, err)
	}

	for _, c := range []struct {
		body string
		want int
	}{
		{`{"name":"second","template_id":"base","settings":{}}`, http.StatusConflict}, // one running already
		{`{"name":"Bad Name","template_id":"base","settings":{}}`, http.StatusBadRequest},
		{`{"name":"third","template_id":"base","repos":[{"provider":"github","repo":"firm/secret"}],"settings":{}}`, http.StatusNotFound},
		{`{"name":"third","template_id":"base","settings":[]}`, http.StatusBadRequest},
		{`{"name":"third","template_id":"base","settings":{},"runtimes":{"node":"22.12.0"}}`, http.StatusUnprocessableEntity}, // unpublished
	} {
		if rec := sendJSONKeyed(s, "/api/igloos", "", c.body, dave); rec.Code != c.want {
			t.Errorf("%s = %d %s, want %d", c.body, rec.Code, rec.Body, c.want)
		}
	}
	// A newer current base: the igloo on version 1 is told of it; once version 1
	// is blocked, it is told when it will be stopped (spec §12.7).
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid, built_at) VALUES ('base', '3', 'Base', 'base', 'current', 9004, now() + interval '2 days');
		UPDATE templates SET status = 'blocked', blocked_at = now() WHERE id = 'base' AND version = '1'`); err != nil {
		t.Fatal(err)
	}
	list := decode[ListIgloos200JSONResponse](t, send(s, http.MethodGet, "/api/igloos", "", dave))
	if len(list.Igloos) != 1 || list.Igloos[0].TemplateUpdate == nil || *list.Igloos[0].TemplateUpdate != "3" || list.Igloos[0].TemplateBlockedUntil == nil {
		t.Errorf("igloos = %+v, want update 3 and a stop time", list.Igloos)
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

// An igloo that runs RStudio gets R, the policy's default, even when the
// person chose no R (spec §12.15: RStudio cannot start without it).
func TestAnIglooWithRStudioGetsR(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.runtimes = runtimes.New(pool)
	if _, err := pool.Exec(t.Context(), strings.ReplaceAll(`
		INSERT INTO templates (id, version, name, flavour, status, vmid, apps) VALUES ('plus', '1', 'Plus', 'data-plus', 'current', 9000, '{vscode,rstudio}');
		INSERT INTO runtimes (lang, version, status, artifact_ref, sha256, signature_ok, published_at) VALUES
			('r', '4.5.1', 'supported', $1, $1, false, now()), ('r', '4.6.2', 'current', $1, $1, false, now());
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('R', 'grant',
			'{"igloos.max_igloos": 2, "igloos.max_running_igloos": 2, "igloos.allowed_templates": ["plus"], "workspace.apps": ["vscode", "rstudio"],
			  "runtimes.allowed": {"r": ["4.*"]}, "runtimes.defaults": {"r": "4.5"}}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`, "$1", "'"+strings.Repeat("b", 64)+"'")); err != nil {
		t.Fatal(err)
	}
	body := `{"name":"stats","template_id":"plus","settings":{"workspace.apps":["vscode","rstudio"]},"runtimes":{}}`
	if rec := sendJSONKeyed(s, "/api/igloos", "", body, dave); rec.Code != http.StatusAccepted {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var chosen string
	if err := pool.QueryRow(t.Context(), "SELECT runtimes_json::text FROM igloos").Scan(&chosen); err != nil || chosen != `{"r": {"source": "policy", "version": "4.5.1"}}` {
		t.Fatalf("languages %s, %v", chosen, err)
	}
}
