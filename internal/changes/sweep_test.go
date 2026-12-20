package changes

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newPool(t *testing.T) *pgxpool.Pool {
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
	return pool
}

func person(t *testing.T, pool *pgxpool.Pool, name string) (id string) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func titles(t *testing.T, pool *pgxpool.Pool, user string) (out []string) {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT title FROM notifications WHERE user_id = $1 ORDER BY created_at, title`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			t.Fatal(err)
		}
		out = append(out, title)
	}
	return out
}

func TestTheSweepExpiresAndAlerts(t *testing.T) {
	pool := newPool(t)
	ctx := t.Context()
	ann, bob := person(t, pool, "Ann"), person(t, pool, "Bob")
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	approvers := 2
	c := New(pool)
	c.Now = func() time.Time { return now }
	c.Approvers = func(context.Context) (int, error) { return approvers, nil }
	w := Sweeper{Changes: c, Notify: notify.New(pool), Holders: func(context.Context, string) ([]string, error) { return []string{bob}, nil }}

	if _, err := c.Mode(ctx); err != nil { // two approvers: bootstrap mode ends
		t.Fatal(err)
	}
	pending, err := c.Create(ctx, Draft{AuthorID: ann, AuthorProvider: "microsoft", Kind: "policy", Operation: "CreatePolicy",
		Method: "POST", Path: "/api/admin/policies", Reason: "r", Mode: FourEyes})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Create(ctx, Draft{AuthorID: ann, AuthorProvider: "microsoft", Kind: "policy", Operation: "CreatePolicy",
		Method: "POST", Path: "/api/admin/policies", Reason: "outage", Mode: Emergency}); err != nil {
		t.Fatal(err)
	}
	if err := w.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if got := titles(t, pool, bob); len(got) != 0 {
		t.Fatalf("alerts before anything is due: %q", got)
	}

	// Eight days on: the request expired, the emergency is a day overdue,
	// and only one person can approve.
	now = now.AddDate(0, 0, 8)
	approvers = 1
	for range 2 { // the second pass the same day sends nothing new
		if err := w.Once(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if r, err := c.Get(ctx, pending.ID); err != nil || r.Status != Expired {
		t.Errorf("pending request = %q (%v), want expired", r.Status, err)
	}
	if got := titles(t, pool, ann); len(got) != 1 || got[0] != "Your change request expired" {
		t.Errorf("author's notices = %q", got)
	}
	if got := titles(t, pool, bob); len(got) != 2 {
		t.Errorf("alerts = %q, want the emergency and too few approvers, once each", got)
	}
	now = now.AddDate(0, 0, 1)
	if err := w.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if got := titles(t, pool, bob); len(got) != 4 {
		t.Errorf("alerts the next day = %q, want them again", got)
	}
}
