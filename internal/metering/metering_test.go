package metering

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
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
	pool           *pgxpool.Pool
	svc            *Service
	now            time.Time
	owner, quant   string
	igloo          string
	guests         []proxmox.Resource
	guestsErr      error
	resourcesCalls int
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

func (f *fixture) num(t *testing.T, sql string, args ...any) (out float64) {
	t.Helper()
	if err := f.pool.QueryRow(t.Context(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

// minutes meters n minutes from now on.
func (f *fixture) minutes(t *testing.T, n int) {
	t.Helper()
	for range n {
		if err := f.svc.Pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.now = f.now.Add(time.Minute)
	}
}

// newFixture is Alice of cost centre 900 in Quant (cost centre 100), with a
// running igloo of 4 cores, 8 GB and 20 GB that uses half its cores.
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
	f := &fixture{pool: pool, now: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	f.owner = f.row(t, `INSERT INTO users (display_name, cost_centre) VALUES ('Alice', '900') RETURNING id::text`)
	f.quant = f.row(t, `INSERT INTO groups (name, cost_centre) VALUES ('Quant', '100') RETURNING id::text`)
	f.igloo = f.row(t, `INSERT INTO igloos (owner_id, name, status, vmid, template_id, billing_group_id, settings_json)
		VALUES ($1, 'risk', 'running', 200, 'base', $2, '{"igloos.cores": 4, "igloos.memory_mb": 8192, "igloos.disk_gb": 20}') RETURNING id::text`, f.owner, f.quant)
	f.guests = []proxmox.Resource{{VMID: 200, Status: "running", CPU: 0.5, MaxCPU: 4, Mem: 2 << 30}}
	f.svc = New(pool, values{"usage.default_cost_centre": `"UNALLOCATED"`, "system.display_tz": `"UTC"`})
	f.svc.Now = func() time.Time { return f.now }
	f.svc.Guests = func(context.Context, string) ([]proxmox.Resource, error) {
		f.resourcesCalls++
		if f.guestsErr != nil {
			return nil, f.guestsErr
		}
		return f.guests, nil
	}
	f.svc.AI = func(context.Context) ([]aiproviders.Named, error) {
		return []aiproviders.Named{{Provider: "anthropic", Host: "api.anthropic.com"}, {Provider: "anthropic", Host: ".anthropic.com"}, {Provider: "copilot", Host: ".githubcopilot.com"}}, nil
	}
	return f
}

func near(got, want float64) bool { return math.Abs(got-want) < 0.001 }

func TestAnHourIsWhatTheIglooHadAndUsed(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `UPDATE igloos SET save_points_bytes = 10::bigint << 30, backups_bytes = 5::bigint << 30`)
	site := f.row(t, `INSERT INTO sites (igloo_id, owner_id, name, type, folder, exposure, state) VALUES ($1, $2, 'risk-app', 'static_snapshot', '/workspace/site', 'private', 'live') RETURNING id::text`, f.igloo, f.owner)
	f.exec(t, `INSERT INTO site_versions (site_id, number, files, bytes, manifest) VALUES ($1, 1, 1, 1::bigint << 30, '[]')`, site)
	f.exec(t, `INSERT INTO site_request_hours (site_id, hour, requests, bytes) VALUES ($1, '2026-12-22 09:00Z', 7, 1::bigint << 29)`, site)
	for _, e := range []struct {
		host  string
		conns int
		gb    float64
	}{{"pypi.org", 3, 1}, {"api.anthropic.com", 5, 0.25}, {"proxy.githubcopilot.com", 2, 0.25}} {
		f.exec(t, `INSERT INTO egress_usage (igloo_id, user_id, host, minute, connections, bytes_up, bytes_down) VALUES ($1, $2, $3, '2026-12-22 09:10Z', $4, 0, $5)`,
			f.igloo, f.owner, e.host, e.conns, int64(e.gb*(1<<30)))
	}
	src := f.row(t, `INSERT INTO data_sources (slug, name, type, environment, classification, owner_user_ids, auth_modes_allowed, discoverable)
		VALUES ('trades', 'Trades', 'postgres', 'uat', 'internal', ARRAY[$1::uuid], '{service}', true) RETURNING id::text`, f.owner)
	f.exec(t, `INSERT INTO data_usage (igloo_id, user_id, source_id, hour, bytes_up, bytes_down) VALUES ($1, $2, $3, '2026-12-22 09:00Z', 0, 2::bigint << 30)`, f.igloo, f.owner, src)
	job := f.row(t, `INSERT INTO jobs (igloo_id, owner_id, name, type, argv_json, workdir, timeout_minutes) VALUES ($1, $2, 'load', 'run_now', '["true"]', '/home/dev/work', 60) RETURNING id::text`, f.igloo, f.owner)
	f.exec(t, `INSERT INTO job_runs (job_id, igloo_id, owner_id, status, trigger, igloo_was, started_at, ended_at)
		VALUES ($1, $2, $3, 'succeeded', 'manual', 'running', '2026-12-22 08:45Z', '2026-12-22 09:30Z')`, job, f.igloo, f.owner)

	f.minutes(t, 61)

	var got struct {
		Cores, CoresUsed, Mem, MemUsed, Disk, Snapshots, Backup, Published, Egress, Data, AI, Site, Jobs float64
		Requests                                                                                         int64
		AIRequests, Group, CostCentre, Name                                                              string
	}
	if err := f.pool.QueryRow(t.Context(), `SELECT cpu_core_hours_alloc, cpu_core_hours_used, mem_gb_hours_alloc, mem_gb_hours_used, disk_gb_hours_rootfs,
		disk_gb_hours_snapshots, disk_gb_hours_backup, disk_gb_hours_published, egress_gb, data_gb, ai_gb, site_gb, job_hours, site_requests,
		ai_requests_json::text, billing_group_id::text, cost_centre, igloo_name FROM usage_hourly WHERE hour = '2026-12-22 09:00Z'`).Scan(
		&got.Cores, &got.CoresUsed, &got.Mem, &got.MemUsed, &got.Disk, &got.Snapshots, &got.Backup, &got.Published, &got.Egress, &got.Data, &got.AI, &got.Site,
		&got.Jobs, &got.Requests, &got.AIRequests, &got.Group, &got.CostCentre, &got.Name); err != nil {
		t.Fatal(err)
	}
	for name, v := range map[string][2]float64{"cores": {got.Cores, 4}, "cores used": {got.CoresUsed, 2}, "memory": {got.Mem, 8}, "memory used": {got.MemUsed, 2},
		"disk": {got.Disk, 20}, "save points": {got.Snapshots, 10}, "backups": {got.Backup, 5}, "published": {got.Published, 1}, "egress": {got.Egress, 1.5},
		"data": {got.Data, 2}, "ai": {got.AI, 0.5}, "site": {got.Site, 0.5}, "jobs": {got.Jobs, 0.5}} {
		if !near(v[0], v[1]) {
			t.Errorf("%s = %v, want %v", name, v[0], v[1])
		}
	}
	if got.Requests != 7 || got.AIRequests != `{"copilot": 2, "anthropic": 5}` {
		t.Errorf("requests: site %d, ai %s", got.Requests, got.AIRequests)
	}
	if got.Group != f.quant || got.CostCentre != "100" || got.Name != "risk" {
		t.Errorf("billed to %s %s %s", got.Group, got.CostCentre, got.Name)
	}
}

func TestWhatAGPUDoesIsKeptPerMinute(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `UPDATE igloos SET gpu_json = '{"mode": "shared", "model": "Tesla T4 (shared)", "count": 1}'`)
	f.now = time.Now().UTC().Truncate(time.Minute).Add(-2 * time.Minute)
	busy := 0.2
	said := map[string]agentapi.GPU{f.igloo: {Cards: 1, Use: &busy, Memory: 4 << 30, MemoryMax: 16 << 30}}
	f.svc.GPUs = func(context.Context) (map[string]agentapi.GPU, error) { return said, nil }
	since := f.now
	f.minutes(t, 1)
	busy = 0.6
	f.minutes(t, 1)

	q := store.New(f.pool)
	models, err := q.GPUUseByModel(t.Context())
	if err != nil || len(models) != 1 || models[0].GpuModel != "Tesla T4 (shared)" || !near(models[0].Used, 0.6) {
		t.Errorf("by model = %+v, %v", models, err)
	}
	var igloo pgtype.UUID
	if err := igloo.Scan(f.igloo); err != nil {
		t.Fatal(err)
	}
	graph := func(seconds int32) []store.IglooGPUUseRow {
		t.Helper()
		rows, err := q.IglooGPUUse(t.Context(), store.IglooGPUUseParams{IglooID: igloo, Since: at(since), Seconds: seconds})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if g := graph(60); len(g) != 2 || g[1].Period != 1 || !near(g[0].Used, 0.2) || !near(g[1].Memory, 0.25) {
		t.Errorf("each minute = %+v", g)
	}
	if g := graph(1800); len(g) != 1 || !near(g[0].Used, 0.4) {
		t.Errorf("on average = %+v", g)
	}

	// A slice that a program has open says only what memory it uses, and a silent agent says nothing.
	said = map[string]agentapi.GPU{f.igloo: {Cards: 1, Memory: 8 << 30, MemoryMax: 16 << 30}}
	f.minutes(t, 1)
	said = nil
	f.minutes(t, 1)
	if g := graph(60); len(g) != 4 || g[2].Used != -1 || !near(g[2].Memory, 0.5) || g[3].Memory != -1 {
		t.Errorf("a slice, then silence = %+v", g)
	}
	if models, err := q.GPUUseByModel(t.Context()); err != nil || len(models) != 0 {
		t.Errorf("by model, unknown = %+v, %v", models, err)
	}

	// An empty slice is idle. Averaged with a time when it was not, that says nothing.
	empty := 0.0
	said = map[string]agentapi.GPU{f.igloo: {Cards: 1, Use: &empty, Memory: 11 << 20, MemoryMax: 16 << 30}}
	f.minutes(t, 1)
	if g, long := graph(60), graph(1800); len(g) != 5 || g[4].Used != 0 || long[0].Used != -1 {
		t.Errorf("an empty slice = %+v, on average %+v", g, long)
	}
}

func TestAMinuteIsCountedOnceAndASleepingIglooOnlyKeepsItsDisk(t *testing.T) {
	f := newFixture(t)
	for range 3 { // three servers, or one that looks more often than a minute
		if err := f.svc.Pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.now = f.now.Add(10 * time.Second)
	}
	if n := f.num(t, `SELECT count(*) FROM usage_samples`); n != 1 || f.resourcesCalls != 1 {
		t.Errorf("%v samples and %d reads of Proxmox in one minute, want 1 and 1", n, f.resourcesCalls)
	}
	f.now = f.now.Add(time.Minute)
	f.exec(t, `UPDATE igloos SET status = 'saved'`)
	f.minutes(t, 30)
	if cores, disk := f.num(t, `SELECT cpu_core_hours_alloc FROM usage_hourly`), f.num(t, `SELECT disk_gb_hours_rootfs FROM usage_hourly`); !near(cores, 4.0/60) || !near(disk, 20*31.0/60) {
		t.Errorf("cores %v, disk %v; want one minute of cores and 31 of disk", cores, disk)
	}
}

// An igloo being restored, saved or moved is down for part of it.
func TestAStoppedContainerIsNotChargedAsRunning(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `UPDATE igloos SET status = 'restoring'`)
	f.minutes(t, 1)
	f.guests[0].Status = "stopped"
	f.minutes(t, 1)
	if got := f.row(t, `SELECT string_agg(running::text, ' ' ORDER BY minute) FROM usage_samples`); got != "true false" {
		t.Errorf("running = %s, want it to end when the container stops", got)
	}
}

func TestAChangeOfTeamCountsFromTheNextHour(t *testing.T) {
	f := newFixture(t)
	f.minutes(t, 30)
	bob := f.row(t, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	other := f.row(t, `INSERT INTO groups (name, cost_centre) VALUES ('Risk', '200') RETURNING id::text`)
	f.exec(t, `UPDATE igloos SET owner_id = $1, billing_group_id = $2`, bob, other)
	f.minutes(t, 40)
	f.exec(t, `UPDATE groups SET cost_centre = '300' WHERE id = $1`, other)
	f.minutes(t, 60)
	for hour, want := range map[string]string{"09": f.owner + " 100", "10": bob + " 200", "11": bob + " 300"} {
		if got := f.row(t, `SELECT user_id::text || ' ' || cost_centre FROM usage_hourly WHERE hour = ('2026-12-22 ' || $1 || ':00Z')::timestamptz`, hour); got != want {
			t.Errorf("%s:00 is billed to %s, want %s", hour, got, want)
		}
	}
}

func TestTheCostCentreFallsBackToTheOwnersThenTheDefault(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `UPDATE groups SET cost_centre = ''`)
	f.minutes(t, 1)
	f.exec(t, `UPDATE users SET cost_centre = ''`)
	f.minutes(t, 1)
	f.exec(t, `UPDATE igloos SET billing_group_id = NULL`)
	f.minutes(t, 1)
	if got := f.row(t, `SELECT string_agg(cost_centre, ' ' ORDER BY minute) FROM usage_samples`); got != "900 UNALLOCATED UNALLOCATED" {
		t.Errorf("cost centres = %s", got)
	}
}

func TestWithoutProxmoxTheAllocationStillCounts(t *testing.T) {
	f := newFixture(t)
	f.guestsErr = errors.New("no answer")
	f.minutes(t, 1)
	if n := f.num(t, `SELECT cores FROM usage_samples WHERE cpu_used = 0`); n != 4 {
		t.Errorf("cores = %v", n)
	}
}

func TestPracticeIgloosAndRequestsNotYetBuiltAreNotMetered(t *testing.T) {
	f := newFixture(t)
	f.exec(t, `UPDATE igloos SET practice = true, practice_tutorial = 'first-steps', expires_at = now() + interval '1 hour'`)
	f.exec(t, `INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'next', 'queued')`, f.owner)
	f.minutes(t, 1)
	if n := f.num(t, `SELECT count(*) FROM usage_samples`); n != 0 {
		t.Errorf("%v samples", n)
	}
}

// Spec §12.16: the disk of a team template is billed to its group.
func TestATeamTemplatesDiskIsBilledToItsGroup(t *testing.T) {
	f := newFixture(t)
	f.inForce(t, "2026-12-01 00:00Z", rates())
	f.exec(t, `INSERT INTO templates (id, version, name, flavour, vmid, build_id, scope, owner_group_id, author_id, based_on_template_id, based_on_version, disk_gb)
		VALUES ('team-quant-1a2b', '1', 'quant', 'base', 9001, gen_random_uuid()::text, 'team', $1, $2, 'base', '2026.12.1', 48)`, f.quant, f.owner)
	f.minutes(t, 60)
	// Deleted, but its container is still there; then it is gone.
	f.exec(t, `UPDATE templates SET deleted_at = now() WHERE scope = 'team'`)
	f.minutes(t, 60)
	f.exec(t, `UPDATE templates SET container_gone_at = now() WHERE scope = 'team'`)
	f.minutes(t, 60)
	if got := f.row(t, `SELECT string_agg(igloo_name || ' ' || cost_centre || ' ' || disk_gb_hours_rootfs || ' ' || cpu_core_hours_alloc, ', ' ORDER BY hour)
		FROM usage_hourly WHERE user_id IS NULL AND billing_group_id = $1`, f.quant); got != "quant 1 100 48 0, quant 1 100 48 0" {
		t.Errorf("billed %q", got)
	}

	rows, err := f.svc.Report(t.Context(), december(), "user")
	if err != nil || len(rows) != 2 || rows[1].Key != "" || rows[1].Label != "Team templates" || rows[1].Igloos != 0 || !near(rows[1].Cost.Total, 0.4) {
		t.Errorf("by person: %+v %v", rows, err)
	}
	rows, err = f.svc.Report(t.Context(), december(), "group")
	if err != nil || len(rows) != 1 || rows[0].Label != "Quant" || rows[0].Igloos != 1 {
		t.Errorf("by group: %+v %v", rows, err)
	}
	lines, err := f.svc.Monthly(t.Context(), december())
	if err != nil || len(lines) != 2 || lines[1].Key != "" || lines[1].Label != "Team templates" || lines[1].CostCentre != "100" {
		t.Errorf("chargeback: %+v %v", lines, err)
	}
	var hours int
	if err := f.svc.EachHour(t.Context(), december(), func(h HourRow) error {
		if h.UserID == "" && h.IglooName == "quant 1" && h.GroupName == "Quant" {
			hours++
		}
		return nil
	}); err != nil || hours != 2 {
		t.Errorf("%d hours of the template, %v", hours, err)
	}
}

func TestAGapInTheFoldingIsMadeUp(t *testing.T) {
	f := newFixture(t)
	f.minutes(t, 5)
	f.exec(t, `INSERT INTO usage_samples (igloo_id, minute, user_id, cost_centre, igloo_name, template_id, status, running, cores, memory_mb, disk_gb)
		SELECT igloo_id, m, user_id, cost_centre, igloo_name, template_id, status, running, cores, memory_mb, disk_gb
		FROM (SELECT * FROM usage_samples LIMIT 1) s, generate_series('2026-12-22 10:00Z'::timestamptz, '2026-12-22 10:59Z', interval '1 minute') m`)
	f.now = time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	f.minutes(t, 1)
	if n := f.num(t, `SELECT cpu_core_hours_alloc FROM usage_hourly WHERE hour = '2026-12-22 10:00Z'`); !near(n, 4) {
		t.Errorf("10:00 has %v core hours, want 4", n)
	}
}

func TestSamplesGoAfterAWeekUnlessHeld(t *testing.T) {
	f := newFixture(t)
	f.minutes(t, 1)
	f.exec(t, `UPDATE igloos SET legal_hold = true`)
	f.now = f.now.Add(8 * 24 * time.Hour)
	f.minutes(t, 1)
	if n := f.num(t, `SELECT count(*) FROM usage_samples`); n != 2 {
		t.Fatalf("%v samples with the igloo held, want 2", n)
	}
	f.exec(t, `UPDATE igloos SET legal_hold = false`)
	f.now = f.now.Add(time.Hour)
	f.minutes(t, 1)
	if n := f.num(t, `SELECT count(*) FROM usage_samples`); n != 2 {
		t.Errorf("%v samples, want the week-old one gone and 2 left", n)
	}
	if n := f.num(t, `SELECT count(*) FROM usage_hourly`); n < 2 {
		t.Errorf("%v hourly rows, want them kept", n)
	}
}
