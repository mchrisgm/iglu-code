package alerts

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// values is a settings store for tests: JSON by key.
type values map[string]string

func (v values) Decode(key string, into any) error {
	raw, ok := v[key]
	if !ok {
		return errors.New("no setting " + key)
	}
	return json.Unmarshal([]byte(raw), into)
}

type fixture struct {
	pool         *pgxpool.Pool
	svc          *Service
	now          time.Time
	owner, igloo string
	settings     values
	// did lists what the rules did: "quarantine <igloo>", "stop <igloo>"...
	did    []string
	refuse error
	told   []notice
}

func (f *fixture) row(t *testing.T, sql string, args ...any) (out string) {
	t.Helper()
	if err := f.pool.QueryRow(t.Context(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (f *fixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// at is a time some minutes before now.
func (f *fixture) at(minutes int) time.Time { return f.now.Add(-time.Duration(minutes) * time.Minute) }

func (f *fixture) pass(t *testing.T) {
	t.Helper()
	if err := errors.Join(f.svc.Pass(t.Context()), f.svc.Act(t.Context()), f.svc.Send(t.Context())); err != nil {
		t.Fatal(err)
	}
}

// fired lists the alerts as "rule count status", oldest first.
func (f *fixture) fired(t *testing.T) []string {
	t.Helper()
	rows, err := f.pool.Query(t.Context(), `SELECT rule_id || ' ' || count || ' ' || status FROM alerts ORDER BY first_at, rule_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func (f *fixture) want(t *testing.T, want ...string) {
	t.Helper()
	if got := f.fired(t); !slices.Equal(got, want) {
		t.Fatalf("alerts %q, want %q", got, want)
	}
}

// only turns every rule off but these.
func (f *fixture) only(t *testing.T, rules ...string) {
	t.Helper()
	f.exec(t, `UPDATE anomaly_rules SET enabled = id = ANY($1::text[])`, append([]string{}, rules...))
}

// busy samples the igloo at cores of 4 for the last n minutes.
func (f *fixture) busy(t *testing.T, n int, cores float64) {
	t.Helper()
	f.exec(t, `INSERT INTO usage_samples (igloo_id, minute, user_id, cost_centre, igloo_name, template_id, status, running, cores, memory_mb, disk_gb, cpu_used, memory_used_mb)
		SELECT $1, date_trunc('minute', $3::timestamptz) - make_interval(mins => m), $2, '900', 'risk', 'base', 'running', true, 4, 8192, 20, $5, 4096 FROM generate_series(0, $4::int - 1) AS m
		ON CONFLICT (igloo_id, minute) DO UPDATE SET cpu_used = excluded.cpu_used`, f.igloo, f.owner, f.now, n, cores)
}

// newFixture is Alice with a running igloo of 4 cores and 8 GB that nobody
// has used for two hours.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Parallel()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	f := &fixture{pool: pool, now: time.Date(2026, 12, 22, 14, 0, 30, 0, time.UTC), settings: values{"system.display_tz": `"UTC"`,
		"notifications.alert_roles": `["security"]`, "notifications.urgent_alert_roles": `["admin"]`, "alerts.webhook_url": `""`, "alerts.webhook_from": `"low"`}}
	f.owner = f.row(t, `INSERT INTO users (display_name) VALUES ('Alice') RETURNING id::text`)
	f.igloo = f.row(t, `INSERT INTO igloos (owner_id, name, status, vmid, template_id, last_active_at) VALUES ($1, 'risk', 'running', 200, 'base', $2) RETURNING id::text`, f.owner, f.at(120))
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f.svc = New(pool, f.settings)
	f.svc.Now = func() time.Time { return f.now }
	f.svc.Audit = audit.New(pool, keys)
	act := func(what string) func(context.Context, string, string) error {
		return func(_ context.Context, id, _ string) error {
			if f.refuse != nil {
				return f.refuse
			}
			f.did = append(f.did, what+" "+id)
			return nil
		}
	}
	f.svc.Stop, f.svc.Quarantine, f.svc.FreezeUser = act("stop"), act("quarantine"), act("freeze")
	f.svc.Notices, f.svc.Holders = f, f.holders
	f.svc.Compliance = func(context.Context, string) ([]string, error) { return []string{"compliance"}, nil }
	return f
}

// notice is what someone was told.
type notice struct {
	to string
	notify.Notice
}

func (f *fixture) Send(_ context.Context, users []string, n notify.Notice) (int, error) {
	f.told = append(f.told, notice{strings.Join(users, " "), n})
	return len(users), nil
}

func (f *fixture) SendOnce(ctx context.Context, _ string, users []string, n notify.Notice) (bool, error) {
	_, err := f.Send(ctx, users, n)
	return true, err
}

func (f *fixture) holders(_ context.Context, names []string, _ string) ([]string, error) {
	return names, nil
}

// Spec §33 names this test: the mining rule fires on synthetic CPU data and
// its quarantine action runs.
func TestTheMiningRuleFiresOnCPUAndQuarantines(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `UPDATE anomaly_rules SET actions = '{alert,quarantine}' WHERE id = 'crypto-mining'`)

	f.busy(t, 20, 3.9)
	f.pass(t)
	f.want(t) // twenty minutes is not thirty

	f.busy(t, 31, 3.9)
	f.pass(t)
	f.want(t, "crypto-mining 1 open")
	if want := []string{"quarantine " + f.igloo}; !slices.Equal(f.did, want) {
		t.Errorf("did %q, want %q", f.did, want)
	}
	if got := f.row(t, `SELECT severity || ' ' || (user_id = $1 AND igloo_id = $2) || ' ' || (actions_json->0->>'status') FROM alerts`, f.owner, f.igloo); got != "high true done" {
		t.Errorf("alert %q, want high true done", got)
	}
	evidence := f.row(t, `SELECT evidence_json::text FROM alerts`)
	for _, want := range []string{`"value": 97.5`, `"threshold": 90`, `"series"`} {
		if !strings.Contains(evidence, want) {
			t.Errorf("evidence %s lacks %s", evidence, want)
		}
	}
	for _, action := range []string{"alert.raise", "alert.action"} {
		if n := f.row(t, `SELECT count(*)::text FROM audit_events WHERE action = $1`, action); n != "1" {
			t.Errorf("%s audit records for %s, want 1", n, action)
		}
	}
}

func TestWorkIsNotMining(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *fixture){
		"someone uses it": func(t *testing.T, f *fixture) { f.exec(t, `UPDATE igloos SET last_active_at = $1`, f.at(5)) },
		"a job runs": func(t *testing.T, f *fixture) {
			f.exec(t, `WITH j AS (INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, workdir, timeout_minutes) VALUES ($1, $2, 'train', 'run_now', '["train"]', '/workspace', 600) RETURNING id)
				INSERT INTO job_runs (job_id, igloo_id, owner_id, status, trigger, started_at, igloo_was) SELECT id, $1, $2, 'running', 'manual', $3, 'running' FROM j`, f.igloo, f.owner, f.at(200))
		},
		"it is not that busy": func(t *testing.T, f *fixture) { f.busy(t, 31, 3.5) },
		"its owner's group is exempt": func(t *testing.T, f *fixture) {
			f.exec(t, `WITH above AS (INSERT INTO groups (name) VALUES ('Research') RETURNING id), g AS (INSERT INTO groups (name) VALUES ('Quant') RETURNING id),
				p AS (INSERT INTO group_parents (group_id, parent_group_id) SELECT g.id, above.id FROM g, above),
				m AS (INSERT INTO group_members (group_id, user_id) SELECT id, $1 FROM g)
				UPDATE anomaly_rules SET exempt_group_ids = ARRAY(SELECT id FROM above)`, f.owner)
		},
		"the rule is for another group": func(t *testing.T, f *fixture) {
			f.exec(t, `WITH g AS (INSERT INTO groups (name) VALUES ('Quant') RETURNING id) UPDATE anomaly_rules SET scope_group_ids = ARRAY(SELECT id FROM g)`)
		},
		"the rule is off": func(t *testing.T, f *fixture) { f.only(t) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.busy(t, 31, 3.9)
			change(t, f)
			f.pass(t)
			f.want(t)
		})
	}
}

// Spec §33 names this test too: alerts are merged within the cooldown.
func TestDuplicatesWithinTheCooldownAreCounted(t *testing.T) {
	f := newFixture(t)
	f.only(t, "denied-storm")
	storm := func() {
		f.exec(t, `INSERT INTO egress_decisions (igloo_id, user_id, host, port, reason, minute, count) VALUES ($1, $2, 'paste.example', 443, 'not_allowed', date_trunc('minute', $3::timestamptz), 51)`, f.igloo, f.owner, f.now)
	}
	storm()
	f.pass(t)
	f.want(t, "denied-storm 1 open")
	f.now = f.now.Add(5 * time.Minute)
	f.pass(t) // the same denials, still in the window
	f.want(t, "denied-storm 1 open")
	storm()
	f.pass(t)
	f.want(t, "denied-storm 2 open")

	f.now = f.now.Add(61 * time.Minute)
	f.pass(t)
	f.want(t, "denied-storm 2 open")
	storm()
	f.pass(t)
	f.want(t, "denied-storm 2 open", "denied-storm 1 open")

	// One that was closed keeps quiet for a cooldown too, and stays closed.
	f.exec(t, `UPDATE alerts SET status = 'resolved', status_at = $1 WHERE count = 1`, f.now)
	f.now = f.now.Add(30 * time.Minute)
	storm()
	f.pass(t)
	f.want(t, "denied-storm 2 open", "denied-storm 2 resolved")
	f.now = f.now.Add(31 * time.Minute)
	storm()
	f.pass(t)
	f.want(t, "denied-storm 2 open", "denied-storm 2 resolved", "denied-storm 1 open")
}
