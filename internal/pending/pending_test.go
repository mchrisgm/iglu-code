package pending

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func pendingDB(t *testing.T) (*Service, *pgxpool.Pool) {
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

func problem(t *testing.T, err error, code, field string) {
	t.Helper()
	var p *Problem
	if !errors.As(err, &p) || p.Code != code || p.Field != field {
		t.Errorf("got %v, want %s on %q", err, code, field)
	}
}

// fakeDirectory knows one member account.
type fakeDirectory struct{ fail bool }

func (d fakeDirectory) Find(_ context.Context, _, email string) (Found, bool, error) {
	if d.fail {
		return Found{}, false, errors.New("down")
	}
	if email == "jane@firm.example" {
		return Found{OID: "oid-jane", Name: "Jane Doe", Department: "Risk"}, true, nil
	}
	if email == "sara@firm.example" {
		return Found{OID: "oid-sara", Name: "Sara"}, true, nil
	}
	return Found{}, false, nil
}

func TestPendingPeopleAreKeptCheckedAndLookedUp(t *testing.T) {
	s, pool := pendingDB(t)
	ctx := context.Background()
	var carol, analysts, admin string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Carol') RETURNING id`).Scan(&carol); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Analysts') RETURNING id`).Scan(&analysts); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO roles (name) VALUES ('helpdesk') RETURNING id`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	start := time.Now().AddDate(0, 0, 10)
	end := start.AddDate(0, 3, 0)
	d := Draft{Email: " Jane@Firm.example ", Persona: "analyst", WelcomeNote: "Welcome!", ActiveFrom: &start, ExpiresAt: &end,
		Groups: []Membership{{GroupID: analysts}}, Roles: []Role{{RoleID: admin, Scope: []byte(`{"type":"global"}`)}}}
	jane, err := s.Create(ctx, carol, d)
	if err != nil {
		t.Fatal(err)
	}
	if jane.Email != "jane@firm.example" || jane.Status != Pending || jane.InvitedByName != "Carol" || len(jane.Groups) != 1 || jane.Groups[0].GroupName != "Analysts" ||
		len(jane.Roles) != 1 || jane.Roles[0].RoleName != "helpdesk" || jane.ActiveFrom.Hour() != 0 {
		t.Fatalf("created %+v", jane)
	}
	_, err = s.Create(ctx, carol, Draft{Email: "jane@firm.example"})
	problem(t, err, "taken", "email")
	for field, bad := range map[string]Draft{
		"email":        {Email: "Jane Doe <jane@firm.example>"},
		"github_login": {Email: "x@firm.example", GitHubLogin: "-bad-"},
		"persona":      {Email: "x@firm.example", Persona: "boss"},
		"expires_at":   {Email: "x@firm.example", ActiveFrom: &end, ExpiresAt: &start},
		"groups":       {Email: "x@firm.example", Groups: []Membership{{GroupID: analysts}, {GroupID: analysts}}},
	} {
		_, err := s.Create(ctx, carol, bad)
		problem(t, err, "invalid", field)
	}
	_, err = s.Create(ctx, carol, Draft{Email: "x@firm.example", Groups: []Membership{{GroupID: "00000000-0000-0000-0000-000000000009"}}})
	problem(t, err, "invalid", "groups")

	f, result, err := s.Look(ctx, fakeDirectory{}, jane.ID, carol, jane.Email)
	if err != nil || result != LookupFound || f.OID != "oid-jane" {
		t.Fatalf("look %+v %s %v", f, result, err)
	}
	if err := s.Record(ctx, jane.ID, f, result); err != nil {
		t.Fatal(err)
	}
	if _, result, _ := s.Look(ctx, fakeDirectory{fail: true}, "", carol, "x@firm.example"); result != LookupFailed {
		t.Errorf("a failing directory = %s", result)
	}
	if _, result, _ := s.Look(ctx, fakeDirectory{}, "", carol, "new@firm.example"); result != LookupNotFound {
		t.Errorf("nobody = %s", result)
	}
	// Sara already signs in with Microsoft: nothing to set up.
	if _, err := pool.Exec(ctx, `WITH u AS (INSERT INTO users (display_name) VALUES ('Sara') RETURNING id)
		INSERT INTO identities (provider, subject, user_id, login) SELECT 'microsoft', 'oid-sara', id, 'sara@firm.example' FROM u`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Look(ctx, fakeDirectory{}, "", carol, "sara@firm.example"); !errors.Is(err, ErrSignedIn) {
		t.Errorf("an Iglu user = %v", err)
	}

	jane, _ = s.Get(ctx, jane.ID)
	if jane.OID != "oid-jane" || jane.DisplayName != "Jane Doe" || jane.Department != "Risk" || jane.LookupResult != LookupFound {
		t.Errorf("after lookup %+v", jane)
	}
	other, err := s.Create(ctx, carol, Draft{Email: "j.doe@firm.example"})
	if err != nil {
		t.Fatal(err)
	}
	problem(t, s.Record(ctx, other.ID, f, LookupFound), "taken", "email")
	if _, _, err := s.Look(ctx, fakeDirectory{}, other.ID, carol, "jane@firm.example"); !errors.Is(err, ErrTaken) {
		t.Errorf("an account another invitation holds = %v", err)
	}
	if _, _, err := s.Look(ctx, fakeDirectory{}, jane.ID, carol, "jane@firm.example"); err != nil {
		t.Errorf("looking up again = %v", err)
	}

	changed, err := s.Change(ctx, jane.ID, jane.Version, Draft{Email: "ignored@firm.example", GitHubLogin: "Jane-Doe"})
	if err != nil || changed.Email != "jane@firm.example" || changed.GitHubLogin != "jane-doe" || len(changed.Groups) != 0 || changed.Persona != "" {
		t.Fatalf("changed %+v %v", changed, err)
	}
	if _, err := s.Change(ctx, jane.ID, jane.Version, Draft{}); !errors.Is(err, ErrStale) {
		t.Errorf("a stale change = %v", err)
	}
	if err := s.Revoke(ctx, jane.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Revoke(ctx, jane.ID); !errors.Is(err, ErrStale) {
		t.Errorf("revoked twice = %v", err)
	}
	// A revoked record frees its email.
	if _, err := s.Create(ctx, carol, Draft{Email: "jane@firm.example"}); err != nil {
		t.Errorf("invite again: %v", err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 3 || list[2].Status != Revoked {
		t.Errorf("list %+v %v", list, err)
	}
}
