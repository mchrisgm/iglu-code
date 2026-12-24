package privacy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// defaults reads settings at their registry defaults, so a key the
// registry lacks fails the test.
type defaults map[string]any

func (d defaults) Decode(key string, into any) error {
	v, ok := d[key]
	if !ok {
		def, found := registry.Lookup(key)
		if !found {
			return fmt.Errorf("no setting %s", key)
		}
		v = def.Default
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

func privacyDB(t *testing.T) (*pgxpool.Pool, *audit.Log) {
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
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return pool, audit.New(pool, keys)
}

func row(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func TestThePurgeDeletesExpiredDataSkipsLegalHoldAndReports(t *testing.T) {
	pool, log := privacyDB(t)
	ctx := context.Background()
	user := func(name, status, age string) string {
		return row(t, pool, `INSERT INTO users (display_name, status, suspended_reason, suspended_at, created_at, last_login_at)
			VALUES ($1, $2, CASE WHEN $2 = 'suspended' THEN 'manual' END, CASE WHEN $2 = 'suspended' THEN now() - $3::interval END,
			        now() - $3::interval, now() - $3::interval) RETURNING id::text`, name, status, age)
	}
	oldViewer := user("Old viewer", "active", "400 days")
	newViewer := user("New viewer", "active", "10 days")
	member := user("Old member", "active", "400 days")
	gone := user("Long suspended", "suspended", "100 days")
	watched := user("Suspended under an open alert", "suspended", "100 days")
	recent := user("Just suspended", "suspended", "10 days")
	held := user("Held", "active", "400 days")
	record(t, pool, oldViewer, "viewer", true) // whom the provider still has
	record(t, pool, gone, "gone", false)
	record(t, pool, member, "member", false)
	// The account that was merged into the member, whom the audit log still names.
	merged := row(t, pool, `INSERT INTO users (display_name, status, suspended_reason, suspended_at, merged_into)
		VALUES ('Old member, before', 'suspended', 'merged', now() - interval '100 days', $1) RETURNING id::text`, member)
	group := row(t, pool, `INSERT INTO groups (name) VALUES ('Quants') RETURNING id::text`)
	row(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2) RETURNING user_id::text`, group, member)
	heldIgloo := row(t, pool, `INSERT INTO igloos (owner_id, name, status, legal_hold) VALUES ($1, 'kept', 'stopped', true) RETURNING id::text`, held)

	for _, u := range []string{newViewer, held} {
		row(t, pool, `INSERT INTO notifications (user_id, kind, title, created_at) VALUES ($1, 'x.y', 'old', now() - interval '400 days') RETURNING id::text`, u)
		row(t, pool, `INSERT INTO notifications (user_id, kind, title) VALUES ($1, 'x.y', 'new') RETURNING id::text`, u)
	}
	row(t, pool, `INSERT INTO platform_logs (ts, level, line) VALUES (now() - interval '8 days', 'INFO', '{}'), (now(), 'INFO', '{}') RETURNING id::text`)
	row(t, pool, `INSERT INTO egress_usage (igloo_id, user_id, host, minute) VALUES
		(gen_random_uuid(), $1, 'old.example', now() - interval '26 months'),
		($2, $3, 'held.example', now() - interval '26 months'),
		(gen_random_uuid(), $1, 'new.example', now()) RETURNING host`, newViewer, heldIgloo, held)
	row(t, pool, `INSERT INTO command_events (id, igloo_id, igloo_name, user_id, at, received_at, tty, cwd, exit_code, command) VALUES
		(gen_random_uuid(), gen_random_uuid(), 'quant', $1, now(), now() - interval '200 days', '', '', 0, 'old'),
		(gen_random_uuid(), $2, 'kept', $3, now(), now() - interval '200 days', '', '', 0, 'held'),
		(gen_random_uuid(), gen_random_uuid(), 'quant', $1, now(), now(), '', '', 0, 'new') RETURNING command`, newViewer, heldIgloo, held)
	row(t, pool, `INSERT INTO desktop_sessions (id, igloo_id, igloo_name, owner_id, user_id, started_at, ended_at, file) VALUES
		(gen_random_uuid(), gen_random_uuid(), 'win', $1, $1, now() - interval '200 days', now() - interval '199 days', '/r/old'),
		(gen_random_uuid(), $2, 'kept', $3, $1, now() - interval '200 days', now() - interval '199 days', '/r/held'),
		(gen_random_uuid(), gen_random_uuid(), 'win', $1, $1, now(), now(), '/r/new') RETURNING file`, newViewer, heldIgloo, held)
	row(t, pool, `INSERT INTO alerts (rule_id, rule_name, severity, user_id, igloo_id, subject_key, subject_json, evidence_json, evidence_at, status, status_at, first_at, last_at)
		SELECT x.rule, x.rule, 'low', x.person, x.igloo, '', '{}', '{}', x.at, x.status, x.at, x.at, x.at FROM (VALUES
			('old', $1::uuid, NULL::uuid, 'resolved', now() - interval '370 days'), ('old open', $1, NULL, 'open', now() - interval '370 days'),
			('held', $2, $3::uuid, 'resolved', now() - interval '370 days'), ('new', $1, NULL, 'false_positive', now())) AS x(rule, person, igloo, status, at) RETURNING id::text`, newViewer, held, heldIgloo)
	row(t, pool, `INSERT INTO alerts (rule_id, rule_name, severity, user_id, subject_key, subject_json, evidence_json, evidence_at, status_at, first_at, last_at)
		VALUES ('watched', 'watched', 'high', $1, '', '{}', '{}', now(), now(), now(), now()) RETURNING id::text`, watched)
	// Per-minute counts past 90 days become hourly ones that name only AI services.
	noon := "date_trunc('day', now()) - interval '100 days' + interval '12 hours'"
	row(t, pool, `INSERT INTO egress_usage (igloo_id, user_id, host, minute, connections, bytes_up, bytes_down) VALUES
		($1, $1, 'a.example', `+noon+`, 1, 10, 100),
		($1, $1, 'b.example', `+noon+` + interval '59 minutes', 2, 20, 200),
		($1, $1, 'api.ai.example', `+noon+` + interval '5 minutes', 4, 40, 400) RETURNING host`, newViewer)
	row(t, pool, `INSERT INTO egress_decisions (igloo_id, user_id, host, port, reason, minute, count) VALUES
		($1, $1, 'a.example', 443, '', now() - interval '100 days', 1), ($1, $1, 'a.example', 443, '', now(), 1) RETURNING host`, newViewer)

	const metered = `INSERT INTO usage_hourly (igloo_id, hour, user_id, cost_centre, igloo_name, template_id, cpu_core_hours_alloc, cpu_core_hours_used, mem_gb_hours_alloc,
		mem_gb_hours_used, disk_gb_hours_rootfs, disk_gb_hours_snapshots, disk_gb_hours_archive, disk_gb_hours_backup, disk_gb_hours_published, egress_gb, data_gb, ai_gb,
		site_requests, site_gb, job_hours, windows_vm_hours)
		SELECT $1, date_trunc('hour', now() - make_interval(months => m)), $2, '100', 'risk', '', 2, 1, 4, 1, 20, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0 FROM unnest(ARRAY[1, 26]) m RETURNING cost_centre`
	row(t, pool, metered, newViewer, newViewer)
	row(t, pool, metered, heldIgloo, held)

	p := New(pool, log, defaults{})
	p.AIHosts = func(context.Context) ([]string, []string, error) {
		return []string{"ai.example"}, []string{".ai.example"}, nil
	}
	r, err := p.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{InactiveViewers: 1, SuspendedUsers: 1, Notifications: 1, PlatformLogs: 1, Usage: 2, EdgeLogs: 5, CommandEvents: 1, SessionRecordings: 1, Alerts: 1}
	for k, n := range want {
		if r.Counts[k] != n {
			t.Errorf("%s: %d, want %d (report %+v)", k, r.Counts[k], n, r)
		}
	}
	if r.Skipped[AuditLog] == "" || len(r.Skipped) != 1 {
		t.Errorf("skipped = %v", r.Skipped)
	}
	for id, kept := range map[string]bool{oldViewer: false, gone: false, watched: true, newViewer: true, member: true, merged: true, recent: true, held: true} {
		if got := count(t, pool, `SELECT count(*) FROM users WHERE id = $1`, id) == 1; got != kept {
			t.Errorf("user %s kept = %v, want %v", id, got, kept)
		}
	}
	if got := row(t, pool, `SELECT string_agg(user_name, ' ' ORDER BY user_name) FROM scim_people`); got != "member viewer" {
		t.Errorf("directory records left = %q", got)
	}
	if n := count(t, pool, `SELECT count(*) FROM notifications WHERE user_id = $1`, held); n != 2 {
		t.Errorf("the held person has %d notifications, want both kept", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM egress_usage WHERE host = 'held.example'`); n != 1 {
		t.Error("usage on an igloo under legal hold was purged")
	}
	if got := row(t, pool, `SELECT string_agg(command, ' ' ORDER BY command) FROM command_events`); got != "held new" {
		t.Errorf("commands left = %q", got)
	}
	if got := row(t, pool, `SELECT string_agg(file, ' ' ORDER BY file) || ', gone ' || (SELECT string_agg(file, ' ') FROM desktop_files_gone) FROM desktop_sessions`); got != "/r/held /r/new, gone /r/old" {
		t.Errorf("recordings left = %q", got)
	}
	if got := row(t, pool, `SELECT string_agg(rule_id, ', ' ORDER BY rule_id) FROM alerts`); got != "held, new, old open, watched" {
		t.Errorf("alerts left = %q", got)
	}
	if got := row(t, pool, `SELECT string_agg(concat_ws(' ', host, to_char(hour AT TIME ZONE 'UTC', 'HH24:MI'), connections, bytes_up, bytes_down), '; ' ORDER BY host) FROM egress_usage_hours`); got != " 12:00 3 30 300; api.ai.example 12:00 4 40 400" {
		t.Errorf("hourly usage = %q", got)
	}
	if n := count(t, pool, `SELECT count(*) FROM usage_hourly`); n != 3 {
		t.Errorf("%d metered hours, want the old one gone except on legal hold", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM egress_decisions`); n != 1 {
		t.Errorf("%d connection log rows, want the one from today", n)
	}
	events, err := log.Find(ctx, audit.Filter{ActionPrefix: "privacy.purge"}, 0, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("purge reports = %d, %v", len(events), err)
	}
}

func TestThePurgeKeepsWhoeverAnErasureWouldRefuse(t *testing.T) {
	pool, log := privacyDB(t)
	ctx := context.Background()
	leaver := func(name string) string {
		return row(t, pool, `INSERT INTO users (display_name, status, suspended_reason, suspended_at, created_at, last_login_at)
			VALUES ($1, 'suspended', 'manual', now() - interval '100 days', now() - interval '400 days', now() - interval '100 days') RETURNING id::text`, name)
	}
	gone, ana, eve := leaver("Gone"), leaver("Ana"), leaver("Eve")
	// An admin keeps a full export of what was Ana's igloo.
	row(t, pool, `INSERT INTO igloo_exports (igloo_name, owner_id, reason, made_of, status, storage, node) VALUES
		('kept', $1, 'x', '{}', 'ready', 'exports', 'n1') RETURNING id::text`, ana)
	// Eve was recorded in an igloo of Ben's, which is on legal hold.
	ben := row(t, pool, `INSERT INTO users (display_name) VALUES ('Ben') RETURNING id::text`)
	desk := row(t, pool, `INSERT INTO igloos (owner_id, name, status, legal_hold) VALUES ($1, 'desk', 'stopped', true) RETURNING id::text`, ben)
	row(t, pool, `INSERT INTO desktop_sessions (id, igloo_id, igloo_name, owner_id, user_id, started_at, file) VALUES
		(gen_random_uuid(), $1, 'desk', $2, $3, now(), '/r/1') RETURNING id::text`, desk, ben, eve)

	r, err := New(pool, log, defaults{}).Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r.Counts[SuspendedUsers] != 1 {
		t.Errorf("%d suspended people deleted, want the one nothing holds", r.Counts[SuspendedUsers])
	}
	for id, kept := range map[string]bool{gone: false, ana: true, eve: true} {
		if got := count(t, pool, `SELECT count(*) FROM users WHERE id = $1`, id) == 1; got != kept {
			t.Errorf("user %s kept = %v, want %v", id, got, kept)
		}
	}
	if n := count(t, pool, `SELECT (SELECT count(*) FROM igloo_exports) + (SELECT count(*) FROM desktop_sessions)`); n != 2 {
		t.Errorf("%d of the export and the held recording are left, want both", n)
	}
}

func TestNightlyRunsOncePerDayFromThePurgeHour(t *testing.T) {
	pool, log := privacyDB(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 21, 1, 59, 0, 0, time.UTC)
	p := New(pool, log, defaults{})
	p.Now = func() time.Time { return now }
	runs := func() int {
		return count(t, pool, `SELECT count(*) FROM privacy_purge_runs WHERE finished_at IS NOT NULL`)
	}
	if err := p.Nightly(ctx); err != nil || runs() != 0 {
		t.Fatalf("before the hour: %v, %d runs", err, runs())
	}
	now = now.Add(time.Minute)
	for range 2 {
		if err := p.Nightly(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if runs() != 1 {
		t.Errorf("%d runs, want one", runs())
	}
}
