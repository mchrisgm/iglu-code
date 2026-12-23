package entitlements

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

// A flag names a policy field and a value of it, or it would hold nothing back.
func TestEveryFlagHoldsAPolicyFieldAtItsDefault(t *testing.T) {
	for _, f := range flags {
		def, ok := registry.Lookup(f.Field)
		if !ok || def.Label == "" || !same(def.Default, f.Off) {
			t.Errorf("%s has the default %v and is held at %v", f.Field, def.Default, f.Off)
		}
	}
}

// A new feature reaches people on the preview channel first, and a flag gives
// nobody what their policies do not (spec §15.4).
func TestAFeatureIsHeldBackFromTheStableChannel(t *testing.T) {
	ctx := context.Background()
	s, pool := newService(t)
	early := sql(t, pool, `INSERT INTO groups (name) VALUES ('Early')`)
	quants := sql(t, pool, `INSERT INTO groups (name) VALUES ('Quants')`)
	policy(t, pool, "Early features", "grant", `{"upgrades.release_channel": "preview"}`, early)
	policy(t, pool, "Jobs", "grant", `{"jobs.jobs": "scheduled"}`, quants)

	jobs := func(groups ...string) (string, Step) {
		t.Helper()
		got, err := s.ForGroups(ctx, groups)
		if err != nil {
			t.Fatal(err)
		}
		return string(got["jobs.jobs"].Value), got["jobs.jobs"].From()
	}
	if v, _ := jobs(quants); v != `"scheduled"` {
		t.Errorf("a feature that is on for everybody is %s", v)
	}
	before, ok, err := s.SetFlag(ctx, "jobs.jobs", Channels{Preview: true}, pgtype.UUID{})
	if err != nil || !ok || before != (Channels{true, true}) {
		t.Fatalf("%+v %v %v", before, ok, err)
	}
	if v, from := jobs(quants); v != `"off"` || from.Layer != LayerRule || from.Reason != "not on for the stable release channel" {
		t.Errorf("on the stable channel it is %s, from %+v", v, from)
	}
	if v, _ := jobs(quants, early); v != `"scheduled"` {
		t.Errorf("on the preview channel it is %s", v)
	}
	if v, _ := jobs(early); v != `"off"` {
		t.Errorf("without a policy that gives it, it is %s", v)
	}
	if _, ok, err := s.SetFlag(ctx, "features.terminal", Channels{}, pgtype.UUID{}); ok || err != nil {
		t.Errorf("a feature without a flag was set: %v %v", ok, err)
	}
}
