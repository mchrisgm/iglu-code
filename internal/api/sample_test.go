package api

import (
	"net/http"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/projects"
)

// Spec §29.1: the guided samples are offered without a policy naming them,
// a group can hide them, and making a project from one ticks "Run a sample".
func TestGuidedSamples(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO policies (name, kind, fields) VALUES ('Proj', 'grant', '{"projects.enabled": true, "projects.create_repos": true}');
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, policies p WHERE g.name = 'Everyone' AND p.name = 'Proj'`)
	offered := func() []string {
		c := decode[GetProjectChoices200JSONResponse](t, send(s, http.MethodGet, "/api/projects/choices", "", alice))
		var ids []string
		for _, tpl := range c.Templates {
			ids = append(ids, tpl.Id)
		}
		return ids
	}
	if got := offered(); !slices.Equal(got, []string{"analyst-sample", "developer-sample"}) {
		t.Errorf("offered = %v", got)
	}
	for _, ref := range offered() {
		if _, err := projects.BuiltinArchive(ref); err != nil {
			t.Error(err)
		}
	}
	step := func() (found, done bool) {
		for _, st := range decode[Onboarding](t, send(s, http.MethodGet, "/api/me/onboarding", "", alice)).Steps {
			if st.Id == "sample" {
				return true, st.Done
			}
		}
		return false, false
	}
	if found, done := step(); !found || done {
		t.Errorf("before: sample step found %v done %v", found, done)
	}
	exec(`WITH p AS (INSERT INTO projects (name, slug, owner_id) SELECT 'Sample', 'sample-s', id FROM users WHERE email ILIKE 'alice%' RETURNING id)
		INSERT INTO project_setups (project_id, location_id, naming_rule_id, template_id, provider, full_name, visibility, default_branch, repo_step, team_step, commit_step)
		SELECT id, 'l', 'r', 'analyst-sample', 'github', 'firm/s', 'private', 'main', 'done', 'skipped', 'pending' FROM p`)
	if _, done := step(); !done {
		t.Error("making a sample project did not tick the step")
	}
	exec(`UPDATE policies SET fields = fields || '{"learning.samples": false}' WHERE name = 'Proj'`)
	if got := offered(); len(got) != 0 {
		t.Errorf("hidden samples offered = %v", got)
	}
	if found, _ := step(); found {
		t.Error("hidden samples still on the checklist")
	}
}
