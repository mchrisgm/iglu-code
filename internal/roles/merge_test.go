package roles

import (
	"context"
	"slices"
	"testing"
)

func (f *authFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMergeMovesEverythingToTheUserKept(t *testing.T) {
	f := newAuthFixture(t)
	ctx := context.Background()
	admin, _ := f.admin(t, "ada")
	kept := f.user(t, "maya")
	gone := f.user(t, "maya-gh")
	exec(t, f.pool, "UPDATE identities SET provider = 'github' WHERE user_id = $1", gone)
	exec(t, f.pool, "INSERT INTO sessions (id_hash, user_id, auth_provider, user_agent, created_at, last_seen_at, expires_at) VALUES ('\\x01', $1, 'github', '', now(), now(), now() + interval '1 hour')", gone)
	exec(t, f.pool, "INSERT INTO igloos (owner_id, name) VALUES ($1, 'notes'), ($2, 'notes'), ($2, 'notes-2'), ($2, 'thesis')", kept, gone)
	group := ""
	if err := f.pool.QueryRow(ctx, "INSERT INTO groups (name) VALUES ('Lab') RETURNING id::text").Scan(&group); err != nil {
		t.Fatal(err)
	}
	exec(t, f.pool, "INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($1, $3)", group, kept, gone)
	exec(t, f.pool, "INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)", group, gone)
	f.assign(t, "auditor", PrincipalUser, gone, everywhere)
	exec(t, f.pool, "INSERT INTO notifications (user_id, kind, title) VALUES ($1, 'test.kind', 'Hello')", gone)
	exec(t, f.pool, "INSERT INTO notification_mutes (user_id, kind) VALUES ($1, 'test.kind'), ($2, 'test.kind')", kept, gone)
	exec(t, f.pool, "UPDATE users SET manager_user_id = $1 WHERE id = $2", gone, admin)
	exec(t, f.pool, `INSERT INTO data_sources (slug, name, type, owner_user_ids, environment, classification, auth_modes_allowed, discoverable)
		VALUES ('lab-db', 'Lab DB', 'postgres', ARRAY[$1::uuid, $2::uuid], 'dev', 'internal', '{service}', true)`, kept, gone)
	// Both ask for the lab database: the merged user's open request is withdrawn.
	exec(t, f.pool, `INSERT INTO data_access_requests (user_id, source_id, mode, auth_mode, justification, days, approval, rule_ref)
		SELECT u, id, 'read', 'service', 'lab work', 7, 'owner', '{}' FROM data_sources, unnest(ARRAY[$1::uuid, $2::uuid]) u`, kept, gone)
	exec(t, f.pool, `INSERT INTO data_access_grants (user_id, source_id, mode, auth_mode, expires_at) SELECT $1, id, 'read', 'service', now() + interval '1 day' FROM data_sources`, gone)
	exec(t, f.pool, "INSERT INTO egress_usage_hours (igloo_id, user_id, hour, connections) VALUES ($1, $1, date_trunc('day', now()), 2), ($1, $2, date_trunc('day', now()), 3)", kept, gone)

	exec(t, f.pool, `INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, workdir, timeout_minutes)
		SELECT id, owner_id, 'nightly', 'run_now', '["true"]', '/home/dev/work', 60 FROM igloos WHERE name = 'thesis'`)
	exec(t, f.pool, "INSERT INTO job_runs (job_id, igloo_id, owner_id, trigger, igloo_was) SELECT id, igloo_id, owner_id, 'manual', 'running' FROM jobs")

	// Each shows the other an igloo, which ends; both see the admin's plan, and
	// only the merged user sees the admin's log.
	exec(t, f.pool, "INSERT INTO igloos (owner_id, name) VALUES ($1, 'plan'), ($1, 'log')", admin)
	exec(t, f.pool, `INSERT INTO shares (igloo_id, grantee_user_id, created_by, created_at, expires_at)
		SELECT i.id, u, i.owner_id, now(), now() + interval '1 day' FROM igloos i, unnest(ARRAY[$1::uuid, $2::uuid]) u
		WHERE i.name IN ('thesis', 'plan') AND i.owner_id <> u OR i.owner_id = $1 AND i.name = 'notes' AND u = $2 OR i.name = 'log' AND u = $2`, kept, gone)
	exec(t, f.pool, `INSERT INTO support_sessions (igloo_id, user_id, level, reason, security_investigation, created_at, expires_at)
		SELECT id, $1, 'view', 'Help', false, now(), now() + interval '1 hour' FROM igloos WHERE name = 'plan'`, gone)
	// Nobody is a guest in their own igloo (spec §12.19), and one invited as the
	// user merged is invited anew.
	exec(t, f.pool, `WITH c AS (INSERT INTO collab_sessions (igloo_id, started_at, ends_at) SELECT id, now(), now() + interval '1 hour' FROM igloos WHERE name IN ('notes', 'plan') RETURNING id, igloo_id)
		INSERT INTO collab_participants (session_id, user_id, role, invited_at, ends_at) SELECT c.id, u, 'pair', now(), now() + interval '1 hour' FROM c JOIN igloos i ON i.id = c.igloo_id, unnest(ARRAY[$1::uuid, $2::uuid]) u WHERE i.owner_id <> u`, kept, gone)
	exec(t, f.pool, `INSERT INTO collab_requests (igloo_id, requester_id, user_id, role, minutes, status, created_at) SELECT id, owner_id, $1, 'pair', 60, 'pending', now() FROM igloos WHERE name IN ('notes', 'plan')`, admin)
	// An offer between the two is gone; one to the admin comes along.
	exec(t, f.pool, "INSERT INTO transfer_offers (igloo_id, from_user_id, to_user_id, offered_by, expires_at) SELECT id, $2, $1, $2, now() + interval '7 days' FROM igloos WHERE owner_id = $2 AND name = 'notes'", kept, gone)
	exec(t, f.pool, "INSERT INTO transfer_offers (igloo_id, from_user_id, to_user_id, offered_by, expires_at) SELECT id, $1, $2, $1, now() + interval '7 days' FROM igloos WHERE name = 'thesis'", gone, admin)

	// Only the merged user has editor settings, and both have dotfiles.
	exec(t, f.pool, `INSERT INTO user_settings_sync (id, user_id, files_enc, extensions_json, hash, updated_at) VALUES (gen_random_uuid(), $1, '\x01', '[]', '', now())`, gone)
	exec(t, f.pool, "INSERT INTO user_dotfiles (user_id, provider, repo, script, updated_at) VALUES ($1, 'github', 'maya/mine', '', now()), ($2, 'github', 'maya-gh/other', '', now())", kept, gone)
	exec(t, f.pool, "INSERT INTO data_usage (igloo_id, user_id, source_id, hour) SELECT $1, $1, id, now() FROM data_sources", gone)
	exec(t, f.pool, `INSERT INTO usage_samples (igloo_id, minute, user_id, cost_centre, igloo_name, template_id, status, running, cores, memory_mb, disk_gb)
		VALUES ($1, now(), $1, '100', 'thesis', '', 'running', true, 2, 4096, 20)`, gone)
	exec(t, f.pool, `INSERT INTO usage_hourly (igloo_id, hour, user_id, cost_centre, igloo_name, template_id, cpu_core_hours_alloc, cpu_core_hours_used, mem_gb_hours_alloc,
		mem_gb_hours_used, disk_gb_hours_rootfs, disk_gb_hours_snapshots, disk_gb_hours_archive, disk_gb_hours_backup, disk_gb_hours_published, egress_gb, data_gb, ai_gb,
		site_requests, site_gb, job_hours, windows_vm_hours) VALUES ($1, date_trunc('hour', now()), $1, '100', 'thesis', '', 2, 1, 4, 1, 20, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)`, gone)

	renamed, err := f.Merge(ctx, admin, gone, kept)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if want := []Rename{{From: "notes", To: "notes-3"}}; !slices.Equal(renamed, want) {
		t.Errorf("renamed = %v, want %v", renamed, want)
	}
	for sql, want := range map[string]int{
		"SELECT count(*) FROM identities WHERE user_id = $1":                                                                                                2,
		"SELECT count(*) FROM igloos WHERE owner_id = $1":                                                                                                   4,
		"SELECT count(*) FROM group_members WHERE user_id = $1":                                                                                             1,
		"SELECT count(*) FROM group_owners WHERE user_id = $1":                                                                                              1,
		"SELECT count(*) FROM role_assignments WHERE principal_type = 'user' AND principal_id = $1::text":                                                   1,
		"SELECT count(*) FROM notifications WHERE user_id = $1":                                                                                             1,
		"SELECT count(*) FROM notification_mutes WHERE user_id = $1":                                                                                        1,
		"SELECT count(*) FROM users WHERE manager_user_id = $1":                                                                                             1,
		"SELECT cardinality(owner_user_ids) FROM data_sources WHERE $1 = ALL(owner_user_ids)":                                                               1,
		"SELECT count(*) FROM data_access_requests WHERE user_id = $1 AND status = 'pending'":                                                               1,
		"SELECT count(*) FROM data_access_requests WHERE user_id = $1 AND status = 'withdrawn'":                                                             1,
		"SELECT count(*) FROM data_access_grants WHERE user_id = $1":                                                                                        1,
		"SELECT count(*) FROM data_usage WHERE user_id = $1":                                                                                                1,
		"SELECT count(*) FROM usage_samples s JOIN usage_hourly h ON h.user_id = s.user_id WHERE s.user_id = $1":                                            1,
		"SELECT sum(connections) FROM egress_usage_hours WHERE user_id = $1":                                                                                5,
		"SELECT count(*) FROM collab_participants WHERE user_id = $1":                                                                                       1,
		"SELECT count(*) FROM collab_participants p JOIN collab_sessions c ON c.id = p.session_id JOIN igloos i ON i.id = c.igloo_id WHERE i.owner_id = $1": 0,
		"SELECT count(*) FROM collab_requests WHERE requester_id = $1":                                                                                      2,
		"SELECT count(*) FROM shares WHERE grantee_user_id = $1":                                                                                            2,
		"SELECT count(*) FROM shares s JOIN igloos i ON i.id = s.igloo_id WHERE i.owner_id = $1":                                                            0,
		"SELECT count(*) FROM user_settings_sync WHERE user_id = $1":                                                                                        1,
		"SELECT count(*) FROM user_dotfiles WHERE user_id = $1 AND repo = 'maya/mine'":                                                                      1,
		"SELECT count(*) FROM transfer_offers WHERE from_user_id = $1 AND offered_by = $1":                                                                  1,
		"SELECT count(*) FROM transfer_offers WHERE $1 IN (from_user_id, to_user_id)":                                                                       1,
		"SELECT count(*) FROM jobs j JOIN job_runs r ON r.job_id = j.id WHERE j.owner_id = $1 AND r.owner_id = $1":                                          1,
	} {
		if got := f.count(t, sql, kept); got != want {
			t.Errorf("%s = %d, want %d", sql, got, want)
		}
	}
	if n := f.count(t, "SELECT count(*) FROM sessions WHERE user_id = $1", gone); n != 0 {
		t.Errorf("%d sessions of the merged user remain", n)
	}
	if n := f.count(t, "SELECT count(*) FROM users WHERE id = $1 AND status = 'suspended' AND suspended_reason = 'merged' AND merged_into = $2", gone, kept); n != 1 {
		t.Error("the merged user is not marked as merged into the one kept")
	}
	if _, err := f.Reinstate(ctx, gone); problemCode(err) != "conflict" {
		t.Errorf("reinstating a merged user = %v, want a conflict", err)
	}
	if err := f.Suspend(ctx, admin, gone); problemCode(err) != "conflict" {
		t.Errorf("suspending a merged user = %v, want a conflict", err)
	}
}

func TestMergeRefusesWhatWouldLoseSomething(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{
		"the same user", "two Microsoft accounts", "an override on each", "merging yourself away",
		"merging someone into yourself", "someone already merged", "into someone merged", "the break-glass account", "somebody who is not there",
	} {
		t.Run(name, func(t *testing.T) {
			f := newAuthFixture(t)
			admin, _ := f.admin(t, "ada")
			from, into := f.user(t, "maya"), f.user(t, "maya2")
			if name != "two Microsoft accounts" {
				exec(t, f.pool, "UPDATE identities SET provider = 'github' WHERE user_id = $1", from)
			}
			actor, want := admin, "conflict"
			switch name {
			case "the same user":
				into = from
			case "an override on each":
				for _, u := range []string{from, into} {
					exec(t, f.pool, `INSERT INTO user_overrides (user_id, fields, reason) VALUES ($1, '{"igloos.max_running": 3}', 'test')`, u)
				}
			case "merging yourself away":
				actor = from
			case "merging someone into yourself":
				actor = into
			case "someone already merged":
				exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'merged', merged_into = $2 WHERE id = $1", from, admin)
			case "into someone merged":
				exec(t, f.pool, "UPDATE users SET status = 'suspended', suspended_reason = 'merged', merged_into = $2 WHERE id = $1", into, admin)
			case "the break-glass account":
				exec(t, f.pool, "INSERT INTO break_glass (user_id, totp_secret_enc) VALUES ($1, '\\x00')", into)
			case "somebody who is not there":
				from, want = "00000000-0000-0000-0000-000000000000", "not_found"
			}
			if _, err := f.Merge(ctx, actor, from, into); problemCode(err) != want {
				t.Errorf("Merge = %v, want %s", err, want)
			}
			if n := f.count(t, "SELECT count(*) FROM identities WHERE user_id = $1", into); name != "the same user" && n != 1 {
				t.Errorf("a refused merge moved accounts: %d", n)
			}
		})
	}
}

// Every column that points at a user must be dealt with by Merge, so a new
// table cannot be forgotten: add it to mergedColumns and to Merge.
func TestMergeKnowsEveryColumnThatPointsAtAUser(t *testing.T) {
	f := newAuthFixture(t)
	rows, err := f.pool.Query(context.Background(), `
		SELECT c.conrelid::regclass::text || '.' || a.attname
		FROM pg_constraint c JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
		WHERE c.contype = 'f' AND c.confrelid = 'users'::regclass ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var column string
		if err := rows.Scan(&column); err != nil {
			t.Fatal(err)
		}
		seen++
		if _, known := mergedColumns[column]; !known {
			t.Errorf("%s points at a user but Merge does not say what happens to it", column)
		}
	}
	if seen != len(mergedColumns) {
		t.Errorf("mergedColumns names %d columns, the database has %d", len(mergedColumns), seen)
	}
}
