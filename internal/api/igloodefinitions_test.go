package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func sendYAML(s *Server, target, body string, who *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, bytes.NewReader([]byte(body)))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/yaml")
	req.AddCookie(who)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestASettingsFileBecomesASavedDefinitionToProvision(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	nina := signIn(t, s, "microsoft", "nina")
	ctx := t.Context()
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 2, "igloos.max_running_igloos": 2, "igloos.cores": 4, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	var igloo string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, template_id, settings_json) VALUES ($1, 'daves-lab', 'base', '{"igloos.cores": 2}') RETURNING id::text`,
		userID(t, pool, "Dave Diaz")).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	file := call(s, http.MethodGet, "/api/igloos/"+igloo+"/export-settings", dave).Body.String()

	if rec := sendYAML(s, "/api/igloos/import-settings", file+"colour: blue\n", nina); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_file") {
		t.Fatalf("an unknown field = %d %s", rec.Code, rec.Body)
	}
	// Nina imports Dave's file: the definition is hers, whoever it names.
	rec := sendYAML(s, "/api/igloos/import-settings", strings.Replace(file, "cores: 2", "cores: 3", 1), nina)
	d := decode[IglooDefinition](t, rec)
	if rec.Code != http.StatusCreated || d.Name != "daves-lab" || d.TemplateId != "base" || d.Settings["igloos.cores"] != float64(3) {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListIglooDefinitions200JSONResponse](t, call(s, http.MethodGet, "/api/me/igloo-definitions", dave)); len(list.Definitions) != 0 {
		t.Fatalf("Dave sees Nina's definition: %+v", list)
	}
	path := "/api/me/igloo-definitions/" + d.Id.String()
	if rec := send(s, http.MethodPost, path+"/provision", "", dave); rec.Code != http.StatusNotFound {
		t.Fatalf("someone else's definition = %d", rec.Code)
	}
	rec = send(s, http.MethodPost, path+"/provision", "", nina)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"name":"daves-lab"`) {
		t.Fatalf("provision = %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListIglooDefinitions200JSONResponse](t, call(s, http.MethodGet, "/api/me/igloo-definitions", nina)); len(list.Definitions) != 0 {
		t.Fatalf("the definition stays after provisioning: %+v", list)
	}
	var cores string
	if err := pool.QueryRow(ctx, `SELECT settings_json->>'igloos.cores' FROM igloos WHERE owner_id = $1`, userID(t, pool, "Nina Nash")).Scan(&cores); err != nil || cores != "3" {
		t.Fatalf("Nina's igloo cores = %q %v", cores, err)
	}

	// A definition beyond the person's entitlements is refused when provisioned, and kept.
	d = decode[IglooDefinition](t, sendYAML(s, "/api/igloos/import-settings", strings.Replace(strings.Replace(file, "cores: 2", "cores: 16", 1), "daves-lab", "big-lab", 1), nina))
	path = "/api/me/igloo-definitions/" + d.Id.String()
	if rec := send(s, http.MethodPost, path+"/provision", "", nina); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("beyond the entitlements = %d %s", rec.Code, rec.Body)
	}
	// The data a definition attaches is checked when it is provisioned.
	d = decode[IglooDefinition](t, sendYAML(s, "/api/igloos/import-settings", strings.Replace(file, "daves-lab", "data-lab", 1)+"data:\n  - source: nope\n    mode: read\n", nina))
	if len(d.Data) != 1 || d.Data[0].Source != "nope" {
		t.Fatalf("the definition's data = %+v", d)
	}
	if rec := send(s, http.MethodPost, "/api/me/igloo-definitions/"+d.Id.String()+"/provision", "", nina); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "data_not_allowed") {
		t.Fatalf("a source Nina may not attach = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, path, "", nina); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, path, "", nina); rec.Code != http.StatusNotFound {
		t.Fatalf("delete again = %d", rec.Code)
	}
}

func TestADefinitionsSitesAreHostedWhenItIsProvisioned(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	igloo := hostingIgloo(t, s, pool)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 3, "igloos.max_running_igloos": 3, "igloos.cores": 4, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';
		UPDATE igloos SET template_id = 'base'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/igloos/"+igloo+"/sites", `{"name":"pricing","type":"live_port","port":8501}`, alice); rec.Code != http.StatusCreated {
		t.Fatalf("site = %d %s", rec.Code, rec.Body)
	}
	file := call(s, http.MethodGet, "/api/igloos/"+igloo+"/export-settings", alice).Body.String()
	if !strings.Contains(file, "name: pricing") || !strings.Contains(file, "port: 8501") {
		t.Fatalf("the file has no sites: %s", file)
	}
	// Under another name, with one site whose name is still taken.
	file = strings.Replace(file, "name: risk\n", "name: risk-copy\n", 1)
	file = strings.Replace(file, "sites:\n", "sites:\n  - {name: pricing-copy, type: live_port, port: 8502, exposure: private}\n", 1)
	d := decode[IglooDefinition](t, sendYAML(s, "/api/igloos/import-settings", file, alice))
	if len(d.Sites) != 2 {
		t.Fatalf("definition sites = %+v from %s", d.Sites, file)
	}
	rec := send(s, http.MethodPost, "/api/me/igloo-definitions/"+d.Id.String()+"/provision", "", alice)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"sites_not_hosted":[{"message":`) || !strings.Contains(rec.Body.String(), `"name":"pricing"}]`) {
		t.Fatalf("provision = %d %s", rec.Code, rec.Body)
	}
	var hosted string
	if err := pool.QueryRow(t.Context(), `SELECT s.name FROM sites s JOIN igloos i ON i.id = s.igloo_id WHERE i.name = 'risk-copy'`).Scan(&hosted); err != nil || hosted != "pricing-copy" {
		t.Fatalf("hosted = %q, %v", hosted, err)
	}
}

func TestADefinitionsJobsAreMadeAgainSwitchedOff(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	igloo := jobIglooOf(t, s, pool, "on")
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Room', 'grant',
			'{"igloos.max_igloos": 3, "igloos.max_running_igloos": 3, "igloos.cores": 4, "igloos.allowed_templates": ["base"], "jobs.jobs": "scheduled"}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';
		UPDATE igloos SET template_id = 'base', settings_json = '{}'`); err != nil {
		t.Fatal(err)
	}
	for _, draft := range []string{
		`{"name":"Nightly","type":"scheduled","argv":["python","nav.py","--day","today"],"cron":"30 6 * * 1-5","tz":"Europe/London","ends_on":"2031-03-01","timeout_minutes":45,"env":{"DESK":"rates"},"notify_on":[],"output_files":["out/*.csv"]}`,
		`{"name":"Report","type":"notebook","notebook":"/home/dev/work/report.ipynb","params":{"rows":1000000,"live":true},"timeout_minutes":10,"after_run":"save_and_stop"}`,
	} {
		if rec := send(s, http.MethodPost, "/api/igloos/"+igloo+"/jobs", draft, bob); rec.Code != http.StatusCreated {
			t.Fatalf("job = %d %s", rec.Code, rec.Body)
		}
	}
	file := call(s, http.MethodGet, "/api/igloos/"+igloo+"/export-settings", bob).Body.String()
	var name string
	if err := pool.QueryRow(t.Context(), `SELECT name FROM igloos WHERE id::text = $1`, igloo).Scan(&name); err != nil {
		t.Fatal(err)
	}
	copied := strings.Replace(file, "name: "+name+"\n", "name: lab-copy\n", 1)
	if rec := sendYAML(s, "/api/igloos/import-settings", strings.Replace(copied, "\"2031-03-01\"", "March", 1), bob); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Nightly") {
		t.Errorf("a day that is none = %d %s", rec.Code, rec.Body)
	}
	// Longer than the policies allow, so this one is left out and named.
	d := decode[IglooDefinition](t, sendYAML(s, "/api/igloos/import-settings", strings.Replace(copied, "jobs:\n", "jobs:\n  - {name: Too long, run: [sleep], timeout_minutes: 9999}\n", 1), bob))
	if len(d.Jobs) != 3 {
		t.Fatalf("definition jobs = %+v from %s", d.Jobs, copied)
	}
	rec := send(s, http.MethodPost, "/api/me/igloo-definitions/"+d.Id.String()+"/provision", "", bob)
	made := decode[ProvisionedIgloo](t, rec)
	if rec.Code != http.StatusAccepted || made.JobsNotAdded == nil || len(*made.JobsNotAdded) != 1 || (*made.JobsNotAdded)[0].Name != "Too long" {
		t.Fatalf("provision = %d %s", rec.Code, rec.Body)
	}
	got := decode[ListIglooJobs200JSONResponse](t, call(s, http.MethodGet, "/api/igloos/"+made.Id.String()+"/jobs", bob)).Jobs
	if len(got) != 2 {
		t.Fatalf("jobs = %+v", got)
	}
	night, report := got[0], got[1]
	if night.Enabled || night.NextRunAt != nil || night.Type != "scheduled" || night.Cron != "30 6 * * 1-5" || night.Tz != "Europe/London" || night.EndsOn == nil ||
		!slices.Equal(night.Argv, []string{"python", "nav.py", "--day", "today"}) || night.Env["DESK"] != "rates" || len(night.NotifyOn) != 0 || night.TimeoutMinutes != 45 {
		t.Errorf("the scheduled job %+v", night)
	}
	if report.Enabled || report.Type != "notebook" || report.Params["rows"] != float64(1000000) || report.Params["live"] != true || report.AfterRun != "save_and_stop" {
		t.Errorf("the notebook job %+v", report)
	}
}

func TestAnAdminBuildsSomeonesSavedIgloo(t *testing.T) {
	s, pool := changeServer(t)
	alice, nina := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "nina")
	carol := signIn(t, s, "microsoft", "carol")
	ctx := t.Context()
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant',
			'{"igloos.max_igloos": 1, "igloos.max_running_igloos": 1, "igloos.cores": 4, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	ninaID, carolID := userID(t, pool, "Nina Nash"), userID(t, pool, "Carol Clark")
	save := func(name, cores string) string {
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO igloo_definitions (owner_id, name, template_id, settings_json)
			VALUES ($1, $2, 'base', jsonb_build_object('igloos.cores', $3::int)) RETURNING id::text`, ninaID, name, cores).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	lab, big := save("ninas-lab", "2"), save("big-lab", "16")
	path := "/api/admin/users/" + ninaID + "/igloo-definitions"

	// Without igloos.control over her, her definitions are not theirs to see or build.
	for _, who := range []*http.Cookie{alice, nina} {
		if rec := call(s, http.MethodGet, path, who); rec.Code != http.StatusForbidden {
			t.Fatalf("list without igloos.control = %d %s", rec.Code, rec.Body)
		}
		if rec := send(s, http.MethodPost, path+"/"+lab+"/provision", "", who); rec.Code != http.StatusForbidden {
			t.Fatalf("build without igloos.control = %d %s", rec.Code, rec.Body)
		}
	}
	if list := decode[ListUserIglooDefinitions200JSONResponse](t, call(s, http.MethodGet, path, carol)); len(list.Definitions) != 2 {
		t.Fatalf("Nina's definitions = %+v", list)
	}
	// The count beside her name is what the button on the Users page shows by.
	if users := decode[ListUsers200JSONResponse](t, call(s, http.MethodGet, "/api/admin/users?q=nina", carol)); len(users.Users) != 1 || users.Users[0].SavedDefinitions != 2 {
		t.Fatalf("users = %+v", users)
	}
	// Nina's entitlements decide, whoever builds.
	if rec := send(s, http.MethodPost, path+"/"+big+"/provision", "", carol); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("beyond Nina's entitlements = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/"+lab+"/provision", "", carol); rec.Code != http.StatusAccepted {
		t.Fatalf("build = %d %s", rec.Code, rec.Body)
	}
	// The igloo is Nina's; the audit log names Carol for both events, and Nina is told.
	var owner string
	if err := pool.QueryRow(ctx, `SELECT owner_id::text FROM igloos WHERE name = 'ninas-lab'`).Scan(&owner); err != nil || owner != ninaID {
		t.Fatalf("owner = %q %v", owner, err)
	}
	for _, action := range []string{"igloo.create", "igloo_definition.provision"} {
		var actor, of string
		if err := pool.QueryRow(ctx, `SELECT actor_user_id::text, details_json->>'owner' FROM audit_events WHERE action = $1`, action).Scan(&actor, &of); err != nil || actor != carolID || of != ninaID {
			t.Fatalf("%s: actor %q, owner %q, %v", action, actor, of, err)
		}
	}
	var told int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE user_id = $1 AND kind = 'igloo.admin_message'`, ninaID).Scan(&told); err != nil || told != 1 {
		t.Fatalf("Nina was told %d times, %v", told, err)
	}
	if rec := send(s, http.MethodPost, path+"/"+lab+"/provision", "", carol); rec.Code != http.StatusNotFound {
		t.Fatalf("build again = %d", rec.Code)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET status = 'suspended', suspended_at = now(), suspended_reason = 'manual' WHERE id = $1`, ninaID); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, path+"/"+big+"/provision", "", carol); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "suspended") {
		t.Fatalf("for a suspended person = %d %s", rec.Code, rec.Body)
	}
}
