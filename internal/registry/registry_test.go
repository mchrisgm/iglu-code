package registry

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// TestEveryDefinitionIsComplete is the spec §32 registry test: every key has a
// category, type, default and validator, and the rest of its declaration.
func TestEveryDefinitionIsComplete(t *testing.T) {
	defs := All()
	if len(defs) == 0 {
		t.Fatal("the registry is empty; this test would pass on nothing")
	}
	seen := map[string]bool{}
	for _, d := range defs {
		t.Run(d.Key, func(t *testing.T) {
			if !keyPattern.MatchString(d.Key) {
				t.Errorf("key %q is not lower-case dotted", d.Key)
			}
			if seen[d.Key] {
				t.Errorf("key %q is defined twice", d.Key)
			}
			seen[d.Key] = true
			if d.Label == "" || d.Help == "" {
				t.Error("label and help text are required")
			}
			if _, ok := CategoryByID(d.Category); !ok {
				t.Errorf("unknown category %q", d.Category)
			}
			if d.Subcategory == "" {
				t.Error("subcategory is required")
			}
			if len(d.Scopes) == 0 {
				t.Error("at least one scope is required")
			}
			if slices.Contains(d.Scopes, ScopePolicy) && d.Merge == "" {
				t.Error("a policy-scoped setting needs a merge rule")
			}
			if d.Control != ControlHard && d.Control != ControlAdvisory {
				t.Errorf("control = %q, want hard or advisory", d.Control)
			}
			if d.Restart != RestartNone && d.Restart != RestartIgloo && d.Restart != RestartServer {
				t.Errorf("restart = %q", d.Restart)
			}
			if d.Since == "" {
				t.Error("since_version is required")
			}
			// The default must pass the setting's own validator, which also
			// proves the type has one.
			raw, err := json.Marshal(d.Default)
			if err != nil {
				t.Fatalf("default is not JSON: %v", err)
			}
			if err := d.Validate(raw); err != nil {
				t.Errorf("default %s fails validation: %v", raw, err)
			}
		})
	}
}

func TestLookup(t *testing.T) {
	if d, ok := Lookup("system.auto_migrate"); !ok || d.Type != TypeBool {
		t.Errorf("Lookup(system.auto_migrate) = %+v, %v", d, ok)
	}
	if _, ok := Lookup("no.such.key"); ok {
		t.Error("Lookup found a key that does not exist")
	}
}

func TestCategoriesAreTheSpecsTwentySevenInOrder(t *testing.T) {
	cats := Categories()
	if len(cats) != 27 {
		t.Fatalf("got %d categories, want 27", len(cats))
	}
	if cats[0].Name != "General" || cats[26].Name != "System" {
		t.Errorf("first = %q, last = %q", cats[0].Name, cats[26].Name)
	}
	ids := map[string]bool{}
	for i, c := range cats {
		if c.Order != i+1 {
			t.Errorf("%s has order %d at position %d", c.ID, c.Order, i+1)
		}
		if ids[c.ID] {
			t.Errorf("category id %q repeats", c.ID)
		}
		ids[c.ID] = true
	}
}

func TestFourEyesDefaultsOnForTheSensitiveCategories(t *testing.T) {
	on := []string{"admins_roles", "network_egress", "data_access", "security_monitoring", "identity_sessions"}
	for _, c := range Categories() {
		d := Definition{Category: c.ID}
		if got, want := d.RequiresFourEyes(), slices.Contains(on, c.ID); got != want {
			t.Errorf("category %s: RequiresFourEyes = %v, want %v", c.ID, got, want)
		}
	}
	no, yes := false, true
	if (Definition{Category: "network_egress", FourEyes: &no}).RequiresFourEyes() {
		t.Error("an explicit false did not override the category default")
	}
	if !(Definition{Category: "general", FourEyes: &yes}).RequiresFourEyes() {
		t.Error("an explicit true did not override the category default")
	}
}

func num(v float64) *float64 { return &v }

func TestValidate(t *testing.T) {
	cases := []struct {
		name    string
		def     Definition
		accepts []string
		rejects []string
	}{
		{"bool", Definition{Type: TypeBool},
			[]string{`true`, `false`},
			[]string{`"true"`, `1`, `null`, ``, `{`}},
		{"int", Definition{Type: TypeInt, Min: num(1), Max: num(10)},
			[]string{`1`, `10`, `5`},
			[]string{`0`, `11`, `2.5`, `"5"`, `null`, `1e400`}},
		{"number", Definition{Type: TypeNumber, Min: num(0.5), Max: num(4)},
			[]string{`0.5`, `4`, `2.25`},
			[]string{`0.49`, `4.01`, `"1"`, `null`}},
		{"duration", Definition{Type: TypeDuration, Min: num(60), Max: num(3600)},
			[]string{`"1m"`, `"1h"`, `"90s"`},
			[]string{`"59s"`, `"61m"`, `"soon"`, `60`, `"-5m"`}},
		{"enum", Definition{Type: TypeEnum, Allowed: []string{"off", "warn", "enforce"}},
			[]string{`"off"`, `"enforce"`},
			[]string{`"Off"`, `"block"`, `1`, `null`}},
		{"string with pattern", Definition{Type: TypeString, Pattern: `^[a-z]{2,8}$`},
			[]string{`"iglu"`},
			[]string{`"I"`, `"toolongvalue"`, `5`, `null`}},
		{"string without pattern", Definition{Type: TypeString},
			[]string{`""`, `"anything"`},
			[]string{`5`, `null`}},
		{"regex", Definition{Type: TypeRegex},
			[]string{`"^adm-.+$"`},
			[]string{`"(unclosed"`, `5`}},
		{"cidr", Definition{Type: TypeCIDR},
			[]string{`"10.0.0.0/8"`, `"fd00::/8"`},
			[]string{`"10.0.0.1"`, `"10.0.0.0/33"`, `"example.com"`}},
		{"domain", Definition{Type: TypeDomain},
			[]string{`"example.com"`, `"a.b-c.example"`, `"*.example.com"`},
			[]string{`"http://example.com"`, `"exa mple.com"`, `"10.0.0.1"`, `"-bad.example"`, `"example.com/path"`, `""`, `"*.*.example.com"`}},
		{"web zone, never .local", mustLookup("hosting.web_zone"),
			[]string{`""`, `"apps.iglu.firm.internal"`, `"apps.localhost"`},
			[]string{`"apps.local"`, `"local"`, `"Apps.firm"`, `"apps"`, `"*.apps.firm"`}},
		{"list of cidr", Definition{Type: TypeList, Elem: TypeCIDR},
			[]string{`[]`, `["10.0.0.0/8","192.168.0.0/16"]`},
			[]string{`["10.0.0.0/8","nope"]`, `"10.0.0.0/8"`, `null`, `[1]`}},
		{"list of enum", Definition{Type: TypeList, Elem: TypeEnum, Allowed: []string{"a", "b"}},
			[]string{`["a","b"]`},
			[]string{`["c"]`}},
		{"redaction rules, none matching nothing at all", mustLookup("audit.command_redaction"),
			[]string{`[]`, `["acct-(?P<value>\\d+)"]`},
			[]string{`["x*"]`, `["("]`, `[""]`, `"x"`}},
		{"unknown type fails closed", Definition{Type: Type("mystery")},
			nil,
			[]string{`true`, `"x"`, `1`}},
		{"type without a validator yet fails closed", Definition{Type: TypeCron},
			nil,
			[]string{`"* * * * *"`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, raw := range c.accepts {
				if err := c.def.Validate(json.RawMessage(raw)); err != nil {
					t.Errorf("Validate(%s) = %v, want accepted", raw, err)
				}
			}
			for _, raw := range c.rejects {
				if err := c.def.Validate(json.RawMessage(raw)); err == nil {
					t.Errorf("Validate(%s) accepted, want rejected", raw)
				}
			}
		})
	}
}

func TestValidationErrorsNeverEchoASensitiveValue(t *testing.T) {
	d := Definition{Key: "x.token", Type: TypeString, Pattern: `^tok_[a-z]+$`, Sensitive: true}
	err := d.Validate(json.RawMessage(`"hunter2-secret"`))
	if err == nil {
		t.Fatal("want a validation error")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error echoes the sensitive value: %v", err)
	}
}

// TestTheGeneratedReferencesAreCurrent fails when a file under docs/ no
// longer matches the registry. `make generate` rewrites them.
func TestTheGeneratedReferencesAreCurrent(t *testing.T) {
	for name, want := range map[string]string{"settings-reference.md": Reference(), "policy-reference.md": PolicyReference()} {
		onDisk, err := os.ReadFile("../../docs/" + name) //nolint:gosec // G304: the two names above
		if err != nil {
			t.Fatal(err)
		}
		if string(onDisk) != want {
			t.Errorf("docs/%s is out of date; run `make generate`", name)
		}
	}
}

// Every merge rule needs its words in the policy reference (spec §5.3).
func TestThePolicyReferenceExplainsEveryMergeRule(t *testing.T) {
	ref := PolicyReference()
	for _, d := range All() {
		if !slices.Contains(d.Scopes, ScopePolicy) {
			continue
		}
		if !strings.Contains(ref, "| `"+d.Key+"` |") {
			t.Errorf("the policy reference lacks %s", d.Key)
		}
		for _, p := range append([]Definition{d}, d.Fields...) {
			if m := mergeText[p.Merge]; p.Merge != "" && (m[0] == "" || m[1] == "") {
				t.Errorf("%s: the policy reference has no words for the merge rule %s", d.Key, p.Merge)
			}
		}
	}
}

func TestReferenceListsEverySettingUnderItsCategory(t *testing.T) {
	ref := Reference()
	for _, d := range All() {
		if !strings.Contains(ref, "`"+d.Key+"`") {
			t.Errorf("reference lacks %s", d.Key)
		}
	}
	if !strings.Contains(ref, "## System") {
		t.Error("reference lacks the System category heading")
	}
}

func TestParseSeedTurnsEnvironmentTextIntoAValidatedValue(t *testing.T) {
	list := Definition{Type: TypeList, Elem: TypeEnum, Allowed: []string{"microsoft", "github"}}
	for name, tc := range map[string]struct {
		def  Definition
		text string
		want string
	}{
		"list":            {list, "microsoft,github", `["microsoft","github"]`},
		"list with space": {list, " github , microsoft ", `["github","microsoft"]`},
		"bool":            {Definition{Type: TypeBool}, "false", `false`},
		"int":             {Definition{Type: TypeInt}, "2", `2`},
		"duration":        {Definition{Type: TypeDuration}, "4h", `"4h"`},
		"string":          {Definition{Type: TypeString}, `say "hi"`, `"say \"hi\""`},
	} {
		got, err := tc.def.ParseSeed(tc.text)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: ParseSeed(%q) = %s, %v; want %s", name, tc.text, got, err, tc.want)
		}
	}
	for name, tc := range map[string]struct {
		def  Definition
		text string
	}{
		"unknown list item": {list, "microsoft,okta"},
		"empty list item":   {list, "microsoft,,github"},
		"bool typo":         {Definition{Type: TypeBool}, "yes"},
		"int with text":     {Definition{Type: TypeInt}, "2 admins"},
		"int as JSON":       {Definition{Type: TypeInt}, `"2"`},
	} {
		if got, err := tc.def.ParseSeed(tc.text); err == nil {
			t.Errorf("%s: ParseSeed(%q) = %s, want an error", name, tc.text, got)
		}
	}
}

// bootstrap are spec §5.7's names that stay outside the dashboard.
var bootstrap = map[string]bool{
	"IGLU_DATABASE_URL": true, "IGLU_ENC_KEYS": true, "IGLU_BASE_URL": true, "IGLU_BOOTSTRAP_ADMIN_UPNS": true,
	"ROLE_MAP": true, "IGLU_MOCK": true, "IGLU_DEMO": true, "IGLU_ALLOW_INSECURE_DEV": true,
}

func TestEnvironmentSeedNamesAreUniqueAndUpperCase(t *testing.T) {
	seen := map[string]string{}
	for _, d := range All() {
		if d.EnvSeed == "" {
			continue
		}
		if !regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`).MatchString(d.EnvSeed) {
			t.Errorf("%s: seed name %q is not an upper-case environment name", d.Key, d.EnvSeed)
		}
		// Spec §5.7 names the bootstrap variables that stay outside the
		// dashboard; every other upper-case name, IGLU_SUBNET included, is a
		// setting.
		if bootstrap[d.EnvSeed] || strings.HasSuffix(d.EnvSeed, "_SECRET") {
			t.Errorf("%s: %q is a bootstrap variable or secret; those are not settings (spec §5.7)", d.Key, d.EnvSeed)
		}
		if other, dup := seen[d.EnvSeed]; dup {
			t.Errorf("%s and %s share the seed name %s", d.Key, other, d.EnvSeed)
		}
		seen[d.EnvSeed] = d.Key
	}
	if seen["LOGIN_PROVIDERS"] != "identity.login_providers" {
		t.Errorf("LOGIN_PROVIDERS seeds %q, want identity.login_providers (spec §4)", seen["LOGIN_PROVIDERS"])
	}
}

func TestOnlyNumbersAndEnumsSetInPoliciesHaveCeilings(t *testing.T) {
	for key, want := range map[string]bool{
		"igloos.cores": true, "network.network_mode": true, "audit.command_audit": true, "workspace.vm_sizes": true,
		"features.docker": false, "network.egress_sets": false, "workspace.default_app": false, "admins.min_admins": false,
		"data.data_access_restrict": false, "runtimes.allowed": false, "defaults.dialog": false,
	} {
		def, ok := Lookup(key)
		if !ok {
			t.Fatalf("%s is not in the registry", key)
		}
		if def.HasCeiling() != want {
			t.Errorf("%s: HasCeiling = %v, want %v", key, def.HasCeiling(), want)
		}
	}
}

func mustLookup(key string) Definition {
	d, ok := Lookup(key)
	if !ok {
		panic(key)
	}
	return d
}

// TestSettingsThatCanNamePeopleSaySo holds the personal_data annotation
// (spec §21.1) against what a value can hold: a field that accepts a
// person's sign-in name marks its setting.
func TestSettingsThatCanNamePeopleSaySo(t *testing.T) {
	var names func(d Definition) bool
	names = func(d Definition) bool {
		if strings.Contains(d.Pattern, "user:") {
			return true
		}
		if d.Item != nil && names(*d.Item) {
			return true
		}
		for _, f := range d.Fields {
			if names(f) {
				return true
			}
		}
		return false
	}
	for _, d := range All() {
		if names(d) && d.PersonalData == "" {
			t.Errorf("%s can name a person but has no PersonalData", d.Key)
		}
	}
}
