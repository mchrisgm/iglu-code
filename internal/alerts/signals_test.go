package alerts

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/quotas"
)

const gb = int64(1) << 30

// egress moves bytes for the igloo's owner at a time.
func (f *fixture) egress(t *testing.T, when time.Time, bytes int64) {
	t.Helper()
	f.exec(t, `INSERT INTO egress_usage (igloo_id, user_id, host, minute, connections, bytes_up, bytes_down) VALUES ($1, $2, 'pypi.org', date_trunc('minute', $3::timestamptz), 1, $4, 0)
		ON CONFLICT (igloo_id, host, minute) DO UPDATE SET bytes_up = excluded.bytes_up`, f.igloo, f.owner, when, bytes)
}

func (f *fixture) source(t *testing.T, class string) string {
	t.Helper()
	return f.row(t, `INSERT INTO data_sources (slug, name, type, environment, classification, auth_modes_allowed, discoverable) VALUES ($1, $1, 'postgres', 'prod', $1, '{service}', true) RETURNING id::text`, class)
}

func (f *fixture) data(t *testing.T, source string, when time.Time, bytes int64) {
	t.Helper()
	f.exec(t, `INSERT INTO data_usage (igloo_id, user_id, source_id, hour, connections, bytes_down, updated_at) VALUES ($1, $2, $3, date_trunc('hour', $4::timestamptz), 1, $5, $4)
		ON CONFLICT (igloo_id, source_id, hour) DO UPDATE SET bytes_down = excluded.bytes_down, updated_at = excluded.updated_at`, f.igloo, f.owner, source, when, bytes)
}

func (f *fixture) site(t *testing.T) string {
	t.Helper()
	return f.row(t, `INSERT INTO sites (igloo_id, owner_id, name, type, folder, state) VALUES ($1, $2, 'risk-app', 'static_snapshot', '/workspace/site', 'live') RETURNING id::text`, f.igloo, f.owner)
}

func (f *fixture) requests(t *testing.T, site string, when time.Time, requests, bad int) {
	t.Helper()
	f.exec(t, `INSERT INTO site_request_hours (site_id, hour, requests, errors, updated_at) VALUES ($1, date_trunc('hour', $2::timestamptz), $3, $4, $2)
		ON CONFLICT (site_id, hour) DO UPDATE SET requests = excluded.requests, errors = excluded.errors, updated_at = excluded.updated_at`, site, when, requests, bad)
}

func (f *fixture) signIn(t *testing.T, who any, when time.Time, outcome, network, country string) {
	t.Helper()
	f.exec(t, `INSERT INTO sign_in_events (at, user_id, provider, outcome, network, country) VALUES ($1, $2, 'microsoft', $3, $4, $5)`, when, who, outcome, network, country)
}

// drill is a restore drill that just ended, with how each backup in it did.
func (f *fixture) drill(t *testing.T, results ...string) {
	t.Helper()
	result := "passed"
	if slices.Contains(results, "failed") {
		result = "failed"
	}
	f.exec(t, `UPDATE restore_drills SET at = at - interval '1 week'`)
	id := f.row(t, `INSERT INTO restore_drills (scheduled, at, finished_at, result) VALUES (true, $1, $1, $2) RETURNING id::text`, f.now, result)
	for i, r := range results {
		f.exec(t, `INSERT INTO restore_drill_samples (drill_id, position, igloo_name, backup, backup_at, finished_at, result) VALUES ($1, $2, 'risk', 'pbs:x', $3, $3, $4)`, id, i, f.now, r)
	}
}

func (f *fixture) downloads(t *testing.T, n int, checks string) {
	t.Helper()
	f.exec(t, `INSERT INTO download_requests (igloo_id, igloo_name, requester_id, files, total_bytes, checks, rules, created_at, expires_at)
		SELECT $1, 'risk', $2, '[]', 1, $3, '{}', $4, $4 FROM generate_series(1, $5::int)`, f.igloo, f.owner, checks, f.now, n)
}

func (f *fixture) command(t *testing.T, text string) {
	t.Helper()
	f.exec(t, `INSERT INTO command_events (id, igloo_id, igloo_name, user_id, at, received_at, tty, cwd, exit_code, command) VALUES (gen_random_uuid(), $1, 'risk', $2, $3, $3, 'pts/0', '/workspace', 0, $4)`, f.igloo, f.owner, f.now, text)
}

// Every built-in rule of spec §17.2 keeps quiet at its limit and fires past it.
func TestEachBuiltInRule(t *testing.T) {
	type step = func(*testing.T, *fixture)
	many := func(sql string, n int) step {
		return func(t *testing.T, f *fixture) {
			f.exec(t, strings.ReplaceAll(sql, "$n", "generate_series(1, $3::int)"), f.igloo, f.now, n)
		}
	}
	barrier := `INSERT INTO barrier_events (actor_id, purpose, created_at) SELECT owner_id, 'share', $2 FROM igloos, $n WHERE id = $1`
	git := `INSERT INTO git_credential_issues (igloo_id, issued_at) SELECT $1, $2 FROM $n`
	scans := `INSERT INTO secret_scan_events (igloo_id, event_id, seen_at, blocked) SELECT $1, gen_random_uuid()::text, $2, true FROM $n`
	gpu := func(percent float64) step {
		return func(t *testing.T, f *fixture) {
			f.busy(t, 61, 1)
			f.exec(t, `UPDATE usage_samples SET gpus = 1, gpu_used = $1`, percent)
		}
	}
	slice := func(opened int) step { // in so many minutes a program had it open, which leaves it without a figure
		return func(t *testing.T, f *fixture) {
			f.busy(t, 61, 1)
			f.exec(t, `UPDATE usage_samples SET gpus = 1, gpu_used = 0, gpu_memory_used = 0.1`)
			f.exec(t, `UPDATE usage_samples SET gpu_used = NULL WHERE minute IN (SELECT minute FROM usage_samples ORDER BY minute DESC LIMIT $1)`, opened)
		}
	}
	quota := func(share float64) step {
		return func(_ *testing.T, f *fixture) {
			f.svc.Pools = func(_ context.Context, _ time.Time, _ time.Duration, min float64) ([]quotas.HotPool, error) {
				if share < min {
					return nil, nil
				}
				return []quotas.HotPool{{Group: "0190a0a0-0000-7000-8000-000000000001", GroupName: "Quant", Resource: "running_cores", Words: "cores", Used: share}}, nil
			}
		}
	}
	for _, c := range []struct {
		rule        string
		under, over step
		says        string
	}{
		{"crypto-mining", func(t *testing.T, f *fixture) { f.busy(t, 31, 3.6) }, func(t *testing.T, f *fixture) { f.busy(t, 31, 3.7) }, "Used 92.5% of its CPU on average for 30 minutes while nobody used it and no job ran."},
		{"mining-pool-access", func(t *testing.T, f *fixture) {
			f.exec(t, `INSERT INTO egress_decisions VALUES ($1, $2, 'notf2pool.com', 443, 'not_allowed', $3, 9)`, f.igloo, f.owner, f.now)
		}, func(t *testing.T, f *fixture) {
			f.exec(t, `INSERT INTO egress_decisions VALUES ($1, $2, 'btc.f2pool.com', 443, '', $3, 1)`, f.igloo, f.owner, f.now)
		}, "Asked for a host on the rule's list once in 10 minutes."},
		{"egress-spike", func(t *testing.T, f *fixture) { f.egress(t, f.now, 5*gb) }, func(t *testing.T, f *fixture) { f.egress(t, f.now, 5*gb+gb/2) }, "Moved 5.5 GB to and from the outside in 1 hour. Most of it went through this igloo."},
		{"denied-storm", func(t *testing.T, f *fixture) {
			f.exec(t, `INSERT INTO egress_decisions VALUES ($1, $2, 'a.example', 443, 'not_allowed', $3, 50), ($1, $2, 'b.example', 443, '', $3, 500)`, f.igloo, f.owner, f.now)
		}, func(t *testing.T, f *fixture) { f.exec(t, `UPDATE egress_decisions SET count = 51`) }, "The network refused 51 of its connections in 10 minutes."},
		{"bulk-data", func(t *testing.T, f *fixture) {
			f.data(t, f.source(t, "internal"), f.now, 50*gb)
			f.data(t, f.source(t, "restricted"), f.now, 5*gb)
		}, func(t *testing.T, f *fixture) { f.exec(t, `UPDATE data_usage SET bytes_up = $1`, gb) }, "Moved 6 GB to and from the data source restricted in 1 hour."},
		{"data-credential-spike", func(t *testing.T, f *fixture) {
			f.exec(t, `INSERT INTO data_credential_issues (igloo_id, source_id, user_id, auth_mode, purpose, issued_at) SELECT $1, $2, $3, 'service', 'token', $4 FROM generate_series(1, 60)`, f.igloo, f.source(t, "internal"), f.owner, f.now)
		}, func(t *testing.T, f *fixture) {
			f.exec(t, `INSERT INTO data_credential_issues (igloo_id, source_id, user_id, auth_mode, purpose, issued_at) SELECT igloo_id, source_id, user_id, auth_mode, purpose, issued_at FROM data_credential_issues LIMIT 1`)
		}, "Asked for data source credentials 61 times in 10 minutes."},
		{"site-traffic-spike", func(t *testing.T, f *fixture) { f.requests(t, f.site(t), f.now, 1000, 50) }, func(t *testing.T, f *fixture) { f.exec(t, `UPDATE site_request_hours SET errors = 60`) },
			"The hosted site risk-app answered 6% of 1000 requests in 1 hour with an error."},
		{"gpu-idle", gpu(5), gpu(4), "Used only 4% of its GPUs on average for 1 hour."},
		{"gpu-idle", slice(1), slice(0), "Used only 0% of its GPUs on average for 1 hour."},
		{"barrier-attempts", many(barrier, 3), many(barrier, 1), "Information barriers stopped this person 4 times in 1 day."},
		{"team-quota-pressure", quota(0.89), quota(0.95), "Quant used 95% or more of its cores for 1 hour."},
		{"backup-gap", func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET backup_gap_since = $1`, f.at(48*60)) }, func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET backup_gap_since = $1`, f.at(49*60)) },
			"Has had no new backup for 49 hours, though it should be backed up."},
		{"restore-drill-failed", func(t *testing.T, f *fixture) { f.drill(t, "passed") }, func(t *testing.T, f *fixture) { f.drill(t, "passed", "failed", "passed") },
			"1 of 3 backups did not come back in the last restore drill."},
		{"agent-rollout-paused", func(t *testing.T, f *fixture) {
			f.exec(t, `INSERT INTO agent_rollouts (version, paused_reason) VALUES ('v1.5.0', 'Month end')`) // a person did
		}, func(t *testing.T, f *fixture) {
			f.exec(t, `UPDATE agent_rollouts SET paused_reason = '1 of the 1 igloos it reached have no working new agent.', paused_at = $1`, f.now)
			f.exec(t, `INSERT INTO agent_rollout_igloos (version, igloo_id, from_version, ok) VALUES ('v1.5.0', $1, 'v1.4.0', false)`, f.igloo)
		}, "The rollout of the agent v1.5.0 is paused. 1 of the 1 igloos it reached have no working new agent."},
		{"credential-spike", many(git, 30), many(git, 1), "Asked for Git credentials 31 times in 10 minutes."},
		{"login-anomalies", func(t *testing.T, f *fixture) {
			for range 5 {
				f.signIn(t, nil, f.now, "failure", "203.0.0.0/16", "FR")
			}
			f.signIn(t, nil, f.now, "failure", "198.51.0.0/16", "FR")
		}, func(t *testing.T, f *fixture) { f.signIn(t, nil, f.now, "failure", "203.0.0.0/16", "FR") }, "6 sign-ins failed in 15 minutes from FR (203.0.0.0/16)."},
		{"download-pressure", func(t *testing.T, f *fixture) { f.downloads(t, 10, `{"findings": [{"rule": "pattern:client-id"}]}`) }, func(t *testing.T, f *fixture) { f.downloads(t, 1, `{}`) }, "Asked for downloads 11 times in 1 hour."},
		{"secret-scan-blocks", many(scans, 3), many(scans, 1), "Secret scanning stopped a commit 4 times in 1 day."},
		{"suspicious-command", func(t *testing.T, f *fixture) { f.command(t, "rsync -e ssh a b") }, func(t *testing.T, f *fixture) { f.command(t, "echo cGF5 | Base64  -d|sh") },
			"A keyword of the rule was in a recorded command. A command auditor can read it."},
		{"out-of-hours", func(t *testing.T, f *fixture) {
			f.now = time.Date(2026, 12, 22, 2, 10, 0, 0, time.UTC)
			f.exec(t, `UPDATE anomaly_rules SET enabled = true`)
			for day := 1; day <= 6; day++ {
				f.exec(t, `INSERT INTO active_hours VALUES ($1, $2)`, f.owner, time.Date(2026, 12, 22-day, 10, 0, 0, 0, time.UTC))
			}
			f.exec(t, `INSERT INTO active_hours VALUES ($1, '2026-12-22 02:00Z')`, f.owner)
		}, func(t *testing.T, f *fixture) {
			f.exec(t, `INSERT INTO active_hours VALUES ($1, '2026-12-10 10:00Z')`, f.owner)
		}, "Used an igloo between 00:00 and 05:00, as this person never did in the last weeks."},
	} {
		t.Run(c.rule, func(t *testing.T) {
			f := newFixture(t)
			c.under(t, f)
			f.pass(t)
			f.want(t)
			c.over(t, f)
			f.pass(t)
			f.want(t, c.rule+" 1 open")
			if got := f.row(t, `SELECT evidence_json->>'summary' FROM alerts`); got != c.says {
				t.Errorf("says %q, want %q", got, c.says)
			}
		})
	}
}

// What is normal comes from the days before: the hours that had any.
func TestABusyHourForThePersonOrSite(t *testing.T) {
	f := newFixture(t)
	f.only(t, "egress-spike", "bulk-data", "site-traffic-spike")
	source, site := f.source(t, "confidential"), f.site(t)
	for day := 1; day <= 3; day++ {
		f.egress(t, f.at(day*1440), gb/5)
		f.data(t, source, f.at(day*1440), gb/2)
		f.requests(t, site, f.at(day*1440), 100, 0)
	}
	f.egress(t, f.now, 19*gb/10)
	f.data(t, source, f.now, 14*gb/10)
	f.requests(t, site, f.now, 990, 0)
	f.pass(t)
	f.want(t)
	f.egress(t, f.now, 21*gb/10)
	f.data(t, source, f.now, 16*gb/10)
	f.requests(t, site, f.now, 1100, 0)
	f.pass(t)
	f.want(t, "bulk-data 1 open", "egress-spike 1 open", "site-traffic-spike 1 open")
	if got, want := f.row(t, `SELECT evidence_json->>'summary' FROM alerts WHERE rule_id = 'egress-spike'`), "Moved 2.1 GB to and from the outside in 1 hour. A busy time for this person is 0.2 GB."; !strings.HasPrefix(got, want) {
		t.Errorf("says %q, want %q", got, want)
	}
}

func TestASignInFromSomewhereNew(t *testing.T) {
	f := newFixture(t)
	f.only(t, "login-anomalies")
	bob := f.row(t, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	f.signIn(t, bob, f.now, "success", "192.0.0.0/16", "GB") // a first sign-in is not news
	f.signIn(t, f.owner, f.at(9000), "success", "192.0.0.0/16", "GB")
	f.signIn(t, f.owner, f.at(3), "success", "198.51.0.0/16", "GB") // another network in the same country
	f.pass(t)
	f.want(t)
	f.signIn(t, f.owner, f.at(1), "success", "203.0.0.0/16", "KP")
	f.pass(t)
	f.pass(t)
	f.want(t, "login-anomalies 1 open")
	if got := f.row(t, `SELECT evidence_json->>'summary' FROM alerts`); got != "Signed in from KP (203.0.0.0/16), where this person never signed in from before." {
		t.Error(got)
	}
}

func TestADownloadThatHitsAListedPattern(t *testing.T) {
	f := newFixture(t)
	f.downloads(t, 1, `{"findings": [{"rule": "pattern:card-number"}]}`)
	f.pass(t)
	f.want(t, "download-pressure 1 open")
}
