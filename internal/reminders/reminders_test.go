package reminders

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// A Wednesday, so two business days later is Friday.
var wednesday = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

type fixture struct {
	*Reminders
	pool    *pgxpool.Pool
	notices *notify.Service
	now     time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for _, step := range []func(context.Context, *pgxpool.Pool) error{store.Prepare, roles.Sync, groups.Sync} {
		if err := step(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	f := &fixture{pool: pool, notices: notify.New(pool), now: wednesday}
	f.Reminders = New(pool, f.notices, roles.New(pool))
	f.Now = func() time.Time { return f.now }
	return f
}

func (f *fixture) sql(t *testing.T, query string, args ...any) string {
	t.Helper()
	var id string
	if err := f.pool.QueryRow(context.Background(), query+" RETURNING id::text", args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return id
}

func (f *fixture) person(t *testing.T, name, role string) string {
	t.Helper()
	id := f.sql(t, "INSERT INTO users (display_name) VALUES ($1)", name)
	f.exec(t, "INSERT INTO identities (provider, subject, user_id, login) VALUES ('microsoft', $1, $2, $1)", "oid-"+name, id)
	if role != "" {
		f.sql(t, `INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'user', $2 FROM roles WHERE name = $1`, role, id)
	}
	return id
}

func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// kinds lists the kinds of a person's notices, newest first.
func (f *fixture) kinds(t *testing.T, user string) []string {
	t.Helper()
	got, err := f.notices.List(context.Background(), user, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range got {
		out = append(out, n.Kind)
	}
	return out
}

func (f *fixture) pass(t *testing.T) {
	t.Helper()
	if err := f.Once(context.Background()); err != nil {
		t.Fatalf("Once: %v", err)
	}
}

func TestAnEndingRoleIsAnnouncedAWeekAndADayBefore(t *testing.T) {
	f := newFixture(t)
	giver := f.person(t, "Carol", "admin")
	ann := f.person(t, "Ann", "")
	f.sql(t, `INSERT INTO role_assignments (role_id, principal_type, principal_id, created_by, expires_at)
		SELECT id, 'user', $1, $2, $3 FROM roles WHERE name = 'helpdesk'`, ann, giver, wednesday.Add(5*24*time.Hour))
	f.sql(t, `INSERT INTO role_assignments (role_id, principal_type, principal_id, created_by, expires_at)
		SELECT id, 'entra_group', 'g-1', $1, $2 FROM roles WHERE name = 'viewer'`, giver, wednesday.Add(30*24*time.Hour))

	f.pass(t)
	f.pass(t) // a second pass sends nothing new
	if got := f.kinds(t, ann); len(got) != 1 || got[0] != notify.RoleExpiring {
		t.Fatalf("Ann after the first passes = %v", got)
	}
	if got := f.kinds(t, giver); len(got) != 1 {
		t.Fatalf("the giver = %v, want one notice", got)
	}
	f.now = wednesday.Add(4*24*time.Hour + 12*time.Hour) // half a day left
	f.pass(t)
	f.pass(t)
	if got := f.kinds(t, ann); len(got) != 2 {
		t.Errorf("Ann on the last day = %v, want two notices", got)
	}
	// The group's assignment, 30 days out, has said nothing yet.
	if got := f.kinds(t, giver); len(got) != 2 {
		t.Errorf("the giver = %v, want two notices", got)
	}
}

func TestATemporaryGrantIsAnnouncedADayBefore(t *testing.T) {
	f := newFixture(t)
	ann := f.person(t, "Ann", "")
	request := f.sql(t, `INSERT INTO access_requests (user_id, field, value, justification, days, status, decided_at)
		VALUES ($1, 'features.docker', 'true', 'Builds', 2, 'approved', now())`, ann)
	f.sql(t, `INSERT INTO grants (user_id, request_id, field, value, expires_at, created_at) VALUES ($1, $2, 'features.docker', 'true', $3, $4)`,
		ann, request, wednesday.Add(36*time.Hour), wednesday.Add(-12*time.Hour))
	f.pass(t)
	if got := f.kinds(t, ann); len(got) != 0 {
		t.Fatalf("36 hours before = %v, want nothing", got)
	}
	f.now = wednesday.Add(13 * time.Hour)
	f.pass(t)
	f.pass(t)
	if got := f.kinds(t, ann); len(got) != 1 || got[0] != notify.GrantExpiring {
		t.Errorf("a day before = %v", got)
	}
}

func TestARequestOwnersLeftReachesHelpdeskAfterTwoBusinessDays(t *testing.T) {
	f := newFixture(t)
	jane := f.person(t, "Jane", "helpdesk")
	owner := f.person(t, "Olga", "")
	bob := f.person(t, "Bob", "")
	team := f.sql(t, `INSERT INTO groups (name) VALUES ('Team')`)
	f.exec(t, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, team, owner)
	f.exec(t, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, team, bob)
	f.sql(t, `INSERT INTO access_requests (user_id, field, value, justification, days, created_at) VALUES ($1, 'features.docker', 'true', 'Builds', 2, $2)`, bob, wednesday)
	f.pass(t)
	if got := f.kinds(t, jane); len(got) != 0 {
		t.Fatalf("on the day = %v, want nothing", got)
	}
	f.now = wednesday.Add(2*24*time.Hour + time.Minute) // Friday
	f.pass(t)
	f.pass(t)
	if got := f.kinds(t, jane); len(got) != 1 || got[0] != notify.AccessRequestPending {
		t.Errorf("after two business days = %v", got)
	}
}
