package accessrequests

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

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
	s := New(pool)
	s.MaxDays = func() int { return 30 }
	return s, pool
}

func sql(t *testing.T, pool *pgxpool.Pool, q string, args ...any) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), q+` RETURNING id::text`, args...).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func exec(t *testing.T, pool *pgxpool.Pool, q string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), q, args...); err != nil {
		t.Fatal(err)
	}
}

func person(t *testing.T, pool *pgxpool.Pool, name string) string {
	return sql(t, pool, `INSERT INTO users (display_name) VALUES ($1)`, name)
}

func code(t *testing.T, err error) string {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) {
		t.Fatalf("err = %v, want a Problem", err)
	}
	return p.Code
}

func draft(field, value string, days int) Draft {
	return Draft{Field: field, Value: json.RawMessage(value), Justification: "Running a backtest this week", Days: days}
}

// owner decides as a group owner in a Microsoft session; helpdesk holds
// access_requests.decide (or not) and owns nothing.
func owner(id string) Decider { return Decider{UserID: id, Owner: true, Holds: never} }
func helpdesk(id string, holds bool) Decider {
	return Decider{UserID: id, Holds: func(context.Context, string) (bool, error) { return holds, nil }}
}
func never(context.Context, string) (bool, error) { return false, nil }

func TestARequestIsCheckedBeforeItIsStored(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	anna := person(t, pool, "Anna")
	for _, c := range []struct {
		name  string
		d     Draft
		want  string
		field string
	}{
		{"unknown field", draft("igloos.nope", `2`, 3), "invalid_field", "field"},
		{"not a policy field a person can be given", draft("system.auto_migrate", `true`, 3), "invalid_field", "field"},
		{"a preference", draft("defaults.dialog", `{}`, 3), "invalid_field", "field"},
		{"a value the field refuses", draft("igloos.max_running_igloos", `"lots"`, 3), "invalid_field", "value"},
		{"no justification", Draft{Field: "igloos.max_running_igloos", Value: json.RawMessage(`2`), Justification: "  ", Days: 3}, "invalid", "justification"},
		{"too long a justification", Draft{Field: "igloos.max_running_igloos", Value: json.RawMessage(`2`), Justification: strings.Repeat("a", 1001), Days: 3}, "invalid", "justification"},
		{"no days", draft("igloos.max_running_igloos", `2`, 0), "invalid", "days"},
		{"more days than the setting allows", draft("igloos.max_running_igloos", `2`, 31), "invalid", "days"},
	} {
		_, err := s.Create(ctx, anna, c.d)
		var p *Problem
		if !errors.As(err, &p) || p.Code != c.want || p.Field != c.field {
			t.Errorf("%s: err = %v, want %s on %s", c.name, err, c.want, c.field)
		}
	}
	r, err := s.Create(ctx, anna, draft("igloos.max_running_igloos", `2`, 30))
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "pending" || r.Field != "igloos.max_running_igloos" || string(r.Value) != "2" || r.Days != 30 {
		t.Errorf("created = %+v", r)
	}
	if _, err := s.Create(ctx, anna, draft("igloos.max_running_igloos", `3`, 5)); code(t, err) != "duplicate" {
		t.Errorf("a second open request for the same field: %v", err)
	}
	if _, err := s.Create(ctx, "not-a-uuid", draft("igloos.max_running_igloos", `3`, 5)); err == nil {
		t.Error("a request from no one was stored")
	}
}

func TestAPersonListsAndWithdrawsTheirRequests(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	anna, ben := person(t, pool, "Anna"), person(t, pool, "Ben")
	r, err := s.Create(ctx, anna, draft("igloos.max_running_igloos", `2`, 3))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Withdraw(ctx, ben, r.ID); code(t, err) != "not_found" {
		t.Errorf("someone else withdrew it: %v", err)
	}
	if err := s.Withdraw(ctx, anna, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Withdraw(ctx, anna, r.ID); code(t, err) != "not_found" {
		t.Errorf("withdrawn twice: %v", err)
	}
	mine, err := s.Mine(ctx, anna)
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 1 || mine[0].Status != "withdrawn" || mine[0].DecidedAt == nil {
		t.Errorf("mine = %+v", mine)
	}
	// Withdrawing frees the field for a new request.
	if _, err := s.Create(ctx, anna, draft("igloos.max_running_igloos", `2`, 3)); err != nil {
		t.Errorf("a new request after withdrawing: %v", err)
	}
	if theirs, _ := s.Mine(ctx, ben); len(theirs) != 0 {
		t.Errorf("Ben sees %+v", theirs)
	}
}

func TestOwnersDecideFirstThenHelpdesk(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	anna, olga, hugo := person(t, pool, "Anna"), person(t, pool, "Olga"), person(t, pool, "Hugo")
	devs := sql(t, pool, `INSERT INTO groups (name) VALUES ('Developers')`)
	exec(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, devs, anna)
	exec(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, devs, olga)
	r, err := s.Create(ctx, anna, draft("igloos.max_running_igloos", `2`, 3))
	if err != nil {
		t.Fatal(err)
	}
	queue := func(d Decider) []Pending {
		t.Helper()
		got, err := s.Pending(ctx, d)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := queue(owner(olga)); len(got) != 1 || got[0].ID != r.ID || got[0].User != "Anna" || got[0].Escalated {
		t.Errorf("Olga's queue = %+v", got)
	}
	if got := queue(helpdesk(hugo, true)); len(got) != 0 {
		t.Errorf("helpdesk sees it before two business days: %+v", got)
	}
	if got := queue(owner(anna)); len(got) != 0 {
		t.Errorf("Anna sees her own request: %+v", got)
	}
	// Owning counts only in a Microsoft session.
	if got := queue(Decider{UserID: olga, Holds: never}); len(got) != 0 {
		t.Errorf("ownership counted outside Microsoft: %+v", got)
	}
	if _, err := s.Decide(ctx, r.ID, Decider{UserID: olga, Holds: never}, true, ""); code(t, err) != "forbidden" {
		t.Errorf("decided without ownership: %v", err)
	}
	if _, err := s.Decide(ctx, r.ID, helpdesk(hugo, true), true, ""); code(t, err) != "not_routed" {
		t.Errorf("helpdesk decided before two business days: %v", err)
	}
	if _, err := s.Decide(ctx, r.ID, owner(anna), true, ""); code(t, err) != "own_request" {
		t.Errorf("Anna decided her own request: %v", err)
	}
	// An owner across an information barrier never gets the request (§5.9).
	walled := owner(olga)
	walled.Across = func(context.Context, string) (bool, error) { return true, nil }
	if got := queue(walled); len(got) != 0 {
		t.Errorf("routed across a barrier: %+v", got)
	}
	if _, err := s.Decide(ctx, r.ID, walled, true, ""); err == nil || !strings.Contains(err.Error(), "barrier") {
		t.Errorf("decided across a barrier: %v", err)
	}
	got, err := s.Decide(ctx, r.ID, owner(olga), true, "For the backtest")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "approved" || got.DecidedBy != "Olga" || got.Note != "For the backtest" || got.GrantExpiresAt == nil {
		t.Fatalf("decided = %+v", got)
	}
	if left := time.Until(*got.GrantExpiresAt); left < 71*time.Hour || left > 73*time.Hour {
		t.Errorf("grant ends in %v, want three days", left)
	}
	if _, err := s.Decide(ctx, r.ID, owner(olga), false, ""); code(t, err) != "decided" {
		t.Errorf("decided twice: %v", err)
	}
	if _, err := s.Decide(ctx, "00000000-0000-0000-0000-000000000000", owner(olga), true, ""); code(t, err) != "not_found" {
		t.Errorf("a missing request: %v", err)
	}
}

func TestHelpdeskDecidesWhatOwnersLeaveOrNoOwnerCan(t *testing.T) {
	s, pool := newService(t)
	ctx := context.Background()
	anna, ben, olga, hugo := person(t, pool, "Anna"), person(t, pool, "Ben"), person(t, pool, "Olga"), person(t, pool, "Hugo")
	devs := sql(t, pool, `INSERT INTO groups (name) VALUES ('Developers')`)
	exec(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, devs, anna)
	exec(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, devs, olga)
	// Ben owns his only group himself, so no one else can decide for him.
	solo := sql(t, pool, `INSERT INTO groups (name) VALUES ('Solo')`)
	exec(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, solo, ben)
	exec(t, pool, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, solo, ben)
	waiting, err := s.Create(ctx, anna, draft("igloos.max_running_igloos", `2`, 3))
	if err != nil {
		t.Fatal(err)
	}
	ownerless, err := s.Create(ctx, ben, draft("igloos.max_running_igloos", `2`, 3))
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.Pending(ctx, helpdesk(hugo, true))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != ownerless.ID || !got[0].Escalated {
		t.Errorf("helpdesk queue = %+v, want only Ben's", got)
	}
	if got, _ := s.Pending(ctx, helpdesk(hugo, false)); len(got) != 0 {
		t.Errorf("queue without the permission = %+v", got)
	}
	if _, err := s.Decide(ctx, ownerless.ID, helpdesk(hugo, false), true, ""); code(t, err) != "forbidden" {
		t.Errorf("decided without the permission: %v", err)
	}
	if d, err := s.Decide(ctx, ownerless.ID, helpdesk(hugo, true), false, "Not needed"); err != nil || d.Status != "denied" || d.GrantExpiresAt != nil {
		t.Errorf("deny = %+v, %v", d, err)
	}
	// Three business days later the owners have had their turn.
	s.Now = func() time.Time { return time.Now().AddDate(0, 0, 5) }
	got, _ = s.Pending(ctx, helpdesk(hugo, true))
	if len(got) != 1 || got[0].ID != waiting.ID || !got[0].Escalated {
		t.Errorf("queue later = %+v", got)
	}
	if _, err := s.Decide(ctx, waiting.ID, helpdesk(hugo, true), true, ""); err != nil {
		t.Errorf("helpdesk after two business days: %v", err)
	}
	var grants int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM grants`).Scan(&grants); err != nil || grants != 1 {
		t.Errorf("grants = %d, %v; a denial makes none", grants, err)
	}
}

func TestEscalationCountsBusinessDays(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, time.UTC)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for from, want := range map[string]string{
		"2026-12-14 09:00": "2026-12-16 09:00", // Monday → Wednesday
		"2026-12-18 15:00": "2026-12-22 15:00", // Friday → Tuesday
		"2026-12-19 10:00": "2026-12-23 00:00", // Saturday: counted from Monday
		"2026-12-20 23:00": "2026-12-23 00:00", // Sunday
	} {
		if got := EscalatesAt(at(from)); !got.Equal(at(want)) {
			t.Errorf("EscalatesAt(%s) = %s, want %s", from, got.Format("2006-01-02 15:04 Mon"), want)
		}
	}
}
