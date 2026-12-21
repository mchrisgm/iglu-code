package aiproviders

import (
	"slices"
	"testing"
)

func TestOnlyChosenAllowedProvidersAreReachable(t *testing.T) {
	gw := Provider{ID: "gw", EgressDomains: []string{"ai.firm.example"}, ExtensionIDs: []string{"continue.continue"}, ViaGateway: true, Enabled: true}
	copilot := Provider{ID: "copilot", EgressDomains: []string{"*.githubcopilot.com"}, ExtensionIDs: []string{"github.copilot"}, Enabled: true}
	off := Provider{ID: "off", EgressDomains: []string{"off.example"}, ViaGateway: true}
	all := []Provider{gw, copilot, off}
	ids := func(ps []Provider) []string {
		var out []string
		for _, p := range ps {
			out = append(out, p.ID)
		}
		return out
	}

	reach := Reachable(all, []string{"gw", "copilot", "off"}, []string{"gw", "copilot", "off"}, false)
	if got := ids(reach); !slices.Equal(got, []string{"gw", "copilot"}) {
		t.Errorf("reachable %v", got)
	}
	if got := ids(Reachable(all, []string{"gw", "copilot"}, []string{"gw"}, false)); !slices.Equal(got, []string{"gw"}) {
		t.Errorf("a provider the policy no longer allows stayed: %v", got)
	}
	if got := ids(Reachable(all, []string{"gw", "copilot"}, []string{"gw", "copilot"}, true)); !slices.Equal(got, []string{"gw"}) {
		t.Errorf("gateway-only kept a direct provider: %v", got)
	}
	open, closed := Domains(all, []Provider{gw})
	if !slices.Equal(open, []string{"ai.firm.example"}) || !slices.Equal(closed, []string{"*.githubcopilot.com", "off.example"}) {
		t.Errorf("open %v closed %v", open, closed)
	}
	if got := Extensions(reach); !slices.Equal(got, []string{"continue.continue", "github.copilot"}) {
		t.Errorf("extensions %v", got)
	}
	if got := ids(Choosable(all, []string{"gw", "copilot", "off"}, true)); !slices.Equal(got, []string{"gw"}) {
		t.Errorf("choosable %v", got)
	}
}
