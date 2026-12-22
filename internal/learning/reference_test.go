package learning

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestTheAuthoringGuideIsCurrent keeps docs/tutorial-authoring.md in step with
// the format: every field, audience and event is in it, and its list of
// targets is the web app's (spec §32 item 3).
func TestTheAuthoringGuideIsCurrent(t *testing.T) {
	src, err := os.ReadFile("../../docs/tutorial-authoring.md")
	if err != nil {
		t.Fatal(err)
	}
	guide := string(src)
	want, err := WithTargets(guide, os.DirFS("../../web/src"))
	if err != nil {
		t.Fatal(err)
	}
	if want != guide {
		t.Error("docs/tutorial-authoring.md is out of date; run `make generate`")
	}
	_, rest, _ := strings.Cut(guide, "```yaml\n")
	example, _, _ := strings.Cut(rest, "```")
	if tu, err := Parse([]byte(example)); err != nil {
		t.Errorf("the guide's example: %v", err)
	} else if at := tu.Steps[1].Target; !strings.Contains(guide[strings.Index(guide, "<!-- targets:start"):], "`"+at+"`") {
		t.Errorf("the guide's example points at %q, which is not a target", at)
	}
	names := slices.Concat(Audiences, Events)
	for _, v := range []any{Tutorial{}, Step{}, Quiz{}} {
		for f := range reflect.TypeOf(v).Fields() {
			name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			names = append(names, name)
		}
	}
	for _, name := range names {
		if !strings.Contains(guide, "`"+name+"`") {
			t.Errorf("docs/tutorial-authoring.md does not explain %q", name)
		}
	}
}

// Every server event a step can wait for has an action that sends it, or the
// step would never complete itself.
func TestEveryServerEventIsSent(t *testing.T) {
	sent := map[string]bool{
		// The app sends these itself.
		"page.opened": true, "dialog.opened": true, "dialog.field_set": true, "palette.opened": true, "help.opened": true,
		"job.scheduled": true, // with jobs (§23, P2)
	}
	for _, events := range activityEvents {
		for _, e := range events {
			sent[e] = true
		}
	}
	for _, e := range Events {
		if !sent[e] {
			t.Errorf("no audited action sends %q", e)
		}
	}
}
