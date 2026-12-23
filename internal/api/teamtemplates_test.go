package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// teamIgloo is Alice's stopped igloo alpha, where everyone may publish team
// templates with an approval, and the group Quants of Alice and Erin, which Dave
// owns.
func teamIgloo(t *testing.T, s *Server, pool *pgxpool.Pool) (id, quants string) {
	t.Helper()
	id = copyIgloo(t, s, pool, "off")
	g := groups.New(pool)
	s.igloos.Groups, s.igloos.Barriers, s.igloos.Notices = g, barriers.New(pool, g), notify.New(pool)
	run(t, pool, `UPDATE policies SET fields = fields || '{"templates.publish_team": "owner_approval", "templates.max_team_templates": 2}' WHERE name = 'All'`)
	run(t, pool, `UPDATE templates SET package_manifest_json = '{"dpkg":[{"name":"git","version":"1"},{"name":"vim","version":"9"}]}'`)
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`).Scan(&quants); err != nil {
		t.Fatal(err)
	}
	run(t, pool, `INSERT INTO group_members (group_id, user_id) SELECT $1, id FROM users WHERE display_name IN ('Alice Adams', 'Erin Evans')`, quants)
	run(t, pool, `INSERT INTO group_owners (group_id, user_id) SELECT $1, id FROM users WHERE display_name = 'Dave Diaz'`, quants)
	return id, quants
}

func run(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// packed is what the leader does with every publishing that was asked for.
func packed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	run(t, pool, `UPDATE template_publishes SET status = 'waiting', template_vmid = 20050, disk_gb = 12, enrol_key_hash = '\x01', scanned_at = now(),
		clean_json = '{"items":[{"what":"ssh","files":2,"bytes":300}],"kept_work":false}',
		manifest_json = '{"dpkg":[{"name":"git","version":"2"},{"name":"jq","version":"1.7"}],"pip":[{"name":"polars","version":"1.0"}]}',
		vuln_summary_json = '{"scanner":"trivy","counts":{"high":1},"fixable":{},"top":[]}' WHERE status = 'queued'`)
}

func TestATeamTemplateIsPublishedApprovedAndUsed(t *testing.T) {
	s, pool := authServer(t)
	alice, bob, dave, erin := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "erin")
	id, quants := teamIgloo(t, s, pool)
	at := "/api/igloos/" + id + "/publish-template"

	c := decode[PublishTemplateChoices](t, call(s, http.MethodGet, at, alice))
	if !c.May || c.Mode != "owner_approval" || c.BasedOn != "base 1" || !c.MayKeepWork || c.Used != 0 || c.Max != 2 || len(c.Templates) != 0 ||
		!slices.ContainsFunc(c.Groups, func(g NamedRef) bool { return g.Name == "Quants" }) || slices.ContainsFunc(c.Groups, func(g NamedRef) bool { return g.Name == "Everyone" }) {
		t.Errorf("choices: %+v", c)
	}
	body := `{"name":"quant-base","description":"Our packages","note":"First","group":"` + quants + `","groups":["` + quants + `"]}`
	for _, req := range []struct{ method, body string }{{http.MethodGet, ""}, {http.MethodPost, body}} {
		if rec := send(s, req.method, at, req.body, bob); rec.Code != http.StatusNotFound {
			t.Errorf("%s by Bob = %d %s", req.method, rec.Code, rec.Body)
		}
	}
	rec := send(s, http.MethodPost, at, body, alice)
	x := decode[TemplatePublish](t, rec)
	if rec.Code != http.StatusAccepted || x.Status != "queued" || x.Name != "quant-base" || !x.MayWithdraw || x.MayDecide || len(x.Groups) != 1 || x.Groups[0].Owners != 1 || x.Groups[0].Decision != "none" {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body)
	}
	if c := decode[PublishTemplateChoices](t, call(s, http.MethodGet, at, alice)); c.May || deref(c.Code) != "publishing" || c.Publish == nil || c.Used != 1 {
		t.Errorf("choices meanwhile: %+v", c)
	}
	packed(t, pool)

	todo := decode[ListApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals", dave)).Approvals
	link := "/team-templates?publish=" + x.Id.String()
	if len(todo) != 1 || todo[0].Kind != ApprovalKindTemplate || todo[0].Subject != "quant-base" || todo[0].Requester != "Alice Adams" || todo[0].Link != link {
		t.Errorf("Dave's approvals: %+v", todo)
	}
	one := "/api/template-publishes/" + x.Id.String()
	d := decode[TemplatePublish](t, call(s, http.MethodGet, one, dave))
	want := []string{"apt git 1 2", "apt jq  1.7", "apt vim 9 ", "python polars  1.0"}
	var got []string
	for _, p := range deref(d.Packages) {
		got = append(got, string(p.From)+" "+p.Name+" "+deref(p.Was)+" "+deref(p.Now))
	}
	if !d.MayDecide || d.MayWithdraw || !slices.Equal(got, want) || len(deref(d.Cleaned)) != 1 || (*d.Cleaned)[0].Kind != "ssh" || d.Vulnerabilities == nil || d.Vulnerabilities.Counts.High != 1 {
		t.Errorf("what Dave looks at: %+v, packages %q", d, got)
	}
	if rec := call(s, http.MethodGet, one, erin); rec.Code != http.StatusNotFound {
		t.Errorf("Erin, a member, reads the publishing = %d", rec.Code)
	}
	for name, c := range map[string]struct {
		who  *http.Cookie
		body string
		code int
		err  string
	}{
		"the author":                {alice, `{"approve":true}`, http.StatusForbidden, "not_yours"},
		"a denial without a reason": {dave, `{"approve":false}`, http.StatusUnprocessableEntity, "reason_needed"},
	} {
		if rec := send(s, http.MethodPost, one+"/decision", c.body, c.who); rec.Code != c.code || decode[Error](t, rec).Error != c.err {
			t.Errorf("%s = %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPost, one+"/withdraw", "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("Dave withdraws it = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, one+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK || decode[TemplatePublish](t, rec).Status != "published" {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, one+"/withdraw", "", alice); rec.Code != http.StatusConflict {
		t.Errorf("withdrawing it once published = %d %s", rec.Code, rec.Body)
	}

	// Its members may make igloos from it, and nobody else learns of it.
	template := x.Template
	choice := func(who *http.Cookie) *TemplateChoice {
		t.Helper()
		all := decode[GetIglooChoices200JSONResponse](t, call(s, http.MethodGet, "/api/igloos/choices", who)).Templates
		if i := slices.IndexFunc(all, func(t TemplateChoice) bool { return t.Id == template }); i >= 0 {
			return &all[i]
		}
		return nil
	}
	if c := choice(erin); c == nil || !c.Allowed || c.Team == nil || c.Team.Group != "Quants" || c.Team.Author != "Alice Adams" || c.Team.BasedOn != "base 1" || c.Team.MinDiskGb != 12 || deref(c.Team.Note) != "First" {
		t.Errorf("Erin's choice: %+v", c)
	}
	if c := choice(bob); c != nil {
		t.Errorf("Bob, who is not in the group, is offered %+v", c)
	}
	igloo := `{"name":"from-team","template_id":"` + template + `","settings":{"igloos.disk_gb":15}}`
	if rec := send(s, http.MethodPost, "/api/igloos", igloo, bob); rec.Code == http.StatusAccepted || !strings.Contains(rec.Body.String(), "You may not use this template.") {
		t.Errorf("Bob's igloo = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/igloos", igloo, erin); rec.Code != http.StatusAccepted {
		t.Errorf("Erin's igloo = %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListTeamTemplates200JSONResponse](t, call(s, http.MethodGet, "/api/team-templates", erin)); len(list.Templates) != 1 || !list.Templates[0].MayUse || list.Templates[0].MayManage || len(list.Publishes) != 0 {
		t.Errorf("Erin's team templates: %+v", list)
	}
	if list := decode[ListTeamTemplates200JSONResponse](t, call(s, http.MethodGet, "/api/team-templates", bob)); len(list.Templates) != 0 || len(list.Publishes) != 0 {
		t.Errorf("Bob's team templates: %+v", list)
	}
	for who, sees := range map[*http.Cookie]bool{erin: true, bob: false, alice: true, dave: true} {
		if me := decode[Me](t, call(s, http.MethodGet, "/api/me", who)); me.TeamTemplates == nil || *me.TeamTemplates != sees {
			t.Errorf("the link to team templates: %v, want %v", me.TeamTemplates, sees)
		}
	}
	if c := decode[PublishTemplateChoices](t, call(s, http.MethodGet, at, alice)); !c.May || len(c.Templates) != 1 || c.Templates[0].Id != template || c.Templates[0].Version != "1" || !slices.Equal(c.Templates[0].Groups, []string{"Quants"}) {
		t.Errorf("Alice's choices for the next version: %+v", c)
	}
}

func TestOnlyTheOwnersOfItsGroupLookAfterATeamTemplate(t *testing.T) {
	s, pool := authServer(t)
	alice, dave, erin, carol := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "erin"), signIn(t, s, "microsoft", "carol")
	id, quants := teamIgloo(t, s, pool)
	x := decode[TemplatePublish](t, send(s, http.MethodPost, "/api/igloos/"+id+"/publish-template", `{"name":"quant-base","group":"`+quants+`","groups":["`+quants+`"]}`, alice))
	packed(t, pool)
	if rec := send(s, http.MethodPost, "/api/template-publishes/"+x.Id.String()+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	team, admin := "/api/team-templates/"+x.Template, "/api/admin/templates/"+x.Template+"/versions/1/status"
	for _, c := range []struct {
		method, path, body string
		who                *http.Cookie
		code               int
		err                string
	}{
		{http.MethodPatch, team, `{"name":"quants","description":""}`, erin, http.StatusForbidden, "not_yours"},
		{http.MethodPatch, team, `{"name":"No!","description":""}`, dave, http.StatusUnprocessableEntity, "name"},
		{http.MethodPatch, team, `{"name":"quants","description":"","groups":[]}`, dave, http.StatusConflict, "group"},
		{http.MethodPatch, team, `{"name":"quants","description":"Ours"}`, dave, http.StatusOK, ""},
		{http.MethodPut, team + "/versions/1/status", `{"status":"blocked"}`, carol, http.StatusForbidden, "not_yours"},
		{http.MethodPut, team + "/versions/1/status", `{"status":"blocked"}`, dave, http.StatusOK, ""},
		{http.MethodPut, team + "/versions/1/status", `{"status":"current"}`, dave, http.StatusForbidden, "blocked"},
		{http.MethodPut, admin, `{"status":"current"}`, dave, http.StatusForbidden, "forbidden"},
		{http.MethodPut, admin, `{"status":"current"}`, carol, http.StatusOK, ""},
		{http.MethodDelete, team + "/versions/2", ``, dave, http.StatusNotFound, "not_found"},
		{http.MethodDelete, team + "/versions/1", ``, alice, http.StatusForbidden, "not_yours"},
		{http.MethodDelete, "/api/admin" + strings.TrimPrefix(team, "/api") + "/versions/1", ``, dave, http.StatusForbidden, "forbidden"},
	} {
		rec := send(s, c.method, c.path, c.body, c.who)
		if rec.Code != c.code || c.err != "" && decode[Error](t, rec).Error != c.err {
			t.Errorf("%s %s %s = %d %s", c.method, c.path, c.body, rec.Code, rec.Body)
		}
	}
	// A new name follows the rules of whoever gives it; the one it has stays.
	run(t, pool, `INSERT INTO naming_rules (id, name, applies_to, template, user_editable) VALUES ('teams', 'Team templates', 'template', 'tt-{name}', 'locked')`)
	run(t, pool, `UPDATE policies SET fields = fields || '{"templates.naming_rule": ["teams"]}' WHERE name = 'All'`)
	for name, want := range map[string]int{"risk-base": http.StatusUnprocessableEntity, "quants": http.StatusOK} {
		if rec := send(s, http.MethodPatch, team, `{"name":"`+name+`","description":"For all"}`, dave); rec.Code != want {
			t.Errorf("renamed to %s = %d %s", name, rec.Code, rec.Body)
		}
	}
	list := decode[ListTemplates200JSONResponse](t, call(s, http.MethodGet, "/api/admin/templates", carol)).Templates
	i := slices.IndexFunc(list, func(v TemplateVersion) bool { return v.Id == x.Template })
	if len(list) != 2 || i < 0 || list[i].Name != "quants" || list[i].Team == nil || list[i].Team.Group != "Quants" || list[1-i].Team != nil {
		t.Errorf("the admin's list: %+v", list)
	}
	if rec := send(s, http.MethodDelete, "/api/admin"+strings.TrimPrefix(team, "/api")+"/versions/1", "", carol); rec.Code != http.StatusNoContent {
		t.Errorf("Carol deletes it = %d %s", rec.Code, rec.Body)
	}
	if list := decode[ListTemplates200JSONResponse](t, call(s, http.MethodGet, "/api/admin/templates", carol)).Templates; len(list) != 1 {
		t.Errorf("after it was deleted: %+v", list)
	}
}

// A barrier that came after the request hides it from an owner on the other
// side, and the template from who could publish its next version.
func TestABarrierHidesATeamTemplateBeforeAndAfterItsApproval(t *testing.T) {
	s, pool := authServer(t)
	alice, dave, erin := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "erin")
	id, quants := teamIgloo(t, s, pool)
	run(t, pool, `WITH g AS (INSERT INTO groups (name) VALUES ('Banking') RETURNING id),
		m AS (INSERT INTO group_members (group_id, user_id) SELECT g.id, u.id FROM g, users u WHERE display_name = 'Alice Adams'),
		b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', false) RETURNING id),
		a AS (INSERT INTO barrier_sides (barrier_id, side, group_id) SELECT b.id, 'a', $1 FROM b)
		INSERT INTO barrier_sides (barrier_id, side, group_id) SELECT b.id, 'b', g.id FROM b, g`, quants)
	run(t, pool, `INSERT INTO group_members (group_id, user_id) SELECT $1, id FROM users WHERE display_name = 'Dave Diaz'`, quants)
	x := decode[TemplatePublish](t, send(s, http.MethodPost, "/api/igloos/"+id+"/publish-template", `{"name":"quant-base","group":"`+quants+`","groups":["`+quants+`"]}`, alice))
	packed(t, pool)
	at := "/api/template-publishes/" + x.Id.String()
	sees := func(want int) {
		t.Helper()
		if rec := call(s, http.MethodGet, at, dave); rec.Code != want {
			t.Errorf("Dave looks at it = %d %s", rec.Code, rec.Body)
		}
		if l := decode[ListTeamTemplates200JSONResponse](t, call(s, http.MethodGet, "/api/team-templates", dave)); len(l.Publishes) == 1 != (want == http.StatusOK) {
			t.Errorf("Dave's list: %+v", l.Publishes)
		}
	}
	sees(http.StatusOK)
	run(t, pool, `UPDATE barriers SET enabled = true`)
	sees(http.StatusNotFound)
	if rec := send(s, http.MethodPost, at+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusNotFound {
		t.Errorf("Dave approves = %d %s", rec.Code, rec.Body)
	}

	run(t, pool, `UPDATE barriers SET enabled = false`)
	if rec := send(s, http.MethodPost, at+"/decision", `{"approve":true}`, dave); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	run(t, pool, `UPDATE igloos SET owner_id = (SELECT id FROM users WHERE display_name = 'Erin Evans') WHERE id = $1`, id)
	for enabled, want := range map[bool]int{false: 1, true: 0} {
		run(t, pool, `UPDATE barriers SET enabled = $1`, enabled)
		if c := decode[PublishTemplateChoices](t, call(s, http.MethodGet, "/api/igloos/"+id+"/publish-template", erin)); len(c.Templates) != want {
			t.Errorf("with the barrier %v Erin can publish the next version of %+v", enabled, c.Templates)
		}
	}
}

func TestWhatKeepsSomeoneFromPublishingATeamTemplate(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	id, quants := teamIgloo(t, s, pool)
	at := "/api/igloos/" + id + "/publish-template"
	policy := func(fields string) {
		t.Helper()
		run(t, pool, `UPDATE policies SET fields = fields || $1::jsonb WHERE name = 'All'`, fields)
	}
	try := func(name, extra string, code int, refusal string) {
		t.Helper()
		rec := send(s, http.MethodPost, at, `{"name":"`+name+`","group":"`+quants+`","groups":["`+quants+`"]`+extra+`}`, alice)
		if rec.Code != code || decode[Error](t, rec).Error != refusal {
			t.Errorf("%s%s = %d %s, want %d %s", name, extra, rec.Code, rec.Body, code, refusal)
		}
	}
	why := func(code string) PublishTemplateChoices {
		t.Helper()
		c := decode[PublishTemplateChoices](t, call(s, http.MethodGet, at, alice))
		if c.May || string(deref(c.Code)) != code || deref(c.Why) == "" {
			t.Errorf("choices = %+v, want %s", c, code)
		}
		return c
	}

	policy(`{"templates.publish_team": "off"}`)
	why("off")
	try("quant-base", "", http.StatusForbidden, "off")
	policy(`{"templates.publish_team": "auto", "templates.require_tutorials": ["handling-firm-data"]}`)
	if c := why("tutorials"); len(c.LockedTutorials) != 1 || c.LockedTutorials[0].Id != "handling-firm-data" {
		t.Errorf("tutorials to pass: %+v", c.LockedTutorials)
	}
	try("quant-base", "", http.StatusForbidden, "tutorials")
	run(t, pool, `INSERT INTO naming_rules (id, name, applies_to, template, user_editable) VALUES ('teams', 'Team templates', 'template', 'tt-{name}', 'locked')`)
	policy(`{"templates.require_tutorials": [], "templates.naming_rule": ["teams"]}`)
	if c := decode[PublishTemplateChoices](t, call(s, http.MethodGet, at, alice)); !c.May || c.NamingRule == nil || c.NamingRule.Id != "teams" {
		t.Errorf("with a naming rule: %+v", c)
	}
	try("quant-base", "", http.StatusUnprocessableEntity, "bad_name")
	run(t, pool, `UPDATE igloos SET status = 'running' WHERE id = $1`, id)
	why("not_saved")
	try("tt-base", "", http.StatusConflict, "not_saved")
	run(t, pool, `UPDATE igloos SET status = 'saving' WHERE id = $1`, id)
	why("busy")
	try("tt-base", "", http.StatusConflict, "busy")
	run(t, pool, `UPDATE igloos SET status = 'saved' WHERE id = $1`, id)

	// The work folder of an igloo with firm data stays out of a team template.
	run(t, pool, `WITH d AS (INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable)
			VALUES ('desk', 'Desk', 'postgres', 'uat', 'confidential', ARRAY['service'], true) RETURNING id)
		INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode) SELECT $1, d.id, 'read', 'service' FROM d`, id)
	if c := decode[PublishTemplateChoices](t, call(s, http.MethodGet, at, alice)); !c.May || c.MayKeepWork {
		t.Errorf("with firm data attached: %+v", c)
	}
	try("tt-base", `,"keep_work":true`, http.StatusConflict, "data_attached")
	if rec := send(s, http.MethodPost, at, `{"name":"tt-base","group":"`+quants+`","groups":["`+quants+`"]}`, alice); rec.Code != http.StatusAccepted {
		t.Errorf("without the work folder = %d %s", rec.Code, rec.Body)
	}
}
