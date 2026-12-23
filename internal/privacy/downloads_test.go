package privacy

import (
	"context"
	"strings"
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

// The tickets of requests keep the same retention once closed, wait out a
// legal hold on the requester's igloos, and go with a request that is gone.
// The person's export has them (spec §13.5, §21.1).
func TestTicketsArePurgedAndExported(t *testing.T) {
	pool, log := privacyDB(t)
	ctx := context.Background()
	ana := row(t, pool, `INSERT INTO users (display_name) VALUES ('Ana') RETURNING id::text`)
	bob := row(t, pool, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	row(t, pool, `INSERT INTO igloos (owner_id, name, legal_hold) VALUES ($1, 'held', true) RETURNING id::text`, bob)
	row(t, pool, `INSERT INTO ticket_integrations (id, name, provider, base_url, auth, secret_ref, enabled) VALUES ('snow', 'ServiceNow', 'servicenow', 'https://firm.example', 'basic', 's', true) RETURNING id`)
	ticket := func(who, number, age string, done bool) string {
		id := row(t, pool, `INSERT INTO access_requests (user_id, field, value, justification, days) VALUES ($1, 'igloos.' || $2, '8', 'Why', 5) RETURNING id::text`, who, number)
		return row(t, pool, `INSERT INTO ticket_links (object_type, object_id, connection_id, provider, ticket_id, number, created_at, done_at, decider_id)
			VALUES ('access_request', $1, 'snow', 'servicenow', $2, $2, now() - $3::interval, CASE WHEN $4 THEN now() END, $5) RETURNING id::text`, id, number, age, done, bob)
	}
	ticket(ana, "OLD", "8 years", true)
	kept := []string{ticket(ana, "OPEN", "8 years", false), ticket(ana, "NEW", "1 day", true), ticket(bob, "HELD", "8 years", true)}
	gone := ticket(ana, "GONE", "1 day", true)
	if _, err := pool.Exec(ctx, `DELETE FROM access_requests WHERE id = (SELECT object_id FROM ticket_links WHERE id = $1)`, gone); err != nil {
		t.Fatal(err)
	}
	svc := New(pool, log, defaults{})
	r, err := svc.Run(ctx)
	if err != nil || r.Counts[Downloads] != 2 {
		t.Fatalf("report = %+v, %v, want 2 tickets purged", r, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM ticket_links WHERE id = ANY($1::uuid[])`, kept); n != 3 {
		t.Errorf("%d of the 3 tickets to keep are left", n)
	}
	x, err := svc.Collect(ctx, ana, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(x.Sections["tickets"]); !strings.Contains(got, `"NEW"`) || !strings.Contains(got, `"OPEN"`) || strings.Contains(got, "HELD") {
		t.Errorf("Ana's export has the tickets %s", got)
	}
}

// Problem reports nobody sent go within a day, diagnostics as early as logs do,
// and closed reports with the other requests. A legal hold keeps them, and the
// person's export has them (spec §13.5, §21.1).
func TestProblemReportsArePurgedAndExported(t *testing.T) {
	pool, log := privacyDB(t)
	ana := row(t, pool, `INSERT INTO users (display_name) VALUES ('Ana') RETURNING id::text`)
	bob := row(t, pool, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	row(t, pool, `INSERT INTO igloos (owner_id, name, legal_hold) VALUES ($1, 'held', true) RETURNING id::text`, bob)
	report := func(who, words, status, age string) string {
		return row(t, pool, `INSERT INTO problem_reports (user_id, igloo_name, diagnostics, description, status, created_at, sent_at, closed_at)
			VALUES ($1, 'quant', 'log lines', $2, $3, now() - $4::interval, CASE WHEN $3 <> 'draft' THEN now() - $4::interval END, CASE WHEN $3 = 'closed' THEN now() - $4::interval END) RETURNING id::text`, who, words, status, age)
	}
	left := func(id string) string {
		return row(t, pool, `SELECT coalesce((SELECT description || ': ' || diagnostics FROM problem_reports WHERE id = $1), 'gone')`, id)
	}
	for _, tt := range [][5]string{
		{ana, "old draft", "draft", "25 hours", "gone"},
		{ana, "new draft", "draft", "1 hour", "new draft: log lines"},
		{ana, "new", "open", "1 day", "new: log lines"},
		{ana, "waiting", "open", "1 year", "waiting: "},
		{ana, "closed", "closed", "1 year", "closed: "},
		{ana, "ancient", "closed", "8 years", "gone"},
		{bob, "held", "closed", "8 years", "held: log lines"},
	} {
		id := report(tt[0], tt[1], tt[2], tt[3])
		if _, err := New(pool, log, defaults{}).Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := left(id); got != tt[4] {
			t.Errorf("%s after %s is %q, want %q", tt[1], tt[3], got, tt[4])
		}
	}
	x, err := New(pool, log, defaults{}).Collect(t.Context(), ana, true)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(x.Sections["problem_reports"]); !strings.Contains(got, `"waiting"`) || !strings.Contains(got, `"log lines"`) || strings.Contains(got, "held") {
		t.Errorf("Ana's export has the reports %s", got)
	}
}
