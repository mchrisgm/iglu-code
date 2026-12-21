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

func TestBadExpressionsAreRefusedWhenSaved(t *testing.T) {
	for _, expr := range []string{"nope.field", "igloos.max_igloos +", "1 + 2", "'x'", "size('" + string(make([]byte, 600)) + "')"} {
		if checkExpr(expr) == nil {
			t.Errorf("%q accepted", expr)
		}
	}
}
