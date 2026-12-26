package learning

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestTheEmbeddedNotesAndGuideParse(t *testing.T) {
	notes, err := Notes()
	if err != nil || len(notes) == 0 {
		t.Fatalf("notes: %v, %d", err, len(notes))
	}
	help := Help()
	if len(help) < 5 {
		t.Fatalf("help sections: %d", len(help))
	}
	for _, s := range help {
		if s.ID == "" || s.Title == "" || s.Body == "" {
			t.Errorf("section %+v is missing a part", s.ID)
		}
		if strings.Contains(s.Body, "routes:") {
			t.Errorf("section %s shows its routes comment", s.ID)
		}
	}
}

func TestReleaseNotesAreCheckedAndFiltered(t *testing.T) {
	for name, src := range map[string]string{
		"order":    "- {version: 0.1.0, id: a, title: A, body: a}\n- {version: 0.2.0, id: b, title: B, body: b}\n",
		"version":  "- {version: '1.0', id: a, title: A, body: a}\n",
		"twice":    "- {version: 0.1.0, id: a, title: A, body: a}\n- {version: 0.1.0, id: a, title: A, body: a}\n",
		"requires": "- {version: 0.1.0, id: a, title: A, body: a, requires: 'nope.nothing'}\n",
		"unknown":  "- {version: 0.1.0, id: a, title: A, body: a, colour: red}\n",
	} {
		if _, err := parseNotes([]byte(src)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	notes, err := parseNotes([]byte("- {version: 0.10.0, id: new, title: N, body: n, requires: hosting.enabled}\n- {version: 0.9.1, id: mid, title: M, body: m}\n- {version: 0.2.0, id: old, title: O, body: o}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if LatestNotes(notes) != "0.10.0" {
		t.Errorf("latest: %s", LatestNotes(notes))
	}
	off := Facts{Entitlements: map[string]json.RawMessage{"hosting.enabled": json.RawMessage("false")}}
	on := Facts{Entitlements: map[string]json.RawMessage{"hosting.enabled": json.RawMessage("true")}}
	ids := func(ns []Note) (out []string) {
		for _, n := range ns {
			out = append(out, n.ID)
		}
		return out
	}
	if got := ids(WhatsNew(notes, "0.2.0", off)); strings.Join(got, ",") != "mid" {
		t.Errorf("seen 0.2.0 without hosting: %v", got)
	}
	if got := ids(WhatsNew(notes, "0.2.0", on)); strings.Join(got, ",") != "new,mid" {
		t.Errorf("seen 0.2.0 with hosting (0.10 is newer than 0.9): %v", got)
	}
	if got := WhatsNew(notes, "0.10.0", on); len(got) != 0 {
		t.Errorf("seen everything: %v", ids(got))
	}
}

func TestHelpMapsPagesToSections(t *testing.T) {
	help := parseHelp("# Guide\n\nintro\n\n## Your dashboard\n<!-- routes: / -->\n\nCards.\n\n## Igloos\n<!-- routes: /igloos/* /igloo-list -->\n\n**Open** it.\n\n## Shortcuts\n\nKeys.\n")
	if len(help) != 3 || help[1].ID != "igloos" || len(help[1].Routes) != 2 {
		t.Fatalf("sections: %+v", help)
	}
	if !strings.HasPrefix(help[1].Body, "**Open** it.") {
		t.Errorf("body keeps its markdown without the routes comment: %q", help[1].Body)
	}
	for route, want := range map[string]string{"/": "your-dashboard", "/igloos/abc/data": "igloos", "/igloo-list": "igloos", "/learn": "", "/igloosx": ""} {
		if got := HelpFor(help, route); got != want {
			t.Errorf("%s: %q, want %q", route, got, want)
		}
	}
}

// What needs other people is not in the help of a home, nor its settings in a
// company's (home spec §44.3).
func TestHelpIsForACompanyOrAHome(t *testing.T) {
	ids := func(home bool) (out []string) {
		for _, s := range HelpOf(home) {
			out = append(out, s.ID)
			if strings.Contains(s.Body, "<!--") {
				t.Errorf("%s shows a comment", s.ID)
			}
		}
		return out
	}
	company, home := ids(false), ids(true)
	for _, id := range []string{"my-approvals", "report-a-problem", "shared-with-me"} {
		if !slices.Contains(company, id) || slices.Contains(home, id) {
			t.Errorf("%s is for a company alone", id)
		}
	}
	if slices.Contains(company, "home-settings") || !slices.Contains(home, "home-settings") {
		t.Error("Home settings is for a home alone")
	}
	if !slices.Contains(company, "jobs") || !slices.Contains(home, "jobs") {
		t.Error("Jobs is for both")
	}
}

// Every page a signed-in person can open has a section in the user guide, so
// the help panel never opens on the wrong one (spec §29.1, §32 item 3).
func TestEveryPageHasHelp(t *testing.T) {
	src, err := os.ReadFile("../../web/src/main.tsx")
	if err != nil {
		t.Fatal(err)
	}
	routes := regexp.MustCompile(`<Route path="([a-z][^"]*)"`).FindAllSubmatch(src, -1)
	if len(routes) < 50 {
		t.Fatalf("found only %d routes: has main.tsx changed?", len(routes))
	}
	for _, m := range routes {
		if route := "/" + strings.ReplaceAll(string(m[1]), ":", ""); HelpFor(Help(), route) == "" {
			t.Errorf("no section of docs/user-guide.md names %s", route)
		}
	}
}
