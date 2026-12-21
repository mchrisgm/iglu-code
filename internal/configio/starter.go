package configio

import (
	"context"
)

// starterPolicies are the setup wizard's starter set (spec §29.3):
// "Developers" and "Analysts" groups, each with a modest grant policy, and
// Everyone left with no access, which is what Everyone has until a policy
// grants it something.
var starterPolicies = []policyFile{
	{Slug: "developers-starter", Name: "Developers-Starter", Kind: "grant", Version: 1,
		Description: "A starting point for developers: two igloos on the base template, terminal and git. Change it to suit.",
		Fields: map[string]any{"igloos.max_igloos": 2, "igloos.max_running_igloos": 1, "igloos.cores": 4, "igloos.memory_mb": 8192, "igloos.disk_gb": 50,
			"igloos.allowed_templates": []string{"base"}, "features.terminal": true, "workspace.apps": []string{"vscode", "terminal"}}},
	{Slug: "analysts-starter", Name: "Analysts-Starter", Kind: "grant", Version: 1,
		Description: "A starting point for analysts: one igloo on the base template with notebooks. Change it to suit.",
		Fields: map[string]any{"igloos.max_igloos": 1, "igloos.max_running_igloos": 1, "igloos.cores": 2, "igloos.memory_mb": 8192, "igloos.disk_gb": 30,
			"igloos.allowed_templates": []string{"base"}, "workspace.apps": []string{"jupyterlab", "terminal"}}},
}

// Starter is the starter set as a bundle signed with Iglu's own key, owned
// by the admin running setup, so it goes through the import's checks,
// diff and change approval like any other bundle.
func (e *Exporter) Starter(ctx context.Context, by Person) ([]byte, error) {
	var files []file
	for _, p := range starterPolicies {
		files = append(files, file{kind: "policies", path: "policies/" + p.Slug, object: &p})
	}
	for _, g := range []struct{ slug, name, description, policy string }{
		{"developers", "Developers", "People who write code in Iglu.", "developers-starter"},
		{"analysts", "Analysts", "People who work with data in notebooks.", "analysts-starter"},
	} {
		files = append(files, file{kind: "groups", path: "groups/" + g.slug, object: &groupFile{Slug: g.slug, Name: g.name, Description: g.description,
			Owners: []string{by.UPN}, Parents: []string{}, ExternalLinks: []groupLink{}, Policies: []string{g.policy}}})
	}
	key, err := e.Keys.Current(ctx)
	if err != nil {
		return nil, err
	}
	m := Manifest{IgluVersion: e.Version, SchemaVersion: SchemaVersion, ExportedAt: e.Now().UTC().Truncate(1e9),
		Exporter: by, Selection: Selection{Kinds: []string{"policies", "groups"}, PolicyVersions: "current"}, Format: "yaml"}
	return write(m, files, key)
}
