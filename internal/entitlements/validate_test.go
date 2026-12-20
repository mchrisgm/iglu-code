package entitlements

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

func inIgloo(defs ...registry.Definition) []registry.Definition {
	out := make([]registry.Definition, len(defs))
	for i, d := range defs {
		d.Scopes = append(slices.Clone(d.Scopes), registry.ScopeIgloo)
		out[i] = d
	}
	return out
}

func ents(s string) map[string]Field {
	out := map[string]Field{}
	for k, v := range raws(s) {
		out[k] = Field{Value: v}
	}
	return out
}

func validate(t *testing.T, defs []registry.Definition, entitled, settings string) (map[string]json.RawMessage, map[string]Violation) {
	t.Helper()
	got, violations, err := ValidateSettings(defs, ents(entitled), raws(settings))
	if err != nil {
		t.Fatal(err)
	}
	byField := map[string]Violation{}
	for i, v := range violations {
		if i > 0 && violations[i-1].Field > v.Field {
			t.Errorf("violations not in field order: %v", violations)
		}
		byField[v.Field] = v
	}
	return got, byField
}

func TestSettingsMayBeStricterButNeverExceedTheEntitlement(t *testing.T) {
	egressSets, langs := egress, runtimes
	egressSets.Elem = registry.TypeString
	langs.KeyPattern = `^[a-z]+$`
	langs.Values = &registry.Definition{Key: "version", Type: registry.TypeList, Elem: registry.TypeString, Merge: registry.MergeUnion}
	defs := inIgloo(cores, lifetime, docker, network, audit, egressSets, app, langs)
	entitled := `{"igloos.cores": 4, "igloos.max_lifetime_days": 30, "features.docker": false, "network.network_mode": "allowlist",
		"audit.command_audit": "commands", "network.egress_sets": ["pypi", "github"], "workspace.default_app": "vscode",
		"runtimes.allowed": {"python": ["3.12", "3.13"]}}`

	// Within: every value is kept as chosen.
	within := `{"igloos.cores": 2, "igloos.max_lifetime_days": 7, "features.docker": false, "network.network_mode": "none",
		"audit.command_audit": "commands", "network.egress_sets": ["pypi"], "workspace.default_app": "jupyterlab",
		"runtimes.allowed": {"python": ["3.13"]}}`
	got, violations := validate(t, defs, entitled, within)
	if len(violations) != 0 {
		t.Errorf("violations = %v, want none", violations)
	}
	for k, v := range raws(within) {
		if !same(mustDecode(t, got[k]), mustDecode(t, v)) {
			t.Errorf("%s = %s, want it kept as %s", k, got[k], v)
		}
	}

	// Beyond: each is a violation and is clamped to what the entitlement allows.
	beyond := `{"igloos.cores": 8, "igloos.max_lifetime_days": 0, "features.docker": true, "network.network_mode": "open",
		"audit.command_audit": "off", "network.egress_sets": ["pypi", "anything"], "runtimes.allowed": {"python": ["3.13"], "r": ["4.4"]}}`
	got, violations = validate(t, defs, entitled, beyond)
	want := map[string]string{
		"igloos.cores": "4", "igloos.max_lifetime_days": "30", "features.docker": "false", "network.network_mode": `"allowlist"`,
		"audit.command_audit": `"commands"`, "network.egress_sets": `["pypi"]`, "runtimes.allowed": `{"python":["3.13"]}`,
	}
	for k, w := range want {
		v, ok := violations[k]
		if !ok || v.Code != "not_entitled" || v.Message == "" || string(v.Allowed) != string(ents(entitled)[k].Value) {
			t.Errorf("%s: violation = %+v, want not_entitled naming the entitlement", k, v)
		}
		if !same(mustDecode(t, got[k]), mustDecode(t, json.RawMessage(w))) {
			t.Errorf("%s normalised to %s, want %s", k, got[k], w)
		}
	}
	if len(violations) != len(want) {
		t.Errorf("violations = %v, want exactly %d", violations, len(want))
	}
}

func TestSettingsLeftOutStartFromTheDefaultsWithinTheEntitlement(t *testing.T) {
	dialog := def("defaults.dialog", registry.TypeObject, registry.MergeFieldwise, map[string]any{}, func(d *registry.Definition) {
		d.Fields = []registry.Definition{
			{Key: "igloos.cores", Type: registry.TypeInt, Merge: registry.MergePreference},
			{Key: "network.network_mode", Type: registry.TypeEnum, Merge: registry.MergePreference, Allowed: []string{"none", "allowlist", "open"}},
		}
	})
	defs := append(inIgloo(cores, network, docker), dialog)
	got, violations := validate(t, defs,
		`{"igloos.cores": 4, "network.network_mode": "allowlist", "features.docker": true,
		  "defaults.dialog": {"igloos.cores": 2, "network.network_mode": "open"}}`, `{}`)
	if len(violations) != 0 {
		t.Errorf("violations = %v, want none for settings left out", violations)
	}
	// A default within the entitlement is taken; one beyond it is held to the entitlement; no default means the entitlement.
	for k, w := range map[string]string{"igloos.cores": "2", "network.network_mode": `"allowlist"`, "features.docker": "true"} {
		if string(got[k]) != w {
			t.Errorf("%s = %s, want %s", k, got[k], w)
		}
	}
	if _, ok := got["defaults.dialog"]; ok {
		t.Error("the defaults block is not an igloo setting")
	}
}

func TestUnknownAndMalformedSettingsAreRefused(t *testing.T) {
	defs := append(inIgloo(cores), docker) // docker is not an igloo setting here
	got, violations := validate(t, defs, `{"igloos.cores": 4, "features.docker": true}`, `{"igloos.cores": "lots", "features.docker": true, "nope": 1}`)
	if violations["igloos.cores"].Code != "invalid" || violations["features.docker"].Code != "unknown" || violations["nope"].Code != "unknown" {
		t.Errorf("violations = %v, want cores invalid, docker and nope unknown", violations)
	}
	if string(got["igloos.cores"]) != "4" {
		t.Errorf("cores = %s, want the entitlement 4 in place of a malformed value", got["igloos.cores"])
	}
	if _, ok := got["nope"]; ok {
		t.Error("an unknown setting is in the result")
	}
}

func mustDecode(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	v, err := decode(raw)
	if err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return v
}

func TestSecretsAreChosenByNameFromPatternsAndNoneByDefault(t *testing.T) {
	secrets := registry.Definition{Key: "secrets.secret_names", Type: registry.TypeList, Elem: registry.TypeString, Default: []string{},
		PickFromGlobs: true, Merge: registry.MergeUnion}
	defs := inIgloo(secrets)
	entitled := `{"secrets.secret_names": ["market-*", "trades-uat"]}`

	got, violations := validate(t, defs, entitled, `{}`)
	if len(violations) != 0 || string(got["secrets.secret_names"]) != `[]` {
		t.Errorf("no choice: %s %v", got["secrets.secret_names"], violations)
	}
	got, violations = validate(t, defs, entitled, `{"secrets.secret_names": ["market-data", "trades-uat"]}`)
	if len(violations) != 0 || string(got["secrets.secret_names"]) != `["market-data","trades-uat"]` {
		t.Errorf("chosen within the patterns: %s %v", got["secrets.secret_names"], violations)
	}
	got, violations = validate(t, defs, entitled, `{"secrets.secret_names": ["market-data", "trades-prod", "market-*"]}`)
	if v := violations["secrets.secret_names"]; v.Code != "not_entitled" || string(got["secrets.secret_names"]) != `["market-data","market-*"]` {
		t.Errorf("beyond: %s %+v", got["secrets.secret_names"], v)
	}
}
