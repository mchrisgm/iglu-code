package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/source"
)

func TestProjectWithANewRepository(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	// Only Alice's own sign-in reaches GitHub: made or read as anyone else, or
	// as Iglu itself, the repository could not be (§10.1).
	owner := userID(t, pool, "Alice Adams")
	tokens := func(_ context.Context, person, _ string) (string, error) {
		if person != owner {
			return "", errors.New("the repository is made as " + person + ", not as Alice")
		}
		return "tok", nil
	}
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok", Made: &source.MockMade{}}}, tokens, sourceEnts{})
	expect := func(what, body string, who *http.Cookie, status int, code string) []byte {
		t.Helper()
		rec := send(s, http.MethodPost, "/api/projects", body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %d %s, want %d %s", what, rec.Code, rec.Body, status, code)
		}
		return rec.Body.Bytes()
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template, user_editable) VALUES
			('ds-repos', 'Data science', 'repo', 'ds-{project|kebab}', 'editable_within_rules'),
			('igloos', 'Igloos', 'igloo', '{name}', 'locked');
		INSERT INTO repo_locations (id, name, provider, org, github_team_slug, allowed_visibilities) VALUES
			('ds', 'Data Science', 'github', 'firm-ds', 'missing', '{private,internal}'),
			('firm', 'Firm', 'github', 'firm', '', '{private}');
		INSERT INTO policies (name, kind, fields) VALUES ('NoRepos', 'grant', '{"projects.enabled": true, "projects.max_projects": 5}');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.create_repos": true, "projects.repo_locations": ["ds", "firm"],
			"projects.naming_rules": ["ds-repos"], "projects.repo_templates": ["python-package", "blank"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'NoRepos'`); err != nil {
		t.Fatal(err)
	}
	newRepo := func(extra string) string {
		return `{"name":"Risk Lab","new_repo":{"location":"ds","template":"python-package"` + extra + `}}`
	}
	expect("without create_repos", newRepo(""), alice, http.StatusForbidden, "forbidden")
	if rec := send(s, http.MethodPost, "/api/naming/preview", `{"rule":"ds-repos","project":"Risk Lab","location":"ds"}`, alice); rec.Code != http.StatusForbidden {
		t.Errorf("preview outside the rules = %d", rec.Code)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}

	// A starter is pushed as the person, so it needs source.git_push.
	expect("a starter without git_push", newRepo(""), alice, http.StatusUnprocessableEntity, "invalid")
	if _, err := pool.Exec(t.Context(), `UPDATE policies SET fields = fields || '{"source.git_push": true}' WHERE name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	// Iglu copies another repository only as a GitHub template into GitHub.
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO repo_templates (id, name, source, ref) VALUES ('ado-src', 'From Azure', 'template_repo', 'firm/QuantResearch/starter');
		UPDATE policies SET fields = fields || '{"projects.repo_templates": ["python-package", "blank", "ado-src"]}' WHERE name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	expect("an Azure DevOps source", `{"name":"X","new_repo":{"location":"ds","template":"ado-src"}}`, alice, http.StatusUnprocessableEntity, "invalid")
	expect("a location not given", `{"name":"X","new_repo":{"location":"nowhere"}}`, alice, http.StatusUnprocessableEntity, "invalid")
	expect("a template not given", `{"name":"X","new_repo":{"location":"ds","template":"react-vite"}}`, alice, http.StatusUnprocessableEntity, "invalid")
	expect("a rule for igloos", `{"name":"X","new_repo":{"location":"ds","naming_rule":"igloos"}}`, alice, http.StatusUnprocessableEntity, "invalid")
	expect("internal beyond the policy", newRepo(`,"visibility":"internal"`), alice, http.StatusUnprocessableEntity, "invalid")
	expect("an edit dropping the prefix", newRepo(`,"name":"risk-lab"`), alice, http.StatusUnprocessableEntity, "invalid")
	expect("a bad branch", newRepo(`,"default_branch":"../x"`), alice, http.StatusUnprocessableEntity, "invalid")

	// Preview checks the provider through the location.
	prev := decode[PreviewName200JSONResponse](t, send(s, http.MethodPost, "/api/naming/preview", `{"rule":"ds-repos","project":"Risk Lab","location":"ds"}`, alice))
	if prev.Name != "ds-risk-lab" || !prev.Available || prev.ProviderChecked == nil || !*prev.ProviderChecked {
		t.Errorf("preview = %+v", prev)
	}

	rec := send(s, http.MethodPost, "/api/projects", newRepo(""), alice)
	p := decode[ProjectDetail](t, rec)
	if rec.Code != http.StatusCreated || len(p.Repos) != 1 || p.Repos[0].FullName != "firm-ds/ds-risk-lab" || !p.Repos[0].Created || p.Setup == nil {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if st := p.Setup; st.RepoStep != SetupStepDone || st.TeamStep != SetupStepFailed || st.CommitStep != SetupStepPending ||
		!strings.Contains(st.Problem, "team") || st.DefaultBranch != "main" || st.Visibility != "private" {
		t.Errorf("setup = %+v", st)
	}

	// Taken at the provider: no project is left, and a suggestion comes back.
	before := decode[ListProjects200JSONResponse](t, send(s, http.MethodGet, "/api/projects", "", alice))
	body := expect("a taken name", newRepo(""), alice, http.StatusConflict, "name_taken")
	if !strings.Contains(string(body), `"suggestion":"ds-risk-lab-2"`) {
		t.Errorf("taken = %s", body)
	}
	if after := decode[ListProjects200JSONResponse](t, send(s, http.MethodGet, "/api/projects", "", alice)); len(after.Projects) != len(before.Projects) {
		t.Errorf("a project was left behind: %d then %d", len(before.Projects), len(after.Projects))
	}

	var audited string
	if err := pool.QueryRow(t.Context(), `SELECT details_json->>'template' FROM audit_events WHERE action = 'project.repo_create' AND target_id = $1`, p.Id.String()).Scan(&audited); err != nil || audited != "python-package" {
		t.Errorf("audited template = %q, %v", audited, err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE repo_templates SET suggested_igloo_template = 'data-science' WHERE id = 'python-package'`); err != nil {
		t.Fatal(err)
	}
	if got := decode[ProjectDetail](t, send(s, http.MethodGet, "/api/projects/"+p.Id.String(), "", alice)); got.Setup.IglooTemplate == nil || *got.Setup.IglooTemplate != "data-science" {
		t.Errorf("suggested igloo template = %+v", got.Setup)
	}

	// No starter, no team: nothing left pending.
	rec = send(s, http.MethodPost, "/api/projects", `{"name":"Plain","new_repo":{"location":"firm"}}`, alice)
	if plain := decode[ProjectDetail](t, rec); rec.Code != http.StatusCreated || plain.Setup.TeamStep != SetupStepSkipped || plain.Setup.CommitStep != SetupStepSkipped {
		t.Errorf("plain = %d %s", rec.Code, rec.Body)
	}
	// The repository can be cloned at once.
	if _, err := s.source.Repo(t.Context(), userID(t, pool, "Alice Adams"), "github", "firm/ds-plain"); err != nil {
		t.Errorf("new repository not cloneable: %v", err)
	}

	// Retry runs the failed team step again; still failing, it stays failed.
	path := "/api/projects/" + p.Id.String() + "/retry"
	if rec := send(s, http.MethodPost, path, "", dave); rec.Code != http.StatusNotFound {
		t.Errorf("retry by a stranger = %d", rec.Code)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE repo_locations SET github_team_slug = 'data-science' WHERE id = 'ds'`); err != nil {
		t.Fatal(err)
	}
	rec = send(s, http.MethodPost, path, "", alice)
	if got := decode[ProjectDetail](t, rec); rec.Code != http.StatusOK || got.Setup.TeamStep != SetupStepDone || got.Setup.Problem != "" {
		t.Errorf("retry = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path, "", alice); rec.Code != http.StatusConflict {
		t.Errorf("retry with nothing failed = %d", rec.Code)
	}
	// A failed initial commit is retried in a running igloo of the project.
	if err := s.projects.SetCommitStep(t.Context(), p.Id.String(), projects.StepFailed, "Repository created; initial commit failed: x"); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, path, "", alice); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "needs_igloo") {
		t.Errorf("commit retry with no igloo = %d %s", rec.Code, rec.Body)
	}
}

func TestProjectChoicesAndIglooProjects(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template) VALUES ('r1', 'One', 'repo', 'a-{project|kebab}'), ('i1', 'Igloo', 'igloo', '{name}');
		INSERT INTO repo_locations (id, name, provider, org, enabled) VALUES ('on', 'On', 'github', 'firm', true), ('off', 'Off', 'github', 'firm', false);
		INSERT INTO repo_locations (id, name, provider, org, ado_project) VALUES ('ado', 'Azure', 'azure_devops', 'firm', 'QuantResearch');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 3, "projects.create_repos": true,
			"projects.repo_locations": ["off", "on", "ado"], "projects.naming_rules": ["i1", "r1"], "projects.repo_templates": ["react-vite", "blank"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	s.noMicrosoft = true
	c := decode[GetProjectChoices200JSONResponse](t, send(s, http.MethodGet, "/api/projects/choices", "", alice))
	if me(t, s, alice).Microsoft {
		t.Error("/api/me says that Microsoft sign-in is set up")
	}
	if !c.Enabled || !c.CreateRepos || c.GitPush || c.AllowedVisibility != "private" || len(c.Locations) != 1 || c.Locations[0].Id != "on" ||
		len(c.NamingRules) != 1 || c.NamingRules[0].Id != "r1" || len(c.Templates) != 4 || c.Templates[0].Id != "react-vite" {
		t.Errorf("choices = %+v", c)
	}
	// The Azure DevOps one is there with Microsoft sign-in only (extension spec §38.1), which /api/me tells the pages.
	s.noMicrosoft = false
	if c := decode[GetProjectChoices200JSONResponse](t, send(s, http.MethodGet, "/api/projects/choices", "", alice)); len(c.Locations) != 2 || !me(t, s, alice).Microsoft {
		t.Errorf("with Microsoft: %+v", c.Locations)
	}
	p := decode[ProjectDetail](t, send(s, http.MethodPost, "/api/projects", `{"name":"Mine"}`, alice))
	body := `{"name":"proj-igloo","template_id":"base","settings":{},"project":"` + p.Id.String() + `"}`
	if rec := send(s, http.MethodPost, "/api/igloos", body, dave); rec.Code != http.StatusUnprocessableEntity || decode[Error](t, rec).Error != "invalid" {
		t.Errorf("someone else's project = %d %s", rec.Code, rec.Body)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(t.Context(), `INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		INSERT INTO policies (name, kind, fields) VALUES ('Ig', 'grant', '{"igloos.max_igloos": 2, "igloos.max_running_igloos": 1, "igloos.allowed_templates": ["base"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Ig'`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/igloos", body, alice)
	if got := decode[Igloo](t, rec); rec.Code != http.StatusAccepted || got.ProjectId == nil || got.ProjectId.String() != p.Id.String() {
		t.Fatalf("igloo for the project = %d %s", rec.Code, rec.Body)
	}
	if got := decode[ProjectDetail](t, send(s, http.MethodGet, "/api/projects/"+p.Id.String(), "", alice)); len(got.Igloos) != 1 {
		t.Errorf("the project's igloos = %+v", got.Igloos)
	}
}

// A locked rule still has a way past a taken name: the suggested one is the
// rule's own next name (spec §10.1).
func TestALockedNamingRuleTakesItsSuggestedName(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	tokens := func(context.Context, string, string) (string, error) { return "tok", nil }
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok", Made: &source.MockMade{}}}, tokens, sourceEnts{})
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template, user_editable) VALUES ('quant', 'Quant', 'repo', 'quant-{seq:3}', 'locked');
		INSERT INTO repo_locations (id, name, provider, org, allowed_visibilities) VALUES ('firm', 'Firm', 'github', 'firm', '{private}');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 9, "projects.create_repos": true,
			"projects.repo_locations": ["firm"], "projects.naming_rules": ["quant"], "projects.repo_templates": ["blank"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		name, want string
		status     int
	}{
		{"", "firm/quant-001", http.StatusCreated},
		// {seq} is the next free number, so no name needed is no collision.
		{"", "firm/quant-002", http.StatusCreated},
		{"quant-002", `"suggestion":"quant-003"`, http.StatusConflict},
		{"quant-003", "firm/quant-003", http.StatusCreated},
		{"mine", "cannot be changed", http.StatusUnprocessableEntity},
	} {
		rec := send(s, http.MethodPost, "/api/projects", `{"name":"P","new_repo":{"location":"firm","name":"`+step.name+`"}}`, alice)
		if rec.Code != step.status || !strings.Contains(rec.Body.String(), step.want) {
			t.Errorf("name %q: %d %s, want %d %s", step.name, rec.Code, rec.Body, step.status, step.want)
		}
	}
	prev := decode[PreviewName200JSONResponse](t, send(s, http.MethodPost, "/api/naming/preview", `{"rule":"quant","project":"P","location":"firm","edited":"quant-004"}`, alice))
	if len(prev.Violations) != 0 || prev.Name != "quant-004" {
		t.Errorf("preview of a suggested name = %+v", prev)
	}
}

// hangUp closes the request as the repository is made, and records whether
// the setup row is there when the team is added.
type hangUp struct {
	source.MockProvider
	hangUp  context.CancelFunc
	rowThen func()
}

func (h hangUp) Create(ctx context.Context, token string, r source.NewRepo) (source.Repo, error) {
	repo, err := h.MockProvider.Create(ctx, token, r)
	h.hangUp()
	return repo, err
}

func (h hangUp) AddTeam(ctx context.Context, token, org, team, name string) error {
	h.rowThen()
	return h.MockProvider.AddTeam(ctx, token, org, team, name)
}

// A request dropped once the repository exists still records it, and the
// setup row is saved before the team step so Retry has something to read
// (spec §10.1: nothing is silently half-done).
func TestARequestDroppedAfterTheRepositoryIsMadeIsStillRecorded(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	ctx, cancel := context.WithCancel(t.Context())
	var early string
	provider := hangUp{MockProvider: source.MockProvider{Name: source.GitHub, Prefix: "tok", Made: &source.MockMade{}}, hangUp: cancel,
		rowThen: func() {
			_ = pool.QueryRow(t.Context(), `SELECT team_step FROM project_setups`).Scan(&early)
		}}
	tokens := func(context.Context, string, string) (string, error) { return "tok", nil }
	s.source = source.New(map[string]source.Provider{source.GitHub: provider}, tokens, sourceEnts{})
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template) VALUES ('lab', 'Lab', 'repo', '{project|kebab}');
		INSERT INTO repo_locations (id, name, provider, org, github_team_slug, allowed_visibilities) VALUES ('ds', 'DS', 'github', 'firm', 'data-science', '{private}');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 3, "projects.create_repos": true,
			"projects.repo_locations": ["ds"], "projects.naming_rules": ["lab"], "projects.repo_templates": ["blank"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/projects", strings.NewReader(`{"name":"Lab","new_repo":{"location":"ds"}}`))
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(alice)
	s.ServeHTTP(httptest.NewRecorder(), req)

	var repos int
	var team string
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM project_repos), coalesce((SELECT team_step FROM project_setups), '')`).Scan(&repos, &team); err != nil {
		t.Fatal(err)
	}
	if repos != 1 || team != "done" || early != "failed" {
		t.Errorf("repos %d, team step %q then %q; want 1, done, and failed while being added", repos, early, team)
	}
}

// The sign-in token only reads Azure DevOps, so a repository is made with
// the push app's manage consent, and nothing is sent without it.
func TestANewAzureDevOpsRepositoryNeedsTheManageConsent(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	signInToken := func(context.Context, string, string) (string, error) { return "tok", nil }
	made := &source.MockMade{}
	s.source = source.New(map[string]source.Provider{source.AzureDevOps: source.MockProvider{Name: source.AzureDevOps, Prefix: "tok", Made: made}}, signInToken, sourceEnts{})
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template, user_editable) VALUES ('ado', 'ADO', 'repo', '{project|kebab}', 'locked');
		INSERT INTO repo_locations (id, name, provider, org, ado_project, allowed_visibilities) VALUES ('quant', 'Quant', 'azure_devops', 'firm', 'QuantResearch', '{private}');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 5, "projects.create_repos": true,
			"projects.repo_locations": ["quant"], "projects.naming_rules": ["ado"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	s.pushApp = mock.PushApp{}

	// A person who may not push but may create is offered the link.
	if got := decode[AdoPushLink](t, call(s, http.MethodGet, "/api/me/azure-devops-push", alice)); !got.Allowed || !got.ManageWanted || got.Manage {
		t.Errorf("before linking = %+v", got)
	}
	body := `{"name":"Risk Lab","new_repo":{"location":"quant"}}`
	rec := send(s, http.MethodPost, "/api/projects", body, alice)
	if rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "provider_link" {
		t.Fatalf("without the consent = %d %s", rec.Code, rec.Body)
	}
	login, state := startPush(t, s, alice)
	if rec := call(s, http.MethodGet, "/auth/ado-push/callback?code=alice&state="+url.QueryEscape(state), alice, login); rec.Header().Get("Location") != "/profile?push_linked=1" {
		t.Fatalf("link = %q", rec.Header().Get("Location"))
	}
	if got := decode[AdoPushLink](t, call(s, http.MethodGet, "/api/me/azure-devops-push", alice)); !got.Linked || !got.Manage {
		t.Errorf("after linking = %+v", got)
	}
	s.source.ManageTokens = signInToken
	rec = send(s, http.MethodPost, "/api/projects", body, alice)
	if p := decode[ProjectDetail](t, rec); rec.Code != http.StatusCreated || p.Repos[0].FullName != "firm/QuantResearch/risk-lab" {
		t.Errorf("with the consent = %d %s", rec.Code, rec.Body)
	}
}

// {seq} is the next free number, under a locked rule too, and a taken name's
// suggestion is one that is free.
func TestTheSequenceNumberIsTheNextFreeOne(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	tokens := func(context.Context, string, string) (string, error) { return "tok", nil }
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok", Made: &source.MockMade{}}}, tokens, sourceEnts{})
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template, user_editable) VALUES ('seq', 'Numbered', 'repo', '{project|kebab}-{seq:3}', 'locked'),
			('plain', 'Plain', 'repo', '{project|kebab}', 'locked');
		INSERT INTO repo_locations (id, name, provider, org, allowed_visibilities) VALUES ('firm', 'Firm', 'github', 'firm', '{private}');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 9, "projects.create_repos": true,
			"projects.repo_locations": ["firm"], "projects.naming_rules": ["seq", "plain"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	preview := func(rule string) PreviewName200JSONResponse {
		t.Helper()
		return decode[PreviewName200JSONResponse](t, send(s, http.MethodPost, "/api/naming/preview", `{"rule":"`+rule+`","project":"Risk Lab","location":"firm"}`, alice))
	}
	create := func(rule string) *httptest.ResponseRecorder {
		t.Helper()
		return send(s, http.MethodPost, "/api/projects", `{"name":"Risk Lab","new_repo":{"location":"firm","naming_rule":"`+rule+`"}}`, alice)
	}
	for _, want := range []string{"firm/risk-lab-001", "firm/risk-lab-002", "firm/risk-lab-003"} {
		if got := preview("seq"); "firm/"+got.Name != want || !got.Available {
			t.Errorf("preview = %s available=%v, want %s", got.Name, got.Available, want)
		}
		rec := create("seq")
		if p := decode[ProjectDetail](t, rec); rec.Code != http.StatusCreated || p.Repos[0].FullName != want {
			t.Fatalf("create = %d %s, want %s", rec.Code, rec.Body, want)
		}
	}
	// A rule without {seq}: the suggestion is free, and a locked rule takes it.
	if rec := create("plain"); rec.Code != http.StatusCreated {
		t.Fatalf("plain = %d %s", rec.Code, rec.Body)
	}
	for range 2 {
		rec := create("plain")
		var body struct{ Details struct{ Suggestion string } }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusConflict {
			t.Fatalf("taken = %d %s", rec.Code, rec.Body)
		}
		if rec := send(s, http.MethodPost, "/api/projects", `{"name":"Risk Lab","new_repo":{"location":"firm","naming_rule":"plain","name":"`+body.Details.Suggestion+`"}}`, alice); rec.Code != http.StatusCreated {
			t.Fatalf("with the suggestion %q = %d %s", body.Details.Suggestion, rec.Code, rec.Body)
		}
	}
}

// A global rule keeps a repository name unused anywhere Iglu knows of, not
// only in the location's organisation.
func TestAGlobalNamingRuleLooksAtEveryRepositoryIgluKnows(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	tokens := func(context.Context, string, string) (string, error) { return "tok", nil }
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok", Made: &source.MockMade{}}}, tokens, sourceEnts{})
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template, uniqueness) VALUES ('wide', 'Global', 'repo', '{project|kebab}', 'global');
		INSERT INTO repo_locations (id, name, provider, org, allowed_visibilities) VALUES ('loc-a', 'A', 'github', 'firm', '{private}'), ('loc-b', 'B', 'github', 'firm-ds', '{private}');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 9, "projects.create_repos": true,
			"projects.repo_locations": ["loc-a", "loc-b"], "projects.naming_rules": ["wide"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/projects", `{"name":"Risk Lab","new_repo":{"location":"loc-a"}}`, alice); rec.Code != http.StatusCreated {
		t.Fatalf("first = %d %s", rec.Code, rec.Body)
	}
	for _, body := range []string{`{"rule":"wide","project":"Risk Lab","location":"loc-b"}`, `{"rule":"wide","project":"Risk Lab"}`} {
		prev := decode[PreviewName200JSONResponse](t, send(s, http.MethodPost, "/api/naming/preview", body, alice))
		if prev.Available || prev.Suggestion == nil || *prev.Suggestion != "risk-lab-2" {
			t.Errorf("preview %s = %+v", body, prev)
		}
	}
	rec := send(s, http.MethodPost, "/api/projects", `{"name":"Risk Lab","new_repo":{"location":"loc-b"}}`, alice)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"suggestion":"risk-lab-2"`) {
		t.Errorf("elsewhere = %d %s", rec.Code, rec.Body)
	}
}

// Igloo and project names follow the person's rules for them (spec §10.1),
// with locked and editable as for site names (D-191).
func TestIglooAndProjectNamesFollowTheNamingRules(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		INSERT INTO naming_rules (id, name, applies_to, template, user_editable) VALUES
			('ig-locked', 'Igloos', 'igloo', 'ig-{name}', 'locked'), ('pj-editable', 'Projects', 'project', 'pj-{project}', 'editable_within_rules'),
			('repos', 'Repos', 'repo', '{project|kebab}', 'locked');
		INSERT INTO repo_locations (id, name, provider, org) VALUES ('firm', 'Firm', 'github', 'firm');
		INSERT INTO policies (name, kind, fields) VALUES ('Names', 'grant', '{"projects.enabled": true, "projects.max_projects": 9, "projects.create_repos": true,
			"projects.repo_locations": ["firm"], "projects.naming_rules": ["pj-editable", "repos"], "igloos.naming_rule": ["ig-locked"],
			"igloos.max_igloos": 3, "igloos.max_running_igloos": 3, "igloos.allowed_templates": ["base"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Names'`); err != nil {
		t.Fatal(err)
	}
	igloo := func(name string) *httptest.ResponseRecorder {
		return send(s, http.MethodPost, "/api/igloos", `{"name":"`+name+`","template_id":"base","settings":{}}`, alice)
	}
	if rec := igloo("my-box"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "ig-{name}") {
		t.Errorf("an igloo outside the rule = %d %s", rec.Code, rec.Body)
	}
	if rec := igloo("ig-box"); rec.Code != http.StatusAccepted {
		t.Errorf("an igloo within the rule = %d %s", rec.Code, rec.Body)
	}
	if c := decode[GetIglooChoices200JSONResponse](t, send(s, http.MethodGet, "/api/igloos/choices", "", alice)); c.NamingRule == nil || c.NamingRule.Id != "ig-locked" {
		t.Errorf("the dialog's rule = %+v", c.NamingRule)
	}
	if rec := send(s, http.MethodPost, "/api/projects", `{"name":"Risk"}`, alice); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "pj-") {
		t.Errorf("a project outside the rule = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/projects", `{"name":"pj-risk"}`, alice); rec.Code != http.StatusCreated {
		t.Errorf("a project within the rule = %d %s", rec.Code, rec.Body)
	}
	// A project rule listed first does not become the repository's default.
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok"}},
		func(context.Context, string, string) (string, error) { return "tok", nil }, sourceEnts{})
	if rec := send(s, http.MethodPost, "/api/projects", `{"name":"pj-lab","new_repo":{"location":"firm"}}`, alice); rec.Code != http.StatusCreated {
		t.Errorf("a new repository with no rule named = %d %s", rec.Code, rec.Body)
	}
}

// {name} is the project's name in the preview, as it is when the repository
// is made (spec §10.1).
func TestThePreviewFillsNameWithTheProjects(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template) VALUES ('mine', 'Mine', 'repo', '{user}-{name|kebab}');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.naming_rules": ["mine"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	got := decode[PreviewName200JSONResponse](t, send(s, http.MethodPost, "/api/naming/preview", `{"rule":"mine","project":"Risk Lab"}`, alice))
	if got.Name != "alice-risk-lab" {
		t.Errorf("preview = %q", got.Name)
	}
}

// POST /api/projects/{id}/create-repo (spec §28) makes a repository for a
// project that exists, on the same path as a new project's.
func TestANewRepositoryForAnExistingProject(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave")
	tokens := func(context.Context, string, string) (string, error) { return "tok", nil }
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok", Made: &source.MockMade{}}}, tokens, sourceEnts{})
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template, user_editable) VALUES ('ds-repos', 'Data science', 'repo', 'ds-{project|kebab}', 'editable_within_rules');
		INSERT INTO repo_locations (id, name, provider, org, github_team_slug, allowed_visibilities) VALUES ('ds', 'Data Science', 'github', 'firm-ds', 'missing', '{private}');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 5,
			"projects.repo_locations": ["ds"], "projects.naming_rules": ["ds-repos"], "projects.repo_templates": ["blank"], "source.git_push": true}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	p := decode[ProjectDetail](t, send(s, http.MethodPost, "/api/projects", `{"name":"Risk Lab"}`, alice))
	path := "/api/projects/" + p.Id.String()
	expect := func(what, body string, who *http.Cookie, status int, code string) []byte {
		t.Helper()
		rec := send(s, http.MethodPost, path+"/create-repo", body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %d %s, want %d %s", what, rec.Code, rec.Body, status, code)
		}
		return rec.Body.Bytes()
	}
	body := `{"location":"ds","template":"blank"}`
	expect("a stranger", body, dave, http.StatusNotFound, "not_found")
	expect("without create_repos", body, alice, http.StatusForbidden, "forbidden")
	if _, err := pool.Exec(t.Context(), `UPDATE policies SET fields = fields || '{"projects.create_repos": true}' WHERE name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	expect("a location not given", `{"location":"nowhere"}`, alice, http.StatusUnprocessableEntity, "invalid")

	rec := send(s, http.MethodPost, path+"/create-repo", body, alice)
	got := decode[ProjectDetail](t, rec)
	if rec.Code != http.StatusCreated || len(got.Repos) != 1 || got.Repos[0].FullName != "firm-ds/ds-risk-lab" || !got.Repos[0].Created ||
		got.Setup == nil || got.Setup.TeamStep != SetupStepFailed || got.Setup.CommitStep != SetupStepPending {
		t.Fatalf("create-repo = %d %s", rec.Code, rec.Body)
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action = 'project.repo_create' AND outcome = 'success' AND target_id = $1`, p.Id.String()).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("audited = %d, %v", audited, err)
	}
	// A project has one setup record: the first must finish before another.
	expect("an unfinished setup", `{"location":"ds","name":"ds-second"}`, alice, http.StatusConflict, "setup_unfinished")
	// Nor may another take its place while its branch is to be protected.
	s.protections = projects.NewProtections(pool)
	if _, err := s.protections.Create(t.Context(), projects.Protection{ID: "main", Name: "Main", RequirePullRequests: true, MinReviewers: 1}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ what, set, want string }{
		{"no branch to protect yet", `protection_profile_id = 'main', protect_step = 'pending'`, "setup_unfinished"},
		{"a branch left open", `protect_step = 'skipped', protect_problem = 'Nobody here may protect it.'`, "setup_unfinished"},
		{"a profile that is gone", `protection_profile_id = 'gone'`, "name_taken"},
		{"a protected branch", `protection_profile_id = 'main', protect_step = 'done', protect_problem = ''`, "name_taken"},
	} {
		if _, err := pool.Exec(t.Context(), `UPDATE project_setups SET team_step = 'done', commit_step = 'done', problem = '', `+c.set); err != nil {
			t.Fatal(err)
		}
		expect(c.what, body, alice, http.StatusConflict, c.want)
	}
	// A taken name leaves the project as it was.
	if taken := expect("a taken name", body, alice, http.StatusConflict, "name_taken"); !strings.Contains(string(taken), `"suggestion":"ds-risk-lab-2"`) {
		t.Errorf("taken = %s", taken)
	}
	rec = send(s, http.MethodPost, path+"/create-repo", `{"location":"ds","name":"ds-risk-lab-2"}`, alice)
	if got = decode[ProjectDetail](t, rec); rec.Code != http.StatusCreated || len(got.Repos) != 2 || got.Setup.FullName != "firm-ds/ds-risk-lab-2" || got.Setup.Template != nil {
		t.Fatalf("a second repository = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/archive", "", alice); rec.Code != http.StatusOK {
		t.Fatalf("archive = %d", rec.Code)
	}
	expect("an archived project", `{"location":"ds","name":"ds-third"}`, alice, http.StatusConflict, "archived")
}
