package pending

import (
	"context"
	"testing"
	"time"
)

func TestOpenInvitationsAreLookedUpAgainFlaggedAndExpired(t *testing.T) {
	s, pool := pendingDB(t)
	ctx := context.Background()
	var carol string
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Carol') RETURNING id`).Scan(&carol); err != nil {
		t.Fatal(err)
	}
	sara, err := s.Create(ctx, carol, Draft{Email: "sara@firm.example"})
	if err != nil {
		t.Fatal(err)
	}
	old, err := s.Create(ctx, carol, Draft{Email: "old@firm.example"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Record(ctx, sara.ID, Found{}, LookupNotFound); err != nil {
		t.Fatal(err)
	}
	// The account appears; a lookup earlier today waits for tomorrow.
	if n, err := s.RetryLookups(ctx, fakeDirectory{}, nil); err != nil || n != 1 {
		t.Fatalf("retried %d, %v; want only the never-looked-up record", n, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE pending_users SET last_lookup_at = now() - interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	if n, err := s.RetryLookups(ctx, fakeDirectory{}, nil); err != nil || n != 2 {
		t.Fatalf("retried %d, %v", n, err)
	}
	if got, _ := s.Get(ctx, sara.ID); got.OID != "oid-sara" || got.LookupResult != LookupFound {
		t.Fatalf("sara after retry: %+v", got)
	}

	// 64 days: flagged; 91 days: expired at the default 90.
	if _, err := pool.Exec(ctx, `UPDATE pending_users SET created_at = now() - interval '64 days' WHERE id = $1`, sara.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE pending_users SET created_at = now() - interval '91 days' WHERE id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, sara.ID); !got.Flagged(time.Now()) {
		t.Error("an invitation open 64 days is not flagged")
	}
	if err := s.Expire(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, old.ID); got.Status != Expired || got.Flagged(time.Now()) {
		t.Errorf("old: %+v", got)
	}
	if got, _ := s.Get(ctx, sara.ID); got.Status != Pending {
		t.Errorf("sara expired early: %s", got.Status)
	}
}

func TestAPersonWhoseInvitedAccessEndedIsSuspendedOnlyWithNothingElse(t *testing.T) {
	s, pool := pendingDB(t)
	ctx := context.Background()
	var group string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Analysts') RETURNING id`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	claimed := func(name string) (user, id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ($1) RETURNING id`, name).Scan(&user); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `INSERT INTO pending_users (email_normalised, status, claimed_user_id, claimed_at, applied_at, expires_at)
			VALUES ($1, 'claimed', $2, now() - interval '30 days', now() - interval '30 days', now() - interval '1 hour') RETURNING id`,
			name+"@firm.example", user).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return user, id
	}
	lapsed, _ := claimed("lapsed")
	kept, _ := claimed("kept")
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, group, kept); err != nil {
		t.Fatal(err)
	}
	statusOf := func(user string) string {
		t.Helper()
		var status string
		if err := pool.QueryRow(ctx, `SELECT status FROM users WHERE id = $1`, user).Scan(&status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	if err := s.Expire(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if got := statusOf(lapsed); got != "suspended" {
		t.Fatalf("lapsed is %s", got)
	}
	// Once only: an admin who lifts the suspension is not overruled.
	if _, err := pool.Exec(ctx, `UPDATE users SET status = 'active', suspended_reason = NULL, suspended_at = NULL WHERE id = $1`, lapsed); err != nil {
		t.Fatal(err)
	}
	if err := s.Expire(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var lapsedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT lapsed_at FROM pending_users WHERE claimed_user_id = $1`, lapsed).Scan(&lapsedAt); err != nil || lapsedAt == nil {
		t.Fatalf("lapsed_at %v, %v", lapsedAt, err)
	}
	if got := statusOf(kept); got != "active" {
		t.Errorf("someone still in a group is %s", got)
	}
	if got := statusOf(lapsed); got != "active" {
		t.Errorf("a lifted suspension came back: %s", got)
	}
}
