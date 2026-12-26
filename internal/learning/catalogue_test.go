package learning

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

func TestTheBuiltInLibraryLoads(t *testing.T) {
	c, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	// The spec's library (§29.3), one tutorial per entry, plus the
	// "Handling firm data" training its examples gate on.
	for _, id := range strings.Fields(`welcome first-igloo finish-and-resume open-apps request-access download-a-file find-anything get-help
		new-project-repo clone-commit-push install-packages host-web-app run-schedule-job review-pr-igloo cli-localhost pair-with-colleague
		notebook-basics query-demo-data open-network-drive share-dashboard schedule-notebook save-a-version work-in-rstudio windows-desktop
		decide-access-requests approve-downloads quarterly-access-review manage-team-quotas team-template
		setup-wizard group-and-policies per-group-setting add-data-source package-registries live-console kill-switch-drill export-import-config approve-change
		information-barrier export-person-data retention-purge handling-firm-data`) {
		if _, ok := c[id]; !ok {
			t.Errorf("missing %s", id)
		}
	}
}

// A requires rule that gives anything but true, such as a bare enum field,
// would hide its tutorial from everyone.
func TestEveryBuiltInTutorialCanBeOffered(t *testing.T) {
	c, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	// A person with everything switched on.
	all := Facts{Entitlements: map[string]json.RawMessage{}, DataAccess: []DataSource{{Type: "smb"}}}
	for _, d := range registry.All() {
		var v any = 1
		switch {
		case d.Type == registry.TypeBool:
			v = true
		case d.Type == registry.TypeEnum:
			v = d.Allowed[len(d.Allowed)-1]
		case len(d.Allowed) > 0:
			v = d.Allowed
		case d.Key == "source.providers":
			v = []string{"github"}
		}
		raw, _ := json.Marshal(v)
		all.Entitlements[d.Key] = raw
	}
	for _, tu := range c {
		for _, m := range regexp.MustCompile(`'([a-z_.]+)' in permissions`).FindAllStringSubmatch(tu.Requires, -1) {
			all.Permissions = append(all.Permissions, m[1])
		}
	}
	for _, id := range c.IDs() {
		if !Holds(c[id].Requires, all) {
			t.Errorf("%s is never offered: requires %q", id, c[id].Requires)
		}
	}
}

// Every target a built-in tutorial points at is a data-tour id in the web
// app, so no spotlight points at nothing (spec §29.3, §33).
func TestEveryTargetIsInTheWebApp(t *testing.T) {
	ids := map[string]bool{}
	attr := regexp.MustCompile(`data-tour="([a-z0-9-]+)"`)
	err := filepath.WalkDir("../../web/src", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".tsx") {
			return err
		}
		src, err := os.ReadFile(path) //nolint:gosec // test reads the repository
		for _, m := range attr.FindAllSubmatch(src, -1) {
			ids[string(m[1])] = true
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	c, _ := Builtins()
	for _, id := range c.IDs() {
		for i, s := range c[id].Steps {
			if s.Target != "" && !ids[s.Target] {
				t.Errorf("%s step %d: no element has data-tour=%q", id, i+1, s.Target)
			}
		}
	}
}

// An admin tutorial names the permission it is for; a misspelt one would
// hide the tutorial from everyone.
func TestEveryPermissionATutorialNamesExists(t *testing.T) {
	c, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`'([a-z_.]+)' in permissions`)
	admin := 0
	for _, tu := range c {
		for _, m := range named.FindAllStringSubmatch(tu.Requires, -1) {
			if _, ok := roles.Lookup(roles.Permission(m[1])); !ok {
				t.Errorf("%s requires unknown permission %q", tu.ID, m[1])
			}
		}
		if slices.Contains(tu.Audience, "admin") && !named.MatchString(tu.Requires) && !slices.Contains(tu.Audience, "approver") {
			t.Errorf("%s is for admins but names no permission", tu.ID)
		}
		if named.MatchString(tu.Requires) {
			admin++
		}
	}
	if admin == 0 {
		t.Fatal("no tutorial is gated on a permission")
	}
	if !Holds("'groups.manage' in permissions", Facts{Permissions: []string{"groups.manage"}}) || Holds("'groups.manage' in permissions", Facts{}) {
		t.Fatal("permissions are not read")
	}
}

func TestTheLibraryIsListedAsALearningPath(t *testing.T) {
	c, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	ids := c.Ordered()
	at := map[string]int{}
	for i, id := range ids {
		at[id] = i
	}
	if len(ids) != len(c) || at["welcome"] > at["first-igloo"] || at["first-igloo"] > at["setup-wizard"] {
		t.Fatalf("order: %v", ids)
	}
	for _, id := range ids {
		for _, p := range c[id].Prerequisites {
			if at[p] > at[id] && slices.Contains(c[id].Audience, "everyone") == slices.Contains(c[p].Audience, "everyone") {
				t.Errorf("%s comes before its prerequisite %s", id, p)
			}
		}
	}
}

func TestACatalogueRefusesMissingAndCircularPrerequisites(t *testing.T) {
	tut := func(id, pre string) string {
		return "id: " + id + "\nversion: 1\ntitle: T\naudience: [everyone]\nduration_min: 1\nprerequisites: [" + pre + "]\nsteps:\n  - title: S\n"
	}
	_, err := load(fstest.MapFS{"a.yaml": {Data: []byte(tut("a", "b"))}, "b.yaml": {Data: []byte(tut("b", "a"))}, "c.yaml": {Data: []byte(tut("c", "nope"))}})
	for _, want := range []string{"a: its prerequisites lead back", "b: its prerequisites lead back", `c: prerequisite "nope"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q in %v", want, err)
		}
	}
	if _, err := load(fstest.MapFS{"x.yaml": {Data: []byte(tut("y", ""))}}); err == nil || !strings.Contains(err.Error(), "match the file name") {
		t.Errorf("file name: %v", err)
	}
}

func TestParseRefusesABadTutorial(t *testing.T) {
	_, err := Parse([]byte(`id: Bad_ID
version: 0
title: ""
audience: [martians]
duration_min: 0
surprise: true
steps: []
`))
	if err == nil || !strings.Contains(err.Error(), "surprise") {
		t.Fatalf("unknown field: %v", err)
	}
	_, err = Parse([]byte(`id: bad
version: 1
title: T
audience: [martians]
duration_min: 3
requires: "nope.x"
steps:
  - title: A
    target: Not An Id
  - title: B
    target: ok-id
  - title: C
    complete_when: { event: made.up }
  - title: D
    quiz: { question: Q, options: [one], answer: 3 }
`))
	for _, want := range []string{"martians", "requires:", "step 1: target", "step 2: where", "step 3: complete_when", "step 4: a quiz"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q in %v", want, err)
		}
	}
}

func TestStepsAndScoresFollowTheEntitlements(t *testing.T) {
	c, _ := Builtins()
	fh := c["finish-and-resume"]
	without := fh.For(facts(map[string]any{"features.snapshots": false}))
	with := fh.For(facts(map[string]any{"features.snapshots": true}))
	if len(with) != len(without)+1 {
		t.Fatalf("snapshot step: %d vs %d", len(with), len(without))
	}
	quiz := with[len(with)-1].Index
	if pct, ok := fh.Score(with, map[int]int{quiz: 0}); pct != 100 || !ok {
		t.Errorf("right answer: %d %v", pct, ok)
	}
	if pct, ok := fh.Score(with, map[int]int{quiz: 2}); pct != 0 || ok {
		t.Errorf("wrong answer: %d %v", pct, ok)
	}
	if pct, ok := c["welcome"].Score(c["welcome"].For(Facts{}), nil); pct != 100 || !ok {
		t.Errorf("no quiz: %d %v", pct, ok)
	}
	if c["first-igloo"].Offered(facts(map[string]any{"igloos.max_igloos": 0})) {
		t.Error("offered with no igloos allowed")
	}
}

// A step waits for an audited action by name; a renamed or misspelt action
// would leave it waiting for ever.
func TestEveryActivityActionIsWritten(t *testing.T) {
	var src []byte
	for _, pattern := range []string{"../api/*.go", "../igloos/*.go", "../hosting/*.go", "../ops/*.go", "../privacy/*.go", "../jobs/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if !strings.HasSuffix(name, "_test.go") {
				b, err := os.ReadFile(name) //nolint:gosec // test reads the repository
				if err != nil {
					t.Fatal(err)
				}
				src = append(src, b...)
			}
		}
	}
	for action := range activityEvents {
		// Igloo actions are written as "igloo." and the action's name.
		verb, igloo := strings.CutPrefix(action, "igloo.")
		written := strings.Contains(string(src), `"`+action+`"`) || igloo && strings.Contains(string(src), `name: "`+verb+`"`)
		// A crossing's is "barrier.crossing_" and the decision.
		written = written || strings.HasPrefix(action, "barrier.crossing_") && strings.Contains(string(src), `"barrier.crossing_"+`)
		if !written {
			t.Errorf("no code writes the audit action %q", action)
		}
	}
}

// At home there is nobody to approve, to invite or to teach (home spec §44.3).
func TestTutorialsAtHomeAreForOnePerson(t *testing.T) {
	cat, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	f := Facts{Entitlements: policyDefaults(), Permissions: []string{"changes.approve", "groups.manage", "barriers.manage", "ops.emergency_stop", "settings.manage", "privacy.manage", "catalog.data.manage"}, Home: true}
	for key, value := range map[string]string{"igloos.max_igloos": "5", "hosting.enabled": "true", "collab.collaboration": `"edit"`, "templates.publish_team": `"direct"`} {
		f.Entitlements[key] = []byte(value)
	}
	for _, id := range []string{"approve-change", "approve-downloads", "decide-access-requests", "export-person-data", "group-and-policies", "handling-firm-data", "information-barrier", "install-packages",
		"kill-switch-drill", "manage-team-quotas", "pair-with-colleague", "per-group-setting", "quarterly-access-review", "request-access", "retention-purge", "setup-wizard", "share-dashboard", "team-template"} {
		if _, ok := cat[id]; !ok {
			t.Errorf("there is no tutorial %s", id)
		} else if cat[id].Offered(f) {
			t.Errorf("%s is offered at home", id)
		}
	}
	for _, id := range []string{"welcome", "first-igloo", "find-anything", "host-web-app", "add-data-source"} {
		if !cat[id].Offered(f) {
			t.Errorf("%s is not offered at home", id)
		}
	}
	for id, tutorial := range cat {
		if !tutorial.Offered(f) {
			continue
		}
		for _, need := range tutorial.Prerequisites {
			if !cat[need].Offered(f) {
				t.Errorf("%s needs %s, which is not offered at home", id, need)
			}
		}
	}
}
