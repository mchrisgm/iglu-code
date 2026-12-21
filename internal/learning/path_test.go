package learning

import (
	"slices"
	"testing"
)

func TestThePathPutsRequiredThenPinnedThenTheRest(t *testing.T) {
	c, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	f := facts(map[string]any{
		"learning.required_tutorials": []map[string]any{{"id": "handling-firm-data", "due_days": 14}, {"id": "no-such-tutorial"}},
		"hosting.enabled":             true,
		"igloos.max_igloos":           2,
		"workspace.apps":              []string{"jupyterlab"},
	})
	pinned := []PathStep{{ID: "share-dashboard", Reason: "Pinned by Analysts"}, {ID: "live-console", Reason: "Pinned by Analysts"}}
	path := c.Path(f, AudiencesOf("analyst", false, nil), pinned, func(id string) bool { return id == "welcome" })
	at := map[string]PathStep{}
	var ids []string
	for _, s := range path {
		if _, dup := at[s.ID]; dup {
			t.Errorf("%s twice", s.ID)
		}
		at[s.ID] = s
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids[:4], []string{"handling-firm-data", "no-such-tutorial", "share-dashboard", "live-console"}) {
		t.Errorf("path starts %v", ids[:4])
	}
	for id, want := range map[string]PathStep{
		"handling-firm-data": {Included: true, Reason: "Required by policy"},
		"no-such-tutorial":   {Reason: "Not in the tutorial library"},
		"share-dashboard":    {Included: true, Reason: "Pinned by Analysts"},
		"live-console":       {Reason: "Needs access this person does not have"},
		"welcome":            {Reason: "Already passed"},
		"notebook-basics":    {Included: true, Reason: "For what you can use"},
		"first-igloo":        {Included: true, Reason: "For everyone"},
	} {
		want.ID = id
		if at[id] != want {
			t.Errorf("%s = %+v, want %+v", id, at[id], want)
		}
	}
	// Written for developers, or needing what this analyst lacks: not offered at all.
	for _, id := range []string{"clone-commit-push", "work-in-rstudio", "manage-team-quotas"} {
		if _, ok := at[id]; ok {
			t.Errorf("%s is on an analyst's path", id)
		}
	}
	if aud := AudiencesOf("", true, []string{"changes.approve"}); !slices.Contains(aud, "group_owner") || !slices.Contains(aud, "approver") || slices.Contains(aud, "developer") {
		t.Errorf("audiences = %v", aud)
	}
}
