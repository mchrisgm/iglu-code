package barriers

import (
	"context"
	"errors"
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
	var asked []string
	for range 2 {
		c, err := f.s.Request(f.t.Context(), f.ids["Bob"], f.ids["Pete"], "a joint review", 7)
		if err != nil {
			t.Fatalf("after %v: %v", asked, err)
		}
		if _, err := f.s.Decide(t.Context(), c.ID, f.ids["Cora"], true, ""); err != nil {
			t.Fatal(err)
		}
		asked = append(asked, c.Barrier)
	}
	f.expect("Bob", "Pete", "")
	_, err := f.s.Request(f.t.Context(), f.ids["Bob"], f.ids["Pete"], "a joint review", 7)
	if p, ok := errors.AsType[*Problem](err); !ok || p.Code != "duplicate" {
		t.Fatalf("with both crossed = %v", err)
	}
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
