package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/source"
)

func TestBranchProtectionProfiles(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor
	const all = "/api/admin/branch-protection-profiles"
	expect := func(what, method, p, body string, who *http.Cookie, status int, code, field string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status {
			t.Errorf("%s: %s %s = %d %s, want %d", what, method, p, rec.Code, rec.Body, status)
			return
		}
		if code == "" {
			return
		}
		e := decode[Error](t, rec)
		var at any
		if e.Details != nil {
			at = (*e.Details)["field"]
		}
		if e.Error != code || field != "" && at != field {
			t.Errorf("%s: %s, want %s on %q", what, rec.Body, code, field)
		}
	}
	reviewed := `{"id":"reviewed","name":"Reviewed","require_pull_requests":true,"min_reviewers":1,"block_force_push":true}`
	expect("an auditor creates", http.MethodPost, all, reviewed, erin, http.StatusForbidden, "forbidden", "")
	expect("create", http.MethodPost, all, reviewed, carol, http.StatusCreated, "", "")
	expect("no rules", http.MethodPost, all, `{"id":"none","name":"None","require_pull_requests":false,"min_reviewers":0,"block_force_push":false}`, carol, http.StatusUnprocessableEntity, "invalid", "require_pull_requests")
	expect("force pushes only", http.MethodPost, all, `{"id":"force","name":"No force pushes","require_pull_requests":false,"min_reviewers":0,"block_force_push":true}`, carol, http.StatusCreated, "", "")
	if got := decode[ListBranchProtectionProfiles200JSONResponse](t, send(s, http.MethodGet, all, "", erin)); len(got.Profiles) != 2 || got.Identities.Github || got.Identities.AzureDevops {
		t.Errorf("profiles = %+v", got)
	}

	const locs = "/api/admin/repo-locations"
	ado := func(profile string) string {
		return `{"id":"quant","name":"Quant","provider":"azure_devops","org":"firm","ado_project":"QuantResearch","branch_protection_profile_id":"` + profile + `"}`
	}
	expect("a profile that is not there", http.MethodPost, locs, ado("gone"), carol, http.StatusUnprocessableEntity, "invalid", "branch_protection_profile_id")
	expect("one Azure DevOps cannot apply", http.MethodPost, locs, ado("force"), carol, http.StatusUnprocessableEntity, "invalid", "branch_protection_profile_id")
	expect("one it can", http.MethodPost, locs, ado("reviewed"), carol, http.StatusCreated, "", "")
	// The profile may not become one its locations cannot apply, or go.
	expect("loosened under it", http.MethodPut, all+"/reviewed", `{"name":"Reviewed","require_pull_requests":false,"min_reviewers":0,"block_force_push":true,"version":1}`, carol, http.StatusUnprocessableEntity, "invalid", "block_force_push")
	expect("deleted under it", http.MethodDelete, all+"/reviewed", "", carol, http.StatusConflict, "in_use", "")
	expect("changed", http.MethodPut, all+"/reviewed", `{"name":"Reviewed","require_pull_requests":true,"min_reviewers":2,"block_force_push":true,"version":1}`, carol, http.StatusOK, "", "")
	expect("changed from an old copy", http.MethodPut, all+"/reviewed", `{"name":"Reviewed","require_pull_requests":true,"min_reviewers":3,"block_force_push":true,"version":1}`, carol, http.StatusConflict, "stale", "")
	expect("delete", http.MethodDelete, all+"/force", "", carol, http.StatusNoContent, "", "")
}

// guarded answers as a provider that protects branches, in turn.
type guarded struct {
	answers []error
	asked   []source.Target
	rules   source.Rules
}

func (g *guarded) SetUp(context.Context) bool { return true }

func (g *guarded) Protect(_ context.Context, t source.Target, r source.Rules) error {
	err := g.answers[len(g.asked)]
	g.asked, g.rules = append(g.asked, t), r
	return err
}

func TestANewRepositorysBranchIsProtectedAfterItsFirstCommit(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	s.source = source.New(map[string]source.Provider{source.GitHub: source.MockProvider{Name: source.GitHub, Prefix: "tok", Made: &source.MockMade{}}},
		func(context.Context, string, string) (string, error) { return "tok", nil }, sourceEnts{})
	provider := &guarded{answers: []error{source.ErrNoBranch, errors.New("GitHub refused"), nil}}
	guard := &projects.BranchGuard{Projects: s.projects, Protections: s.protections, Audit: s.audit, Providers: map[string]source.Protector{source.GitHub: provider}}
	s.branchGuard = guard
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO naming_rules (id, name, applies_to, template) VALUES ('repos', 'Repos', 'repo', '{project|kebab}');
		INSERT INTO branch_protection_profiles (id, name, min_reviewers, required_checks) VALUES ('reviewed', 'Reviewed', 2, '{code quality}');
		INSERT INTO repo_locations (id, name, provider, org, branch_protection_profile_id) VALUES ('ds', 'Data Science', 'github', 'firm-ds', 'reviewed');
		INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.max_projects": 5, "source.git_push": true,
			"projects.create_repos": true, "projects.repo_locations": ["ds"], "projects.naming_rules": ["repos"], "projects.repo_templates": ["blank"]}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/projects", `{"name":"Risk Lab","new_repo":{"location":"ds","template":"blank"}}`, alice)
	p := decode[ProjectDetail](t, rec)
	if rec.Code != http.StatusCreated || p.Setup == nil || p.Setup.ProtectStep != SetupStepPending || deref(p.Setup.ProtectionProfile) != "reviewed" {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	page := "/api/projects/" + p.Id.String()
	step := func(want SetupStep, asked int) *ProjectSetup {
		t.Helper()
		st := decode[ProjectDetail](t, send(s, http.MethodGet, page, "", alice)).Setup
		if st.ProtectStep != want || len(provider.asked) != asked {
			t.Errorf("step = %s (%s) after %d calls, want %s after %d", st.ProtectStep, st.ProtectProblem, len(provider.asked), want, asked)
		}
		return st
	}
	tick := func() {
		t.Helper()
		if err := guard.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	retry := func(status int) {
		t.Helper()
		if rec := send(s, http.MethodPost, page+"/retry", "", alice); rec.Code != status {
			t.Errorf("retry = %d %s, want %d", rec.Code, rec.Body, status)
		}
	}

	// Nothing is asked of the provider before the starter is in.
	tick()
	step(SetupStepPending, 0)
	retry(http.StatusConflict)
	if err := s.projects.SetCommitStep(t.Context(), p.Id.String(), projects.StepDone, ""); err != nil {
		t.Fatal(err)
	}
	// The branch is not there yet, and is not looked for again at once.
	tick()
	tick()
	step(SetupStepPending, 1)
	if _, err := pool.Exec(t.Context(), `UPDATE project_setups SET protect_checked_at = now() - interval '2 minutes'`); err != nil {
		t.Fatal(err)
	}
	tick()
	if st := step(SetupStepFailed, 2); st.ProtectProblem == "" || st.Problem != "" {
		t.Errorf("problems = %q and %q", st.ProtectProblem, st.Problem)
	}
	if a := decode[ProjectDetail](t, send(s, http.MethodGet, page, "", alice)).Activity; a[0].Action != "project.protection_apply" || !a[0].Failed || a[1].Failed {
		t.Errorf("activity = %+v, want the failed step told apart", a)
	}
	tick()
	step(SetupStepFailed, 2)
	retry(http.StatusOK)
	step(SetupStepDone, 3)
	retry(http.StatusConflict)
	if provider.asked[2] != (source.Target{Org: "firm-ds", Name: "risk-lab", Branch: "main"}) || provider.rules.MinReviewers != 2 || len(provider.rules.Checks) != 1 || !provider.rules.BlockForcePush {
		t.Errorf("asked for %+v on %+v", provider.rules, provider.asked[2])
	}

	// Without an identity the step is skipped, says so, and can run later.
	if _, err := pool.Exec(t.Context(), `UPDATE project_setups SET protect_step = 'pending', protect_checked_at = NULL`); err != nil {
		t.Fatal(err)
	}
	guard.Providers = nil
	tick()
	if st := step(SetupStepSkipped, 3); st.ProtectProblem == "" {
		t.Error("a skipped step gives no warning")
	}
	guard.Providers = map[string]source.Protector{source.GitHub: &source.MockProtector{}}
	retry(http.StatusOK)
	step(SetupStepDone, 3)

	rows, err := pool.Query(t.Context(), `SELECT action || ' ' || outcome || CASE WHEN actor_user_id IS NULL THEN '' ELSE ' by a person' END FROM audit_events WHERE action LIKE 'project.protection%' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		got = append(got, a)
	}
	want := []string{"project.protection_apply failure", "project.protection_apply success by a person", "project.protection_skip failure", "project.protection_apply success by a person"}
	if len(got) != len(want) {
		t.Fatalf("audited = %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("audited = %q, want %q", got, want)
			break
		}
	}
}
