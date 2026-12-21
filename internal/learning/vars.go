package learning

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/datasources"
)

// DemoSource is the demo market-data database every practice igloo may use
// (spec §29.3).
const DemoSource = datasources.DemoSource

// TutorialSafeTag marks a real data source admins allow tutorials to use;
// data.tutorial_source prefers an entitled one over the demo database.
const TutorialSafeTag = "tutorial-safe"

// entitledLists are the names first_entitled() accepts, by the entitlement
// each one reads.
var entitledLists = map[string]string{
	"templates":   "igloos.allowed_templates",
	"apps":        "workspace.apps",
	"egress_sets": "network.egress_sets",
	"runtimes":    "runtimes.allowed",
	"site_types":  "hosting.site_types",
}

var (
	varPattern   = regexp.MustCompile(`\{\{\s*([^{}]*?)\s*\}\}`)
	firstPattern = regexp.MustCompile(`^first_entitled\('([a-z_]+)'\)$`)
)

// checkVars refuses step text with variables other than the fixed ones.
func checkVars(text string) error {
	for _, m := range varPattern.FindAllStringSubmatch(text, -1) {
		if m[1] == "data.tutorial_source" {
			continue
		}
		if f := firstPattern.FindStringSubmatch(m[1]); f != nil {
			if _, ok := entitledLists[f[1]]; ok {
				continue
			}
		}
		return fmt.Errorf("unknown variable {{%s}}: use data.tutorial_source or first_entitled('name') with a name from %v", m[1], slices.Sorted(maps.Keys(entitledLists)))
	}
	return nil
}

// Fill puts the person's values into a step's text (spec §29.3). A list the
// person has nothing in fills with an empty string.
func Fill(text string, f Facts) string {
	return varPattern.ReplaceAllStringFunc(text, func(v string) string {
		name := varPattern.FindStringSubmatch(v)[1]
		if name == "data.tutorial_source" {
			return f.TutorialSource()
		}
		m := firstPattern.FindStringSubmatch(name)
		if m == nil {
			return v
		}
		var list []string
		_ = json.Unmarshal(f.Entitlements[entitledLists[m[1]]], &list)
		if len(list) == 0 {
			return ""
		}
		return list[0]
	})
}

// TutorialSource is the data source data tutorials use: an entitled real
// source admins tagged tutorial-safe, else the demo database.
func (f Facts) TutorialSource() string {
	for _, s := range f.DataAccess {
		if slices.Contains(s.Tags, TutorialSafeTag) {
			return s.Slug
		}
	}
	return DemoSource
}
