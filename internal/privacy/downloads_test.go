package privacy

import (
	"context"
	"testing"
)

// Download request metadata is purged after privacy.retention_downloads_days
// once its files are gone, and an erased person's requests go with them,
// their staged files first (D-507).
func TestDownloadRequestsArePurgedAndErased(t *testing.T) {
	pool, log := privacyDB(t)
	ctx := context.Background()
	ana := row(t, pool, `INSERT INTO users (display_name) VALUES ('Ana') RETURNING id::text`)
	bob := row(t, pool, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	ask := func(who, age string, staged bool) string {
		return row(t, pool, `INSERT INTO download_requests (igloo_id, igloo_name, requester_id, files, total_bytes, rules, expires_at, staged, created_at)
			VALUES (gen_random_uuid(), 'box', $1, '[]', 0, '{}', now(), $2, now() - $3::interval) RETURNING id::text`, who, staged, age)
	}
	old := ask(bob, "8 years", false)
	oldStaged := ask(bob, "8 years", true) // files still there: the sweep deletes them first
	recent := ask(bob, "1 day", false)
	mine := ask(ana, "1 day", true)
	row(t, pool, `INSERT INTO download_decisions (request_id, approver_id, approve) VALUES ($1, $2, true) RETURNING request_id::text`, recent, ana)

	svc := New(pool, log, defaults{})
	r, err := svc.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r.Counts[Downloads] != 1 || r.Skipped[Downloads] != "" {
		t.Errorf("report = %+v, want 1 download request purged", r)
	}
	if n := count(t, pool, `SELECT count(*) FROM download_requests WHERE id = ANY($1::uuid[])`, []string{old, oldStaged, recent}); n != 2 {
		t.Errorf("%d of Bob's requests left, want the staged and the recent one", n)
	}

	var unstaged []string
	svc.Unstage = func(_ context.Context, id string) error {
		unstaged = append(unstaged, id)
		return nil
	}
	if _, err := svc.Erase(ctx, bob, ana); err != nil {
		t.Fatal(err)
	}
	if len(unstaged) != 1 || unstaged[0] != mine {
		t.Errorf("unstaged %v, want Ana's staged request %s", unstaged, mine)
	}
	if n := count(t, pool, `SELECT count(*) FROM download_requests WHERE requester_id = $1`, ana); n != 0 {
		t.Errorf("Ana still has %d download requests", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM download_decisions WHERE request_id = $1`, recent); n != 0 {
		t.Errorf("Ana's decision on Bob's request is still there")
	}
	if n := count(t, pool, `SELECT count(*) FROM download_requests WHERE id = $1`, recent); n != 1 {
		t.Errorf("Bob's request went with Ana's decision")
	}
}
