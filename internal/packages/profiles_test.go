package packages

import (
	"context"
	"testing"
)

func TestProfilesPickRegistriesAndCheckOptions(t *testing.T) {
	r, pool := registriesDB(t)
	p := NewProfiles(pool)
	ctx := context.Background()
	for id, d := range map[string]RegistryDraft{
		"nexus-pypi": {Name: "Nexus PyPI", Ecosystem: "pip", URL: "https://nexus.firm.example/pypi/simple/", Enabled: true},
		"extra-pypi": {Name: "Extra PyPI", Ecosystem: "pip", URL: "https://extra.firm.example/simple/", Enabled: true},
		"nexus-npm":  {Name: "Nexus npm", Ecosystem: "npm", URL: "https://nexus.firm.example/npm/", Enabled: true},
		"goproxy":    {Name: "Go proxy", Ecosystem: "go", URL: "https://goproxy.firm.example/", Enabled: true},
	} {
		if _, err := r.Create(ctx, id, d); err != nil {
			t.Fatal(err)
		}
	}
	draft := ProfileDraft{Name: "Data science", Description: "Python and JavaScript through Nexus",
		Entries: map[string][]string{"pip": {"nexus-pypi", "extra-pypi"}, "npm": {"nexus-npm"}},
		Options: map[string]map[string]any{"pip": {"timeout": float64(30), "require_hashes": true}, "npm": {"ignore_scripts": true, "scopes": map[string]any{"@firm": "nexus-npm"}}}}

	got, err := p.Create(ctx, "data-science", draft)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || len(got.Entries["pip"]) != 2 || got.Entries["pip"][0] != "nexus-pypi" || got.Options["npm"]["ignore_scripts"] != true {
		t.Errorf("created %+v", got)
	}
	_, err = p.Create(ctx, "data-science", draft)
	problem(t, err, "id_taken", "id")

	for what, d := range map[string]ProfileDraft{
		"no entries":                 {Name: "A"},
		"an unknown registry":        {Name: "A", Entries: map[string][]string{"pip": {"missing"}}},
		"a registry of another kind": {Name: "A", Entries: map[string][]string{"npm": {"nexus-pypi"}}},
		"an unknown ecosystem":       {Name: "A", Entries: map[string][]string{"pear": {"nexus-pypi"}}},
		"a registry twice":           {Name: "A", Entries: map[string][]string{"pip": {"nexus-pypi", "nexus-pypi"}}},
	} {
		_, err := p.Create(ctx, "aa", d)
		if err == nil {
			t.Errorf("%s was accepted", what)
		}
		problem(t, err, "invalid", "entries")
	}
	pip := map[string][]string{"pip": {"nexus-pypi"}}
	for what, opts := range map[string]map[string]map[string]any{
		"an unknown option":             {"pip": {"index_url": "https://x.example/"}},
		"a number as text":              {"pip": {"timeout": "30"}},
		"a fractional number":           {"pip": {"timeout": 1.5}},
		"a line break in a value":       {"pip": {"no_binary": "numpy\n[global]"}},
		"options for an unused kind":    {"npm": {"audit": false}},
		"a scope with a pip registry":   {"npm": {"scopes": map[string]any{"@firm": "nexus-pypi"}}},
		"a scope that is not a scope":   {"npm": {"scopes": map[string]any{"firm": "nexus-npm"}}},
		"options for a tool with none":  {"cargo": {"x": true}},
		"shell syntax in a go variable": {"go": {"goflags": "-mod=mod'; rm -rf ~ '"}},
	} {
		entries := pip
		if _, ok := opts["go"]; ok {
			entries = map[string][]string{"go": {"goproxy"}}
		}
		if _, ok := opts["npm"]; ok {
			entries = map[string][]string{"pip": {"nexus-pypi"}, "npm": {"nexus-npm"}}
		}
		if what == "options for an unused kind" {
			entries = pip
		}
		_, err := p.Create(ctx, "aa", ProfileDraft{Name: "A", Entries: entries, Options: opts})
		if err == nil {
			t.Errorf("%s was accepted", what)
		}
		problem(t, err, "invalid", "options")
	}

	// A registry a profile uses cannot be deleted, directly or as a scope.
	problem(t, r.Delete(ctx, "extra-pypi"), "in_use", "")
	problem(t, r.Delete(ctx, "nexus-npm"), "in_use", "")

	draft.Entries = map[string][]string{"pip": {"nexus-pypi"}}
	draft.Options = nil
	changed, err := p.Change(ctx, "data-science", 1, draft)
	if err != nil || changed.Version != 2 || len(changed.Entries) != 1 {
		t.Fatalf("changed %+v, %v", changed, err)
	}
	_, err = p.Change(ctx, "data-science", 1, draft)
	problem(t, err, "conflict", "")
	if err := r.Delete(ctx, "extra-pypi"); err != nil {
		t.Errorf("a registry no profile uses: %v", err)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO policies (name, kind, fields) VALUES ('Py', 'grant', '{"packages.package_profiles": ["data-science"]}')`); err != nil {
		t.Fatal(err)
	}
	problem(t, p.Delete(ctx, "data-science"), "in_use", "")
	if _, err := pool.Exec(ctx, `DELETE FROM policies WHERE name = 'Py'`); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(ctx, "data-science"); err != nil {
		t.Fatal(err)
	}
	_, err = p.Get(ctx, "data-science")
	problem(t, err, "not_found", "")
}
