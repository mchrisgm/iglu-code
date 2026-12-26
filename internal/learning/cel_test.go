package learning

import (
	"encoding/json"
	"testing"
)

func facts(ents map[string]any, sources ...DataSource) Facts {
	f := Facts{Entitlements: map[string]json.RawMessage{}, DataAccess: sources}
	for k, v := range ents {
		raw, _ := json.Marshal(v)
		f.Entitlements[k] = raw
	}
	return f
}

func TestExpressionsReadTheEntitlements(t *testing.T) {
	f := facts(map[string]any{
		"igloos.max_igloos": 3, "hosting.enabled": true, "hosting.max_exposure": "iglu_users",
		"workspace.apps": []string{"vscode", "jupyterlab"},
	}, DataSource{Slug: "trades-uat", Classification: "confidential", Environment: "uat"})
	for expr, want := range map[string]bool{
		"":                                             true,
		"igloos.max_igloos > 0":                        true,
		"hosting.enabled":                              true,
		"'jupyterlab' in workspace.apps":               true,
		"'rstudio' in workspace.apps":                  false,
		"hosting.max_exposure >= 'iglu_users'":         true,
		"hosting.max_exposure >= 'firm'":               false,
		"hosting.max_exposure > 'private'":             true,
		"hosting.max_exposure == 'iglu_users'":         true,
		"data_access.any(source.slug == 'trades-uat')": true,
		"data_access.any(source.slug == 'prod')":       false,
		"jobs.jobs":                                    false, // no value: does not hold
	} {
		if got := Holds(expr, f); got != want {
			t.Errorf("%q = %v, want %v", expr, got, want)
		}
	}
}

func TestExpressionsKnowAHome(t *testing.T) {
	if Holds("home", Facts{}) || !Holds("!home", Facts{}) {
		t.Error("a company counts as a home")
	}
	if !Holds("home", Facts{Home: true}) {
		t.Error("a home does not count as one")
	}
}

func TestBadExpressionsAreRefusedWhenSaved(t *testing.T) {
	for _, expr := range []string{"nope.field", "igloos.max_igloos +", "1 + 2", "'x'", "size('" + string(make([]byte, 600)) + "')",
		// A field alone that is not on or off never holds, and neither does one that is not there.
		"hosting.max_exposure", "igloos.max_igloos", "hosting.nope"} {
		if checkExpr(expr) == nil {
			t.Errorf("%q accepted", expr)
		}
	}
	for _, expr := range []string{"hosting.enabled", "!hosting.enabled", "hosting.max_exposure == 'firm'"} {
		if err := checkExpr(expr); err != nil {
			t.Errorf("%q refused: %v", expr, err)
		}
	}
}

func TestStepTextFillsTheFixedVariables(t *testing.T) {
	f := facts(map[string]any{"igloos.allowed_templates": []string{"python-data", "base"}})
	if got := Fill("Pick **{{first_entitled('templates')}}** then use {{ data.tutorial_source }}.", f); got != "Pick **python-data** then use demo-market-data." {
		t.Errorf("filled %q", got)
	}
	f.DataAccess = []DataSource{{Slug: "trades-uat"}, {Slug: "prices", Tags: []string{TutorialSafeTag}}}
	if got := Fill("{{data.tutorial_source}} {{first_entitled('apps')}}", f); got != "prices " {
		t.Errorf("filled %q", got)
	}
	for _, bad := range []string{"{{secret}}", "{{first_entitled('users')}}", "{{ data.password }}"} {
		if checkVars(bad) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
