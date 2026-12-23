package ops

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newService(t *testing.T) (*Service, *pgxpool.Pool) {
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
	return New(pool), pool
}

func row(t *testing.T, pool *pgxpool.Pool, query string, args ...any) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestFreezeChecks(t *testing.T) {
	now := time.Now()
	past, later := now.Add(-time.Hour), now.Add(time.Hour)
	for _, c := range []struct {
		f     Freeze
		field string
	}{
		{Freeze{Scope: "everything", Message: "x"}, "scope"},
		{Freeze{Scope: ScopeAll, Targets: []string{"a"}, Message: "x"}, "targets"},
		{Freeze{Scope: ScopeGroups, Message: "x"}, "targets"},
		{Freeze{Scope: ScopeAll, Message: "  "}, "message"},
		{Freeze{Scope: ScopeAll, Message: "two\nlines"}, "message"},
		{Freeze{Scope: ScopeAll, Message: "x", ETA: &past}, "eta"},
		{Freeze{Scope: ScopeAll, Message: "x", StartsAt: later.Add(time.Hour), ETA: &later}, "eta"},
		{Freeze{Scope: ScopeTemplates, Targets: []string{"b", "a", "b"}, Message: " Upgrade ", ETA: &later}, ""},
	} {
		if c.f.StartsAt.IsZero() {
			c.f.StartsAt = now
		}
		if field, _ := c.f.Check(now); field != c.field {
			t.Errorf("%+v: field %q, want %q", c.f, field, c.field)
		}
		if c.field == "" && (c.f.Message != "Upgrade" || len(c.f.Targets) != 2) {
			t.Errorf("not trimmed: %+v", c.f)
		}
	}
}

func TestFreezesCoverTheirScopeOnceInForce(t *testing.T) {
	ctx := context.Background()
	s, pool := newService(t)
	anna := row(t, pool, `INSERT INTO users (display_name) VALUES ('Anna') RETURNING id::text`)
	bob := row(t, pool, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	parent := row(t, pool, `INSERT INTO groups (name) VALUES ('Research') RETURNING id::text`)
	team := row(t, pool, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	row(t, pool, `INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2) RETURNING group_id::text`, team, parent)
	row(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2) RETURNING group_id::text`, team, anna)
	var annaID, bobID pgtype.UUID
	_ = annaID.Scan(anna)
	_ = bobID.Scan(bob)
	frozen := func(owner pgtype.UUID, template string) string {
		t.Helper()
		msg, err := s.Frozen(ctx, owner, template)
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}

	if ok, err := s.Known(ctx, ScopeGroups, []string{parent, "not-an-id"}); err != nil || ok {
		t.Errorf("Known with a bad id = %v %v", ok, err)
	}
	if ok, err := s.Known(ctx, ScopeGroups, []string{parent}); err != nil || !ok {
		t.Errorf("Known(parent) = %v %v", ok, err)
	}
	g, err := s.Freeze(ctx, Freeze{Scope: ScopeGroups, Targets: []string{parent}, Message: "Research is paused", StartsAt: time.Now()}, anna)
	if err != nil {
		t.Fatal(err)
	}
	if got := frozen(annaID, "python"); got != "Research is paused" {
		t.Errorf("Anna, in a child group of the frozen one: %q", got)
	}
	if got := frozen(bobID, "python"); got != "" {
		t.Errorf("Bob, in no group: %q", got)
	}

	soon := time.Now().Add(time.Hour)
	if _, err := s.Freeze(ctx, Freeze{Scope: ScopeAll, Message: "Upgrade tonight", StartsAt: soon}, ""); err != nil {
		t.Fatal(err)
	}
	if got := frozen(bobID, "python"); got != "" {
		t.Errorf("a scheduled freeze is not in force yet: %q", got)
	}
	s.Now = func() time.Time { return soon.Add(time.Minute) }
	if got := frozen(bobID, "python"); got != "Upgrade tonight" {
		t.Errorf("once started: %q", got)
	}
	s.Now = time.Now

	if _, err := s.Freeze(ctx, Freeze{Scope: ScopeTemplates, Targets: []string{"r"}, Message: "R image rebuild", StartsAt: time.Now()}, ""); err != nil {
		t.Fatal(err)
	}
	if got := frozen(bobID, "r"); got != "R image rebuild" {
		t.Errorf("Bob's R igloo: %q", got)
	}
	if err := s.Lift(ctx, g.ID, bob); err != nil {
		t.Fatal(err)
	}
	if err := s.Lift(ctx, g.ID, bob); !errors.Is(err, ErrNoFreeze) {
		t.Errorf("lift twice = %v", err)
	}
	if got := frozen(annaID, "python"); got != "" {
		t.Errorf("after the lift: %q", got)
	}
	open, err := s.Freezes(ctx)
	if err != nil || len(open) != 2 {
		t.Fatalf("open freezes = %d %v, want the scheduled and the template one", len(open), err)
	}
}

// A freeze of an official template holds the igloos of the team templates made
// of it too (spec §12.16, §15.1), and a stop reaches them.
func TestAFreezeAndAStopOfATemplateReachItsTeamTemplates(t *testing.T) {
	ctx := context.Background()
	s, pool := newService(t)
	row(t, pool, `INSERT INTO templates (id, version, name, flavour, vmid) VALUES ('base', '1', 'Base', 'base', 9000) RETURNING id`)
	row(t, pool, `INSERT INTO templates (id, version, name, flavour, vmid, scope, based_on_template_id, based_on_version) VALUES ('team-quant-0001', '1', 'quant', 'base', 9001, 'team', 'base', '1') RETURNING id`)
	anna := row(t, pool, `INSERT INTO users (display_name) VALUES ('Anna') RETURNING id::text`)
	var owner pgtype.UUID
	_ = owner.Scan(anna)
	theirs := row(t, pool, `INSERT INTO igloos (owner_id, name, status, vmid, template_id, template_version) VALUES ($1, 'mine', 'running', 21000, 'team-quant-0001', '1') RETURNING id::text`, anna)
	reached, err := s.inScope(ctx, StopDraft{Scope: ScopeTemplates, Targets: []string{"base"}})
	if err != nil || len(reached) != 1 || reached[0].ID.String() != theirs {
		t.Errorf("a stop reaches %+v, %v", reached, err)
	}
	if _, err := s.Freeze(ctx, Freeze{Scope: ScopeTemplates, Targets: []string{"base"}, Message: "Base is held", StartsAt: time.Now().Add(-time.Minute)}, anna); err != nil {
		t.Fatal(err)
	}
	for template, want := range map[string]string{"base": "Base is held", "team-quant-0001": "Base is held", "python-data": ""} {
		if msg, err := s.Frozen(ctx, owner, template); err != nil || msg != want {
			t.Errorf("%s: %q, %v", template, msg, err)
		}
	}
}
