package barriers

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// firm is a test database with people, groups and barriers made by name.
type firm struct {
	t *testing.T
	s *Service
	// ids holds everything made, by name.
	ids map[string]string
}

func newFirm(t *testing.T) *firm {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return &firm{t: t, s: New(pool, groups.New(pool)), ids: map[string]string{}}
}

func (f *firm) id(sql string, args ...any) (id string) {
	f.t.Helper()
	if err := f.s.pool.QueryRow(f.t.Context(), sql, args...).Scan(&id); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

// join puts the person in the groups, making each the first time.
func (f *firm) join(person string, in ...string) {
	f.t.Helper()
	if f.ids[person] == "" {
		f.ids[person] = f.id(`INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, person)
	}
	for _, g := range in {
		f.id(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2) RETURNING group_id::text`, f.group(g), f.ids[person])
	}
}

func (f *firm) group(name string) string {
	f.t.Helper()
	if f.ids[name] == "" {
		f.ids[name] = f.id(`INSERT INTO groups (name) VALUES ($1) RETURNING id::text`, name)
	}
	return f.ids[name]
}

func (f *firm) barrier(name, mode, a, b string) {
	f.t.Helper()
	f.ids[name] = f.id(`INSERT INTO barriers (name, mode) VALUES ($1, $2) RETURNING id::text`, name, mode)
	for side, g := range map[string]string{"a": a, "b": b} {
		f.id(`INSERT INTO barrier_sides (barrier_id, side, group_id) VALUES ($1, $2, $3) RETURNING group_id::text`, f.ids[name], side, f.group(g))
	}
}

func (f *firm) crossing(barrier, user, other, expires string) {
	f.t.Helper()
	f.id(`INSERT INTO barrier_crossings (barrier_id, user_id, counterpart_json, reason, status, days, expires_at)
		VALUES ($1, $2, jsonb_build_object('type', 'user', 'id', $3::text), 'a joint review', 'approved', 7, now() + $4::interval) RETURNING id::text`,
		f.ids[barrier], f.ids[user], f.ids[other], expires)
}

// stopped is the barrier between the two, or "" when they may meet.
func (f *firm) stopped(actor, other string) string {
	f.t.Helper()
	stop, err := f.s.Check(f.t.Context(), f.ids[actor], f.ids[other])
	if err != nil {
		f.t.Fatal(err)
	}
	if stop == nil {
		return ""
	}
	return stop.Name
}

func (f *firm) expect(actor, other, barrier string) {
	f.t.Helper()
	for _, pair := range [][2]string{{actor, other}, {other, actor}} {
		if got := f.stopped(pair[0], pair[1]); got != barrier {
			f.t.Errorf("%s and %s are stopped by %q; want %q", pair[0], pair[1], got, barrier)
		}
	}
}

func TestACrossingOpensOnlyItsTwoPeopleUntilItRunsOut(t *testing.T) {
	f := newFirm(t)
	f.barrier("wall", CrossingRequired, "Research", "Trading")
	f.join("Rita", "Research")
	f.join("Ravi", "Research")
	f.join("Tom", "Trading")
	f.join("Tess", "Trading")
	f.crossing("wall", "Rita", "Tom", "7 days")
	f.crossing("wall", "Ravi", "Tess", "-1 second")
	f.expect("Rita", "Tom", "")
	f.expect("Rita", "Tess", "wall")
	f.expect("Ravi", "Tom", "wall")
	f.expect("Ravi", "Tess", "wall")
	f.expect("Rita", "Ravi", "")
}

func TestSomeoneOnBothSidesMeetsNeither(t *testing.T) {
	f := newFirm(t)
	f.barrier("wall", Block, "Research", "Trading")
	f.join("Bo", "Research", "Trading")
	f.join("Rita", "Research")
	f.join("Tom", "Trading")
	f.join("Nina")
	f.expect("Bo", "Rita", "wall")
	f.expect("Bo", "Tom", "wall")
	f.expect("Bo", "Nina", "")
}

func TestASecondBarrierStillStopsAfterTheFirstIsCrossed(t *testing.T) {
	f := newFirm(t)
	f.barrier("research wall", CrossingRequired, "Research", "Trading")
	f.barrier("deal wall", CrossingRequired, "Deal team", "Trading")
	f.join("Bob", "Research", "Deal team")
	f.join("Pete", "Trading")
	f.crossing("research wall", "Bob", "Pete", "7 days")
	f.expect("Bob", "Pete", "deal wall")
	f.crossing("deal wall", "Bob", "Pete", "7 days")
	f.expect("Bob", "Pete", "")
}

func TestASwitchedOffBarrierStopsNothingAndSidesReachDownTheGroups(t *testing.T) {
	f := newFirm(t)
	f.barrier("wall", Block, "Research", "Trading")
	f.join("Quinn", "Quants") // Quants sits under Research
	f.id(`INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2) RETURNING group_id::text`, f.group("Quants"), f.group("Research"))
	f.join("Tom", "Trading")
	f.expect("Quinn", "Tom", "wall")
	f.id(`UPDATE barriers SET enabled = false RETURNING id::text`)
	f.expect("Quinn", "Tom", "")
}

func TestEveryBarrierBetweenTwoPeopleCanBeAskedFor(t *testing.T) {
	f := newFirm(t)
	f.barrier("research wall", CrossingRequired, "Research", "Trading")
	f.barrier("deal wall", CrossingRequired, "Deal team", "Trading")
	f.join("Bob", "Research", "Deal team")
	f.join("Pete", "Trading")
	f.join("Cora")
	asked := map[string]string{} // both at once: the second waits beside the first
	for range 2 {
		c, err := f.s.Request(f.t.Context(), f.ids["Bob"], f.ids["Pete"], "a joint review", 7)
		if err != nil {
			t.Fatalf("after %v: %v", asked, err)
		}
		asked[c.Barrier] = c.ID
	}
	again := func(when string) {
		t.Helper()
		_, err := f.s.Request(f.t.Context(), f.ids["Bob"], f.ids["Pete"], "a joint review", 7)
		if p, ok := errors.AsType[*Problem](err); !ok || p.Code != "duplicate" {
			t.Fatalf("%s = %v", when, err)
		}
	}
	again("with both waiting")
	for _, id := range asked {
		if _, err := f.s.Decide(t.Context(), id, f.ids["Cora"], true, ""); err != nil {
			t.Fatal(err)
		}
	}
	f.expect("Bob", "Pete", "")
	again("with both crossed")
}

// A block barrier cannot be crossed, so no crossing of another is worth
// approving, whichever barrier was made first.
func TestABlockBarrierComesBeforeACrossableOne(t *testing.T) {
	for range 4 { // the ids, and so the order without the rule, are random
		f := newFirm(t)
		f.barrier("crossable", CrossingRequired, "Research", "Trading")
		f.barrier("blocked", Block, "Deal team", "Trading")
		f.join("Bob", "Research", "Deal team")
		f.join("Pete", "Trading")
		_, err := f.s.Request(t.Context(), f.ids["Bob"], f.ids["Pete"], "a joint review", 7)
		if p, ok := errors.AsType[*Problem](err); !ok || p.Code != "not_crossable" {
			t.Fatalf("request = %v", err)
		}
	}
}

// site gives owner a hosted site in an igloo of its own.
func (f *firm) site(owner, name, exposure, audience string) string {
	f.t.Helper()
	igloo := f.id(`INSERT INTO igloos (owner_id, name) VALUES ($1, $2) RETURNING id::text`, f.ids[owner], name)
	f.ids[name] = f.id(`INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure, audience_json) VALUES ($1, $2, $3, 'live_port', 8501, $4, $5) RETURNING id::text`,
		igloo, f.ids[owner], name, exposure, audience)
	return f.ids[name]
}

func (f *firm) project(owner, name string, members ...string) string {
	f.t.Helper()
	f.ids[name] = f.id(`INSERT INTO projects (name, slug, owner_id) VALUES ($1, $1, $2) RETURNING id::text`, name, f.ids[owner])
	for _, m := range members {
		f.id(`INSERT INTO project_members (project_id, user_id) VALUES ($1, $2) RETURNING user_id::text`, f.ids[name], f.ids[m])
	}
	return f.ids[name]
}

func TestACrossingToAResourceOpensOnlyThat(t *testing.T) {
	f := newFirm(t)
	f.join("Rita", "Research")
	f.join("Tom", "Trading")
	f.join("Quinn")
	margins := f.site("Tom", "margins", "iglu_users", `{"users": [], "groups": []}`)
	limits := f.site("Tom", "limits", "iglu_users", `{"users": [], "groups": []}`)
	f.barrier("wall", CrossingRequired, "Research", "Trading")
	ctx, on := t.Context(), Resource{Site, margins}
	c, err := f.s.Request(ctx, f.ids["Rita"], f.ids["Tom"], "We agree the margins together", 7, on)
	if err != nil {
		t.Fatal(err)
	}
	if c.Resource != on || c.ResourceName != "margins" || c.Counterpart != f.ids["Tom"] || c.CounterpartName != "Tom" {
		t.Errorf("request = %+v", c)
	}
	if _, err := f.s.Request(ctx, f.ids["Rita"], f.ids["Tom"], "We agree the margins together", 7, on); err == nil {
		t.Error("the same crossing was asked for twice")
	}
	if _, err := f.s.Decide(ctx, c.ID, f.ids["Tom"], true, ""); err == nil {
		t.Error("the site's owner approved a crossing to it")
	}
	stopped := func(actor, other string, on ...Resource) bool {
		t.Helper()
		stop, err := f.s.Check(ctx, f.ids[actor], f.ids[other], on...)
		if err != nil {
			t.Fatal(err)
		}
		return stop != nil
	}
	if !stopped("Rita", "Tom", on) {
		t.Error("a crossing opened before it was approved")
	}
	if _, err := f.s.Decide(ctx, c.ID, f.ids["Quinn"], true, ""); err != nil {
		t.Fatal(err)
	}
	if stopped("Rita", "Tom", on) || stopped("Tom", "Rita", on) {
		t.Error("the approved crossing does not open its site")
	}
	if !stopped("Rita", "Tom") || !stopped("Rita", "Tom", Resource{Site, limits}) || !stopped("Rita", "Tom", Resource{Project, margins}) {
		t.Error("a crossing to one site opened something else")
	}
	if barred, err := f.s.Barred(ctx, f.ids["Rita"]); err != nil || !slices.Contains(barred, f.ids["Tom"]) {
		t.Errorf("barred = %v, %v: a crossing to a site shows its owner", barred, err)
	}
	if opened, err := f.s.Opened(ctx, f.ids["Rita"]); err != nil || len(opened) != 1 || !opened[on] {
		t.Errorf("opened = %v, %v", opened, err)
	}
	if badge, err := f.s.Between(ctx, f.ids["Rita"], f.ids["Tom"], on); err != nil || badge == nil || badge.ID != c.ID {
		t.Errorf("badge on the site = %+v, %v", badge, err)
	}
	if badge, err := f.s.Between(ctx, f.ids["Rita"], f.ids["Tom"], Resource{Site, limits}); err != nil || badge != nil {
		t.Errorf("badge on another site = %+v, %v", badge, err)
	}
	// A crossing between the two can still be asked for, and opens all of it.
	if _, err := f.s.Request(ctx, f.ids["Rita"], f.ids["Tom"], "We now work on all of it", 7); err != nil {
		t.Errorf("a crossing between the two after one to a site: %v", err)
	}
	if _, err := f.s.Revoke(ctx, c.ID, ""); err != nil {
		t.Fatal(err)
	}
	if !stopped("Rita", "Tom", on) {
		t.Error("a revoked crossing still opens its site")
	}
}

func TestANewBarrierReportsWhatItCutsOff(t *testing.T) {
	f := newFirm(t)
	ctx := t.Context()
	f.join("Rita", "Research")
	f.join("Ravi", "Research")
	f.join("Tom", "Trading", "Desk")
	f.join("Tess", "Trading", "Desk")
	f.join("Quinn") // compliance: on no side, and exempt
	f.site("Rita", "named", "iglu_users", `{"users": ["`+f.ids["Tom"]+`", "`+f.ids["Ravi"]+`"], "groups": []}`)
	f.site("Rita", "grouped", "iglu_users", `{"users": [], "groups": ["`+f.ids["Desk"]+`"]}`)
	f.site("Rita", "alone", "private", `{"users": ["`+f.ids["Tom"]+`"], "groups": []}`)
	f.site("Ravi", "within", "iglu_users", `{"users": ["`+f.ids["Rita"]+`"], "groups": []}`)
	model := f.project("Tom", "model", "Rita", "Tess", "Quinn")
	f.project("Tom", "desk-only", "Tess")
	prices := f.id(`INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable, barrier_side, owner_user_ids)
		VALUES ('prices', 'Prices', 'postgres', 'prod', 'internal', '{service}', true, $1, ARRAY[$2::uuid]) RETURNING id::text`, f.ids["Trading"], f.ids["Quinn"])
	for _, who := range []string{"Rita", "Tess"} {
		f.id(`INSERT INTO data_access_grants (user_id, source_id, mode, auth_mode, expires_at) VALUES ($1, $2, 'read', 'service', now() + interval '7 days') RETURNING id::text`,
			f.ids[who], prices)
	}
	notes := f.id(`INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'notes', 'saved') RETURNING id::text`, f.ids["Rita"])
	for _, who := range []string{"Tess", "Ravi"} {
		f.id(`INSERT INTO shares (igloo_id, grantee_user_id, created_by, created_at, expires_at) VALUES ($1, $2, $3, now(), now() + interval '1 day') RETURNING id::text`, notes, f.ids[who], f.ids["Rita"])
	}
	// Live collaboration (spec §12.19): Tom is a guest of Rita's, and Quinn's
	// guests stand on two sides, where the one who came first stays.
	neutral := f.id(`INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'neutral', 'running') RETURNING id::text`, f.ids["Quinn"])
	for _, g := range [][2]string{{notes, "Tom"}, {neutral, "Ravi"}, {neutral, "Tom"}} {
		f.id(`WITH c AS (INSERT INTO collab_sessions (igloo_id, started_at, ends_at) VALUES ($1, now(), now() + interval '1 hour') ON CONFLICT (igloo_id) DO UPDATE SET ends_at = excluded.ends_at RETURNING id)
			INSERT INTO collab_participants (session_id, user_id, role, invited_at, ends_at) SELECT id, $2, 'pair', clock_timestamp(), now() + interval '1 hour' FROM c RETURNING session_id::text`, g[0], f.ids[g[1]])
	}
	f.barrier("wall", CrossingRequired, "Research", "Trading")
	scan := func(exempt ...string) map[string][]string {
		t.Helper()
		b, err := f.s.Get(ctx, f.ids["wall"])
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := f.s.Suspend(ctx, b, exempt)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]string{}
		for _, x := range fresh {
			for _, p := range x.People {
				for name, id := range f.ids {
					if id == p {
						out[x.Name] = append(out[x.Name], name)
					}
				}
			}
			slices.Sort(out[x.Name])
		}
		return out
	}
	want := map[string][]string{"named": {"Tom"}, "grouped": {"Tess", "Tom"}, "model": {"Rita"}, "notes": {"Tess", "Tom"}, "neutral": {"Tom"}, "Prices": {"Rita"}}
	if got := scan(f.ids["Quinn"]); !reflect.DeepEqual(got, want) {
		t.Errorf("cut off = %v, want %v", got, want)
	}
	if got := scan(f.ids["Quinn"]); len(got) != 0 {
		t.Errorf("reported again: %v", got)
	}
	all, err := f.s.Suspended(ctx, f.ids["wall"])
	if err != nil || len(all) != 6 {
		t.Fatalf("the report = %+v, %v", all, err)
	}
	for _, x := range all {
		if x.ID == model && (!slices.Equal(x.OwnerNames, []string{"Tom"}) || !slices.Equal(x.PeopleNames, []string{"Rita"}) || x.Kind != Project) {
			t.Errorf("the project's line = %+v", x)
		}
	}
	// Someone new to the group is reported alone; a crossing and a change of
	// groups take lines away.
	f.join("Theo", "Trading", "Desk")
	if got := scan(); !reflect.DeepEqual(got, map[string][]string{"grouped": {"Theo"}}) {
		t.Errorf("after Theo joined: %v", got)
	}
	f.crossing("wall", "Rita", "Tom", "7 days")
	f.crossing("wall", "Rita", "Tess", "7 days")
	f.crossing("wall", "Theo", "Rita", "7 days")
	f.crossing("wall", "Tom", "Ravi", "7 days")
	if got := scan(); len(got) != 0 {
		t.Errorf("after the crossings: %v", got)
	}
	if all, err = f.s.Suspended(ctx, f.ids["wall"]); err != nil || len(all) != 1 || all[0].Name != "Prices" {
		t.Errorf("after the crossings the report = %+v, %v; no crossing opens a data source", all, err)
	}
	f.id(`UPDATE barriers SET enabled = false WHERE id = $1 RETURNING id::text`, f.ids["wall"])
	scan()
	if all, err = f.s.Suspended(ctx, f.ids["wall"]); err != nil || len(all) != 0 {
		t.Errorf("a barrier switched off still suspends %+v, %v", all, err)
	}
}
