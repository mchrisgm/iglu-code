package igloos

import (
	"context"
	"maps"
	"testing"
)

// Spec §12.11: choosing an AI provider puts its extensions on the allowlist,
// and one nobody chose stays out whatever else may be installed.
func TestExtensionsAllowedFollowsThePolicyAndTheChosenProviders(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := "github.copilot"
	list := []string{"MS-Python.python"}
	check := func(what, mode string, chosen, entitled []string, want map[string]bool) {
		t.Helper()
		got, err := f.extensionsAllowed(ctx, mode, list, chosen, entitled)
		if err != nil || (got == nil) != (want == nil) || !maps.Equal(got, want) {
			t.Errorf("%s = %v (%v), want %v", what, got, err, want)
		}
	}
	check("marketplace with no catalogue", "marketplace", nil, nil, nil)
	f.exec(t, `INSERT INTO ai_providers (id, name, description, egress_domains, extension_ids, via_gateway, data_terms_url, enabled)
		VALUES ('copilot', 'Copilot', '', '{api.githubcopilot.com}', '{github.copilot}', false, '', true)`)
	copilot := []string{"copilot"}
	check("none", "none", copilot, copilot, map[string]bool{})
	check("allowlist", "allowlist", nil, copilot, map[string]bool{"ms-python.python": true, id: false})
	check("allowlist, chosen", "allowlist", copilot, copilot, map[string]bool{"ms-python.python": true, id: true})
	check("allowlist, no longer entitled", "allowlist", copilot, nil, map[string]bool{"ms-python.python": true, id: false})
	check("marketplace", "marketplace", nil, copilot, map[string]bool{"*": true, id: false})
	f.Settings = settingsMap{"ai.gateway_only": true, "ai.gateway_url": "https://ai.firm.example"}
	check("gateway only", "marketplace", copilot, copilot, map[string]bool{"*": true, id: false})
}
