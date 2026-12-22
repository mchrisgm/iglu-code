package datasources

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
)

func src(slug, env, class string, tags ...string) Source {
	return Source{Slug: slug, Type: "postgres", Environment: env, Classification: class, Tags: tags,
		AuthModes: []string{"service", "user_password"}, Enabled: true}
}

func TestSelectorsNeverReachARestrictedSourceButByItsSlug(t *testing.T) {
	trades := src("trades-uat", "uat", "internal", "market-data")
	secret := src("hr-prod", "prod", "restricted", "market-data")
	for _, c := range []struct {
		sel  string
		s    Source
		want bool
	}{
		{"slug:trades-uat", trades, true},
		{"tag:market-data", trades, true},
		{"env:uat&class:internal", trades, true},
		{"env:uat&class:confidential", trades, false},
		{"type:postgres", trades, true},
		{"tag:market-data", secret, false},
		{"class:restricted", secret, false},
		{"slug:hr-prod", secret, true},
		{"slug:hr-prod&env:uat", secret, false},
	} {
		if got := Matches(c.sel, c.s); got != c.want {
			t.Errorf("%s on %s = %v", c.sel, c.s.Slug, got)
		}
	}
}

func TestLimitsAndGuardrailsAreCeilingsOnEveryRule(t *testing.T) {
	prod := src("trades-prod", "prod", "confidential", "market-data")
	off := src("old", "uat", "internal", "market-data")
	off.Enabled = false
	rules := []Rule{
		{Source: "tag:market-data", Mode: "read_write", From: Origin{Policy: "Quant"}},
		{Source: "slug:trades-prod", Mode: "read", MaxGrantDays: 30, Conditions: Conditions{Templates: []string{"python-data"}}, From: Origin{Policy: "Desk"}},
		{Source: "slug:trades-prod", AuthMode: "entra_token", From: Origin{Policy: "Nope"}},
	}
	limits := []Limit{{Source: "env:prod", ForceApproval: "owner_and_manager", Conditions: Conditions{MaxFileDownload: "off"}, From: Origin{Policy: "Prod limits"}}}
	got := Options([]Source{prod, off}, rules, limits, Guardrails{ProdDenyOpenNetwork: true})
	if _, ok := got["old"]; ok {
		t.Error("a disabled source has options")
	}
	opts := got["trades-prod"]
	if len(opts) != 2 { // entra_token is not one of the source's sign-ins
		t.Fatalf("options %+v", opts)
	}
	best := opts[0]
	if best.Mode != "read" || best.RequiresApproval != "owner_and_manager" || best.AuthMode != "service" || best.MaxGrantDays != 90 || best.From.Policy != "Quant" {
		t.Errorf("best %+v", best)
	}
	if len(best.Applied) != 4 || len(best.All) != 3 {
		t.Errorf("applied %q, conditions %+v", best.Applied, best.All)
	}
	ig := Igloo{Template: "base", NetworkMode: "open", FileDownload: "approval", Now: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}
	if unmet := best.Unmet(ig); !slices.Equal(unmet, []string{"Only when file download is at most off", "Not available with open internet network access"}) {
		t.Errorf("unmet %q", unmet)
	}
	ig.NetworkMode, ig.FileDownload = "allowlist", "off"
	if unmet := best.Unmet(ig); len(unmet) != 0 {
		t.Errorf("unmet %q", unmet)
	}
	if unmet := opts[1].Unmet(ig); !slices.Equal(unmet, []string{"Only in igloos from python-data"}) {
		t.Errorf("the desk rule's unmet %q", unmet)
	}
}

func TestReadWriteOnProductionNeedsTheFirmsSay(t *testing.T) {
	prod := src("p", "prod", "internal")
	rules := []Rule{{Source: "slug:p", Mode: "read_write"}}
	if o := Options([]Source{prod}, rules, nil, Guardrails{ProdRequiresApproval: true})["p"][0]; o.Mode != "read" || o.RequiresApproval != "owner" {
		t.Errorf("guarded %+v", o)
	}
	if o := Options([]Source{prod}, rules, nil, Guardrails{RWOnProdAllowed: true})["p"][0]; o.Mode != "read_write" || o.RequiresApproval != "none" {
		t.Errorf("allowed %+v", o)
	}
}

func TestHoursWindows(t *testing.T) {
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, 20+day, h, m, 0, 0, time.UTC) } // the 20th is a Sunday
	for _, c := range []struct {
		window string
		t      time.Time
		want   bool
	}{
		{"Mon-Fri 07:00-20:00", at(1, 7, 0), true},
		{"Mon-Fri 07:00-20:00", at(1, 20, 0), false},
		{"Mon-Fri 07:00-20:00", at(0, 12, 0), false},
		{"Mon-Fri 07:00-20:00", at(5, 19, 59), true},
		{"Sat 00:00-24:00", at(6, 23, 0), true},
		{"Fri-Mon 09:00-17:00", at(0, 10, 0), true},
		{"Fri-Mon 09:00-17:00", at(2, 10, 0), false},
		{"Mon-Fri 22:00-06:00", at(2, 1, 0), true},  // Tuesday 01:00 is Monday night
		{"Mon-Fri 22:00-06:00", at(1, 1, 0), false}, // Monday 01:00 is Sunday night
		{"Mon-Fri 22:00-06:00", at(5, 23, 0), true},
	} {
		if got := InHours(c.window, c.t); got != c.want {
			t.Errorf("%s at %s = %v", c.window, c.t.Format("Mon 15:04"), got)
		}
	}
}

func TestRulesKeepThePolicyTheyCameFrom(t *testing.T) {
	f := entitlements.Field{Steps: []entitlements.Step{
		{Layer: entitlements.LayerDefault, Value: []byte(`[]`)},
		{Layer: entitlements.LayerGrant, Policy: "Quant", Group: "Quant Research", Version: 3, Value: []byte(`[{"source":"tag:market-data","mode":"read"}]`)},
		{Layer: entitlements.LayerGrant, Policy: "Desk", Value: []byte(`[{"source":"slug:a"},{"source":"slug:b"}]`)},
		{Layer: entitlements.LayerTemporary, Value: []byte(`[{"source":"slug:c"}]`), Reason: "month end"},
	}}
	rules, err := RulesOf(f)
	if err != nil || len(rules) != 4 || rules[0].From != (Origin{Policy: "Quant", Group: "Quant Research", Version: 3}) || rules[2].From.Policy != "Desk" ||
		rules[3].From.Policy != "A temporary grant" {
		t.Errorf("rules %+v (%v)", rules, err)
	}
	f.Steps = append(f.Steps[:3], entitlements.Step{Layer: entitlements.LayerOverride, Value: []byte(`[{"source":"slug:d"}]`)}, f.Steps[3])
	if rules, err := RulesOf(f); err != nil || len(rules) != 2 || rules[0].Source != "slug:d" || rules[0].From.Policy != "Your override" {
		t.Errorf("after an override %+v (%v)", rules, err)
	}
	limits, err := LimitsOf(entitlements.Field{Steps: []entitlements.Step{{Layer: entitlements.LayerRestrict, Policy: "Prod", Value: []byte(`[{"source":"env:prod","max_mode":"read"}]`)}}})
	if err != nil || len(limits) != 1 || limits[0].MaxMode != "read" || limits[0].From.Policy != "Prod" {
		t.Errorf("limits %+v (%v)", limits, err)
	}
}

func TestAGrantLastsOnlyWhileARuleLetsThePersonAskForIt(t *testing.T) {
	s := src("p", "prod", "internal")
	ask := []Option{{Rule: Rule{Mode: "read", RequiresApproval: "owner"}}}
	g := Grant{Mode: "read", Rule: &Origin{Policy: "Prod"}}
	if !Usable(g, s, ask) {
		t.Error("a grant under a rule in force is not usable")
	}
	if Usable(Grant{Mode: "read_write", Rule: g.Rule}, s, ask) {
		t.Error("a read-write grant outlived its rule's mode")
	}
	if Usable(g, s, nil) {
		t.Error("a grant outlived every rule")
	}
	owner := Grant{Mode: "read"}
	if Usable(owner, s, nil) {
		t.Error("an owner grant counted while the source does not allow them")
	}
	s.OwnerCanGrant = true
	if !Usable(owner, s, nil) {
		t.Error("an owner grant did not count")
	}
}

func TestGuardrailsDefaultToTheSafeSide(t *testing.T) {
	g := GuardrailsFrom(func(string, any) error { return errors.New("unreadable") })
	if g != (Guardrails{ProdRequiresApproval: true, ProdDenyOpenNetwork: true}) {
		t.Errorf("unreadable settings give %+v", g)
	}
	g = GuardrailsFrom(func(key string, into any) error {
		*into.(*bool) = key == "data.rw_on_prod_allowed"
		return nil
	})
	if g != (Guardrails{RWOnProdAllowed: true}) {
		t.Errorf("read %+v", g)
	}
}

func TestALimitOnClassRestrictedCapsARestrictedSource(t *testing.T) {
	hr := src("hr-prod", "uat", "restricted")
	rules := []Rule{{Source: "slug:hr-prod", Mode: "read_write", From: Origin{Policy: "HR"}}}
	limits := []Limit{{Source: "class:restricted", MaxMode: "read", ForceApproval: "owner_and_manager",
		Conditions: Conditions{MaxFileDownload: "off"}, From: Origin{Policy: "Firm"}}}
	opts := Options([]Source{hr}, rules, limits, Guardrails{})["hr-prod"]
	if len(opts) != 1 || opts[0].Mode != "read" || opts[0].RequiresApproval != "owner_and_manager" || len(opts[0].All) != 2 {
		t.Errorf("options %+v", opts)
	}
}

func TestADiscoverableSourceNoRuleGivesCanBeAskedOfItsOwners(t *testing.T) {
	open := src("hr-prod", "prod", "internal")
	open.Discoverable = true
	hidden := src("secret", "uat", "internal")
	limits := []Limit{{Source: "env:prod", MaxMode: "read", ForceApproval: "owner_and_manager", Conditions: Conditions{MaxFileDownload: "off"}, From: Origin{Policy: "Firm"}}}
	got := Options([]Source{open, hidden}, nil, limits, Guardrails{ProdDenyOpenNetwork: true})
	if len(got["secret"]) != 0 {
		t.Errorf("a source that is not discoverable: %+v", got["secret"])
	}
	o := got["hr-prod"]
	if len(o) != 1 || o[0].Mode != "read" || o[0].RequiresApproval != "owner_and_manager" || len(o[0].All) != 3 || o[0].AutoAttach {
		t.Fatalf("options %+v", o)
	}
	grant := Grant{Source: "hr-prod", Mode: "read", Rule: &o[0].From}
	if !Usable(grant, open, o) {
		t.Error("the granted request is not usable")
	}
	// A grant made under a rule that has gone is not kept alive by this.
	if Usable(Grant{Mode: "read", Rule: &Origin{Policy: "Gone", PolicyID: "p1"}}, open, o) {
		t.Error("a grant outlived its rule")
	}
}
