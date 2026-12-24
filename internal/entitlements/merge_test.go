package entitlements

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

var policyScope = []registry.Scope{registry.ScopeGlobal, registry.ScopePolicy}

func def(key string, typ registry.Type, merge registry.Merge, dflt any, more ...func(*registry.Definition)) registry.Definition {
	d := registry.Definition{Key: key, Type: typ, Merge: merge, Default: dflt, Scopes: policyScope}
	for _, f := range more {
		f(&d)
	}
	return d
}

func allowed(values ...string) func(*registry.Definition) {
	return func(d *registry.Definition) { d.Allowed = values }
}

var (
	cores    = def("igloos.cores", registry.TypeInt, registry.MergeMax, 0)
	lifetime = def("igloos.max_lifetime_days", registry.TypeInt, registry.MergeMax, 30, func(d *registry.Definition) { d.ZeroIsUnlimited = true })
	recert   = def("learning.recert_days", registry.TypeInt, registry.MergeMin, 0, func(d *registry.Definition) { d.ZeroIsUnlimited = true })
	docker   = def("features.docker", registry.TypeBool, registry.MergeOr, false)
	required = def("test.required", registry.TypeBool, registry.MergeStrictest, false)
	network  = def("network.network_mode", registry.TypeEnum, registry.MergeMostPermissive, "none", allowed("none", "allowlist", "open"))
	audit    = def("audit.command_audit", registry.TypeEnum, registry.MergeStrictest, "off", allowed("off", "commands"))
	egress   = def("network.egress_sets", registry.TypeList, registry.MergeUnion, []string{})
	repos    = def("source.repo_allow_patterns", registry.TypeList, registry.MergeUnion, []string{}, func(d *registry.Definition) { d.EmptyMeansAll = true })
	app      = def("workspace.default_app", registry.TypeEnum, registry.MergePreference, "vscode", allowed("vscode", "jupyterlab"))
	approval = def("features.download_approval", registry.TypeObject, registry.MergeFieldwise, map[string]any{"min_approvals": 1, "approvers": []string{"owner"}},
		func(d *registry.Definition) {
			d.Fields = []registry.Definition{
				{Key: "min_approvals", Type: registry.TypeInt, Merge: registry.MergeStrictest},
				{Key: "approvers", Type: registry.TypeList, Merge: registry.MergeUnion},
				{Key: "dlp_scan", Type: registry.TypeEnum, Merge: registry.MergeStrictest, Allowed: []string{"off", "secrets"}},
				{Key: "blocked_extensions", Type: registry.TypeList, Merge: registry.MergeStrictest},
				{Key: "justification_required", Type: registry.TypeBool, Merge: registry.MergeStrictest},
			}
		})
	runtimes = def("runtimes.allowed", registry.TypeObject, registry.MergeFieldwise, map[string]any{}, func(d *registry.Definition) {
		d.Values = &registry.Definition{Key: "version", Type: registry.TypeList, Merge: registry.MergeUnion}
	})
	maxDays = def("hosting.max_days", registry.TypeObject, registry.MergeFieldwise, map[string]any{}, func(d *registry.Definition) {
		d.Fields = []registry.Definition{
			{Key: "iglu_users", Type: registry.TypeInt, Merge: registry.MergeMax, ZeroIsUnlimited: true},
			{Key: "firm", Type: registry.TypeInt, Merge: registry.MergeMax, ZeroIsUnlimited: true},
		}
	})
	rules   = def("data.data_access", registry.TypeList, registry.MergeRules, []any{})
	global  = def("system.base_url", registry.TypeString, "", "", func(d *registry.Definition) { d.Scopes = []registry.Scope{registry.ScopeGlobal} })
	allDefs = []registry.Definition{cores, lifetime, recert, docker, required, network, audit, egress, repos, app, approval, runtimes, maxDays, rules, global}
)

func src(policy, group string, depth int, fields string) Source {
	s := Source{Policy: policy, PolicyID: policy + "-id", Version: 3, Group: group, GroupID: group + "-id", Depth: depth}
	if err := json.Unmarshal([]byte(fields), &s.Fields); err != nil {
		panic(err)
	}
	return s
}

func raws(s string) map[string]json.RawMessage {
	var out map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		panic(err)
	}
	return out
}

func compute(t *testing.T, in Input) map[string]Field {
	t.Helper()
	out, err := Compute(allDefs, in)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func want(t *testing.T, got map[string]Field, key, value string) {
	t.Helper()
	f, ok := got[key]
	if !ok {
		t.Fatalf("%s missing", key)
	}
	if string(f.Value) != value {
		t.Errorf("%s = %s, want %s (steps %+v)", key, f.Value, value, f.Steps)
	}
}

func TestNoPolicyGivesTheGlobalValueOrTheDefault(t *testing.T) {
	got := compute(t, Input{Global: raws(`{"igloos.cores":2}`)})
	want(t, got, "igloos.cores", "2")
	want(t, got, "features.docker", "false")
	want(t, got, "network.network_mode", `"none"`)
	if _, ok := got["system.base_url"]; ok {
		t.Error("a setting without policy scope is not an entitlement")
	}
	if from := got["igloos.cores"].From(); from.Layer != LayerGlobal {
		t.Errorf("cores from %+v, want global", from)
	}
	if from := got["features.docker"].From(); from.Layer != LayerDefault {
		t.Errorf("docker from %+v, want default", from)
	}
}

func TestGrantsMergeByEachFieldsRule(t *testing.T) {
	got := compute(t, Input{
		Global: raws(`{"igloos.cores":16,"source.repo_allow_patterns":[]}`),
		Grants: []Source{
			src("Developers", "Developers", 0, `{"igloos.cores":4,"features.docker":true,"network.network_mode":"allowlist","network.egress_sets":["pypi","npm"],
				"audit.command_audit":"off","igloos.max_lifetime_days":10,"learning.recert_days":0,"source.repo_allow_patterns":["firm/*"],"test.required":false}`),
			src("Firm", "All Staff", 2, `{"igloos.cores":2,"features.docker":false,"network.network_mode":"open","network.egress_sets":["npm","cran"],
				"audit.command_audit":"commands","igloos.max_lifetime_days":0,"learning.recert_days":90,"test.required":true}`),
		},
	})
	// Grants replace the global value rather than merging with it, so a
	// grant of 4 cores wins over a global 16 and repo patterns can narrow
	// an empty (every repository) global list.
	want(t, got, "igloos.cores", "4")
	want(t, got, "features.docker", "true")
	want(t, got, "network.network_mode", `"open"`)
	want(t, got, "network.egress_sets", `["pypi","npm","cran"]`)
	want(t, got, "audit.command_audit", `"commands"`) // requirements: strictest
	want(t, got, "test.required", "true")
	want(t, got, "igloos.max_lifetime_days", "0") // 0 is no limit, the largest
	want(t, got, "learning.recert_days", "90")    // 0 is never, so min skips it
	want(t, got, "source.repo_allow_patterns", `["firm/*"]`)
	from := got["igloos.cores"].From()
	if from.Layer != LayerGrant || from.Policy != "Developers" || from.Version != 3 || from.Group != "Developers" {
		t.Errorf("cores from %+v", from)
	}
	if steps := got["igloos.cores"].Steps; len(steps) != 4 || steps[0].Layer != LayerDefault || steps[1].Layer != LayerGlobal || !steps[2].Changed || steps[3].Changed {
		t.Errorf("cores steps %+v", steps)
	}
}

func TestAnEmptyListMeansEverythingWhenTheFieldSaysSo(t *testing.T) {
	got := compute(t, Input{Grants: []Source{
		src("A", "A", 0, `{"source.repo_allow_patterns":["firm/*"],"network.egress_sets":["pypi"]}`),
		src("B", "B", 0, `{"source.repo_allow_patterns":[],"network.egress_sets":[]}`),
	}})
	want(t, got, "source.repo_allow_patterns", `[]`)
	want(t, got, "network.egress_sets", `["pypi"]`)
	got = compute(t, Input{
		Grants:    []Source{src("A", "A", 0, `{"source.repo_allow_patterns":[]}`)},
		Restricts: []Source{src("R", "R", 1, `{"source.repo_allow_patterns":["firm/*","oss/*"]}`)},
	})
	want(t, got, "source.repo_allow_patterns", `["firm/*","oss/*"]`)
}

func TestARestrictionNeverOpensAListWhereEmptyMeansEverything(t *testing.T) {
	for _, c := range []struct{ grant, restrict, want string }{
		{`"acme/*"`, `"acme/public-*"`, `["acme/public-*"]`}, // the narrower of the two stays
		{`"acme/public-*"`, `"acme/*"`, `["acme/public-*"]`},
		{`"acme/*","oss/tools"`, `"acme/risk","oss/*"`, `["oss/tools","acme/risk"]`},
		{`"acme/*"`, `"Acme/Risk"`, `["Acme/Risk"]`},
		{`"acme/a?"`, `"acme/a*"`, `["acme/a?"]`}, // the second is wider, though its text fits the first
		{`"acme/*"`, `"acme/a[^b]c"`, `["/"]`},    // [^b] also stands for a slash
		{`"acme/*"`, `"other/*"`, `["/"]`},        // nothing is left, and an empty list would allow everything
	} {
		got := compute(t, Input{
			Grants:    []Source{src("A", "A", 0, `{"source.repo_allow_patterns":[`+c.grant+`]}`)},
			Restricts: []Source{src("R", "R", 1, `{"source.repo_allow_patterns":[`+c.restrict+`]}`)},
		})
		want(t, got, "source.repo_allow_patterns", c.want)
	}
	got, err := Compute(registry.All(), Input{Restricts: []Source{src("R", "R", 1, `{"features.download_approval":{"allowed_extensions":[".zip"]}}`)}})
	if err != nil {
		t.Fatal(err)
	}
	var rules struct {
		Allowed []string `json:"allowed_extensions"`
	}
	if err := json.Unmarshal(got["features.download_approval"].Value, &rules); err != nil || !slices.Equal(rules.Allowed, []string{"/"}) {
		t.Errorf("allowed file types = %v, %v, want one that matches no file", rules.Allowed, err)
	}
}

func TestTheNearestGroupsPreferenceWins(t *testing.T) {
	got := compute(t, Input{Grants: []Source{
		src("Firm", "All Staff", 2, `{"workspace.default_app":"vscode"}`),
		src("Quants", "Quants", 0, `{"workspace.default_app":"jupyterlab"}`),
	}})
	want(t, got, "workspace.default_app", `"jupyterlab"`)
	if from := got["workspace.default_app"].From(); from.Policy != "Quants" {
		t.Errorf("from %+v", from)
	}
}

func TestRestrictionsCapAndCeilingsClamp(t *testing.T) {
	got := compute(t, Input{
		Grants: []Source{src("Developers", "Developers", 0, `{"igloos.cores":8,"features.docker":true,"network.network_mode":"open",
			"network.egress_sets":["pypi","npm"],"igloos.max_lifetime_days":0,"audit.command_audit":"off","learning.recert_days":365}`)},
		Restricts: []Source{src("Firm-Ceilings", "All Staff", 1, `{"igloos.cores":6,"features.docker":false,"network.network_mode":"allowlist",
			"network.egress_sets":["npm","cran"],"igloos.max_lifetime_days":90,"audit.command_audit":"commands","learning.recert_days":180}`)},
		Ceilings: raws(`{"igloos.cores":4,"network.network_mode":"none","features.docker":true,"network.egress_sets":[]}`),
	})
	want(t, got, "igloos.cores", "4")
	want(t, got, "features.docker", "false")
	want(t, got, "network.network_mode", `"none"`)
	want(t, got, "network.egress_sets", `["npm"]`) // a ceiling caps numbers and enums only
	want(t, got, "igloos.max_lifetime_days", "90")
	want(t, got, "audit.command_audit", `"commands"`) // a restriction can raise a requirement
	want(t, got, "learning.recert_days", "180")
	if from := got["igloos.cores"].From(); from.Layer != LayerCeiling {
		t.Errorf("cores from %+v", from)
	}
	if from := got["features.docker"].From(); from.Layer != LayerRestrict || from.Policy != "Firm-Ceilings" {
		t.Errorf("docker from %+v", from)
	}
}

func TestObjectsMergePartByPart(t *testing.T) {
	got := compute(t, Input{
		Grants: []Source{
			src("A", "A", 0, `{"features.download_approval":{"min_approvals":2,"approvers":["owner"]},"runtimes.allowed":{"python":["3.12"]}}`),
			src("B", "B", 0, `{"features.download_approval":{"min_approvals":1,"approvers":["manager"],"dlp_scan":"secrets"},"runtimes.allowed":{"python":["3.13"],"r":["4.4"]}}`),
		},
		Restricts: []Source{src("R", "R", 1, `{"features.download_approval":{"min_approvals":1},"runtimes.allowed":{"python":["3.12","3.11"],"r":["4.4"]}}`)},
	})
	want(t, got, "features.download_approval", `{"approvers":["owner","manager"],"dlp_scan":"secrets","min_approvals":2}`)
	want(t, got, "runtimes.allowed", `{"python":["3.12"],"r":["4.4"]}`)

	// The parts that ask for more, such as blocked types, are requirements: a
	// restrict policy adds to them and never relaxes one (spec §16.1).
	got = compute(t, Input{
		Grants: []Source{src("A", "A", 0, `{"features.download_approval":{"min_approvals":1,"blocked_extensions":[".pem"],"justification_required":false}}`)},
		Restricts: []Source{
			src("R", "R", 1, `{"features.download_approval":{"min_approvals":2,"blocked_extensions":[".zip"],"justification_required":true,"dlp_scan":"secrets"}}`),
			src("S", "S", 2, `{"features.download_approval":{"min_approvals":1,"blocked_extensions":[],"justification_required":false,"dlp_scan":"off"}}`),
		},
	})
	want(t, got, "features.download_approval",
		`{"approvers":["owner"],"blocked_extensions":[".pem",".zip"],"dlp_scan":"secrets","justification_required":true,"min_approvals":2}`)

	// A part no grant sets keeps the global or default value, and a cap
	// never adds a part the grants left out.
	got = compute(t, Input{
		Grants:    []Source{src("A", "A", 0, `{"features.download_approval":{"dlp_scan":"secrets"},"runtimes.allowed":{"python":["3.12"]}}`)},
		Restricts: []Source{src("R", "R", 1, `{"runtimes.allowed":{"go":["1.24"]}}`)},
	})
	want(t, got, "features.download_approval", `{"approvers":["owner"],"dlp_scan":"secrets","min_approvals":1}`)
	want(t, got, "runtimes.allowed", `{"python":["3.12"]}`)
}

func TestDataAccessRulesAreKeptApart(t *testing.T) {
	got := compute(t, Input{Grants: []Source{
		src("A", "A", 0, `{"data.data_access":[{"source":"slug:prices","max_mode":"read"}]}`),
		src("B", "B", 0, `{"data.data_access":[{"source":"slug:prices","max_mode":"read"},{"source":"tag:risk","max_mode":"write"}]}`),
	}})
	want(t, got, "data.data_access", `[{"max_mode":"read","source":"slug:prices"},{"max_mode":"write","source":"tag:risk"}]`)
}

func TestFieldsAPolicyCannotSetAreIgnored(t *testing.T) {
	got := compute(t, Input{Grants: []Source{src("A", "A", 0, `{"system.base_url":"https://x","no.such":1,"igloos.cores":3}`)}})
	want(t, got, "igloos.cores", "3")
	if _, ok := got["no.such"]; ok {
		t.Error("an unknown key became an entitlement")
	}
}

func TestEveryRegistryPolicyFieldHasAnEntitlement(t *testing.T) {
	got, err := Compute(registry.All(), Input{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range registry.All() {
		f, ok := got[d.Key]
		if ok != slices.Contains(d.Scopes, registry.ScopePolicy) {
			t.Errorf("%s: entitlement %v", d.Key, ok)
			continue
		}
		if ok && d.Validate(f.Value) != nil {
			t.Errorf("%s = %s, which its definition refuses", d.Key, f.Value)
		}
	}
}

func TestAUserOverrideSetsItsFieldsAndOnlyTheCeilingCapsIt(t *testing.T) {
	got := compute(t, Input{
		Grants:    []Source{src("Developers", "Developers", 0, `{"igloos.cores":8,"workspace.default_app":"vscode","features.download_approval":{"min_approvals":2}}`)},
		Restricts: []Source{src("Firm-Ceilings", "All Staff", 1, `{"igloos.cores":4,"features.docker":false}`)},
		Ceilings:  raws(`{"igloos.cores":12}`),
		Override: &Override{Reason: "Model training", Fields: raws(`{"igloos.cores":16,"features.docker":true,"workspace.default_app":"jupyterlab",
			"network.egress_sets":["cran"],"features.download_approval":{"approvers":["security"]}}`)},
	})
	want(t, got, "igloos.cores", "12") // loosens the restriction, held to the ceiling
	want(t, got, "features.docker", "true")
	want(t, got, "workspace.default_app", `"jupyterlab"`)
	want(t, got, "network.egress_sets", `["cran"]`)
	want(t, got, "features.download_approval", `{"approvers":["security"],"min_approvals":2}`) // parts it leaves out stay
	want(t, got, "network.network_mode", `"none"`)                                             // fields it does not set are untouched
	if from := got["features.docker"].From(); from.Layer != LayerOverride || from.Reason != "Model training" {
		t.Errorf("docker from %+v, want the override", from)
	}
	if from := got["igloos.cores"].From(); from.Layer != LayerCeiling {
		t.Errorf("cores from %+v, want the ceiling", from)
	}
	// An override that sets what the person has already does not move it.
	same := compute(t, Input{Grants: []Source{src("D", "D", 0, `{"igloos.cores":8}`)}, Override: &Override{Reason: "r", Fields: raws(`{"igloos.cores":8}`)}})
	if from := same["igloos.cores"].From(); from.Layer != LayerGrant {
		t.Errorf("cores from %+v, want the grant", from)
	}
}

func TestATemporaryGrantOnlyEverAddsAndOnlyTheCeilingCapsIt(t *testing.T) {
	got := compute(t, Input{
		Grants:    []Source{src("Developers", "Developers", 0, `{"igloos.cores":8,"network.egress_sets":["pypi"]}`)},
		Restricts: []Source{src("Firm-Ceilings", "All Staff", 1, `{"igloos.cores":4,"features.docker":false}`)},
		Ceilings:  raws(`{"igloos.cores":12}`),
		Override:  &Override{Reason: "r", Fields: raws(`{"igloos.max_lifetime_days":40}`)},
		Temporary: []Temporary{
			{Field: "igloos.cores", Value: json.RawMessage(`16`), Reason: "Model training"},
			{Field: "features.docker", Value: json.RawMessage(`true`), Reason: "Build images"},
			{Field: "igloos.max_lifetime_days", Value: json.RawMessage(`35`), Reason: "less than they have"},
			{Field: "network.egress_sets", Value: json.RawMessage(`["cran"]`), Reason: "R packages"},
		},
	})
	want(t, got, "igloos.cores", "12") // loosens the restriction, held to the ceiling
	want(t, got, "features.docker", "true")
	want(t, got, "igloos.max_lifetime_days", "40") // never takes away what the override gave
	want(t, got, "network.egress_sets", `["pypi","cran"]`)
	if from := got["features.docker"].From(); from.Layer != LayerTemporary || from.Reason != "Build images" {
		t.Errorf("docker from %+v, want the temporary grant", from)
	}
	if from := got["igloos.max_lifetime_days"].From(); from.Layer != LayerOverride {
		t.Errorf("lifetime from %+v, want the override", from)
	}
}

// A part where 0 or missing means "no end" must come from a cap even when no
// grant sets it, or the cap would fail open.
func TestACapSetsAPartWhereMissingMeansUnlimited(t *testing.T) {
	got := compute(t, Input{Restricts: []Source{src("R", "R", 1, `{"hosting.max_days":{"firm":7}}`)}})
	want(t, got, "hosting.max_days", `{"firm":7}`)

	got = compute(t, Input{Ceilings: raws(`{"hosting.max_days":{"firm":7}}`)})
	want(t, got, "hosting.max_days", `{"firm":7}`)

	got = compute(t, Input{
		Grants:    []Source{src("A", "A", 0, `{"hosting.max_days":{"iglu_users":30}}`)},
		Restricts: []Source{src("R", "R", 1, `{"hosting.max_days":{"firm":7}}`)},
	})
	want(t, got, "hosting.max_days", `{"firm":7,"iglu_users":30}`)
}

// The example of spec §5.7: default 1, global 2, a policy's 4, ceiling 6.
func TestTheLayersResolveAsTheSpecsExample(t *testing.T) {
	running := def("igloos.max_running_igloos", registry.TypeInt, registry.MergeMax, 1)
	got, err := Compute([]registry.Definition{running}, Input{
		Global:   raws(`{"igloos.max_running_igloos":2}`),
		Grants:   []Source{src("Quant Developers", "Quants", 0, `{"igloos.max_running_igloos":4}`)},
		Ceilings: raws(`{"igloos.max_running_igloos":6}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	want(t, got, running.Key, "4")
	var steps []string
	for _, s := range got[running.Key].Steps {
		steps = append(steps, string(s.Layer)+" "+string(s.Value))
	}
	if have := strings.Join(steps, ", "); have != "default 1, global 2, grant 4, ceiling 6" {
		t.Errorf("steps = %s", have)
	}
	if from := got[running.Key].From(); from.Policy != "Quant Developers" {
		t.Errorf("4 comes from %+v", from)
	}
}
