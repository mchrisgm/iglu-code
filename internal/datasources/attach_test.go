package datasources

import (
	"slices"
	"testing"
	"time"
)

func TestAnIglooUsesTheBestRuleItMeetsOrAGrant(t *testing.T) {
	src := Source{ID: "s1", Slug: "trades", Type: "postgres", Environment: "uat", Enabled: true}
	open := Igloo{NetworkMode: "open", FileDownload: "off"}
	closed := Igloo{NetworkMode: "none", FileDownload: "off"}
	free := Option{Rule: Rule{Mode: "read", AuthMode: "service", RequiresApproval: "none", From: Origin{Policy: "UAT"}},
		All: []Conditions{{NetworkModes: []string{"none", "allowlist"}}}}
	ask := Option{Rule: Rule{Mode: "read_write", AuthMode: "user_password", RequiresApproval: "owner", From: Origin{Policy: "UAT rw"}}}

	if u, p := Choose(src, "read", []Option{free}, nil, Guardrails{}, closed); p != nil || u.Rule == nil || u.Rule.Policy != "UAT" || u.AuthMode != "service" {
		t.Errorf("a met rule %+v %v", u, p)
	}
	if _, p := Choose(src, "read", []Option{free}, nil, Guardrails{}, open); p == nil || p.Code != "blocked" || !slices.Contains(p.Unmet, "Not available with open internet network access") {
		t.Errorf("an unmet rule %v", p)
	}
	if _, p := Choose(src, "read_write", []Option{free, ask}, nil, Guardrails{}, closed); p == nil || p.Code != "not_entitled" {
		t.Errorf("read-write without a grant %v", p)
	}
	g := Grant{ID: "g1", Source: "trades", Mode: "read_write", AuthMode: "user_password", Rule: &Origin{Policy: "UAT rw"}, ExpiresAt: time.Now().Add(time.Hour)}
	if u, p := Choose(src, "read_write", []Option{free, ask}, []Grant{g}, Guardrails{}, open); p != nil || u.Grant == nil || u.AuthMode != "user_password" {
		t.Errorf("a grant %+v %v", u, p)
	}
	// A grant whose rule has gone is no use.
	if _, p := Choose(src, "read_write", []Option{free}, []Grant{g}, Guardrails{}, closed); p == nil || p.Code != "not_entitled" {
		t.Errorf("a grant without its rule %v", p)
	}
	// An owner's grant on production keeps the firm's open-network guardrail.
	prod := src
	prod.Environment, prod.OwnerCanGrant = "prod", true
	owner := Grant{ID: "g2", Source: "trades", Mode: "read", AuthMode: "service"}
	if _, p := Choose(prod, "read", nil, []Grant{owner}, Guardrails{ProdDenyOpenNetwork: true}, open); p == nil || p.Code != "blocked" {
		t.Errorf("an owner grant on prod with open internet %v", p)
	}
	if u, p := Choose(prod, "read", nil, []Grant{owner}, Guardrails{ProdDenyOpenNetwork: true}, closed); p != nil || u.Grant.ID != "g2" {
		t.Errorf("an owner grant on prod %+v %v", u, p)
	}
}
