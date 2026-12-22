package metering

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"
)

func when(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04Z", s)
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

// hour writes one hour of an igloo's usage: 4 cores (1 used), 8 GB (2 used),
// 24 GB of disk, 24 of save points and as much published, 48 of backups, 1 GB
// out, 10 AI requests and half a GPU hour.
func (f *fixture) hour(t *testing.T, at string, change ...string) {
	t.Helper()
	f.exec(t, `INSERT INTO usage_hourly (igloo_id, hour, user_id, billing_group_id, cost_centre, igloo_name, template_id, cpu_core_hours_alloc, cpu_core_hours_used,
		mem_gb_hours_alloc, mem_gb_hours_used, disk_gb_hours_rootfs, disk_gb_hours_snapshots, disk_gb_hours_archive, disk_gb_hours_backup, disk_gb_hours_published,
		egress_gb, data_gb, ai_requests_json, ai_gb, site_requests, site_gb, job_hours, gpu_hours_json, windows_vm_hours)
		VALUES ($1, $2::text::timestamptz, $3, $4, '100', 'risk', 'base', 4, 1, 8, 2, 24, 24, 24, 48, 24, 1, 3, '{"anthropic": 10, "copilot": 5}', 0.5, 7, 0.25, 0.5, '{"a100": 0.5}', 2)`,
		f.igloo, at, f.owner, f.quant)
	for _, c := range change {
		f.exec(t, `UPDATE usage_hourly SET `+c+` WHERE igloo_id = $1 AND hour = $2::text::timestamptz`, f.igloo, at) // test input
	}
}

func rates() Rates {
	return Rates{Currency: "GBP", Basis: "allocated", PerVCPUHour: 0.05, PerRAMGBHour: 0.01, PerGBDayDisk: 0.1, PerGBDaySnapshot: 0.02, PerGBDayArchive: 0.01,
		PerGBDayBackup: 0.03, PerGBEgress: 0.2, PerWindowsVMHour: 0.4, PerAIRequest: map[string]float64{"anthropic": 0.01}, PerGPUHour: map[string]float64{"a100": 3}}
}

// inForce puts rates in force from a time no change could give them.
func (f *fixture) inForce(t *testing.T, from string, r Rates) {
	t.Helper()
	r.EffectiveFrom = when(from)
	was := f.now
	f.now = r.EffectiveFrom.Add(-time.Hour)
	defer func() { f.now = was }()
	if _, err := f.svc.AddRates(t.Context(), r, f.owner); err != nil {
		t.Fatal(err)
	}
}

func december() Filter {
	return Filter{From: when("2026-12-01 00:00Z"), To: when("2027-01-01 00:00Z"), Reach: Reach{Everywhere: true}}
}

// The known scenario of spec §33: what one hour costs at known rates.
func TestAnHourCostsItsUsageTimesTheRates(t *testing.T) {
	f := newFixture(t)
	f.inForce(t, "2026-12-01 00:00Z", rates())
	f.hour(t, "2026-12-10 09:00Z")

	rows, err := f.svc.Report(t.Context(), december(), "igloo")
	if err != nil || len(rows) != 1 {
		t.Fatalf("%+v %v", rows, err)
	}
	r := rows[0]
	if r.Key != f.igloo || r.Label != "risk" || r.Currency != "GBP" || r.Igloos != 1 {
		t.Errorf("row %+v", r)
	}
	want := Cost{CPU: 0.2, Memory: 0.08, Disk: 0.1, Snapshots: 0.04, Archive: 0.01, Backups: 0.06, Egress: 0.2, AI: 0.1, GPU: 1.5, Windows: 0.8, Total: 3.09}
	for name, v := range map[string][2]float64{"cpu": {r.Cost.CPU, want.CPU}, "memory": {r.Cost.Memory, want.Memory}, "disk": {r.Cost.Disk, want.Disk},
		"snapshots": {r.Cost.Snapshots, want.Snapshots}, "archive": {r.Cost.Archive, want.Archive}, "backups": {r.Cost.Backups, want.Backups},
		"egress": {r.Cost.Egress, want.Egress}, "ai": {r.Cost.AI, want.AI}, "gpu": {r.Cost.GPU, want.GPU}, "windows": {r.Cost.Windows, want.Windows}, "total": {r.Cost.Total, want.Total}} {
		if !near(v[0], v[1]) {
			t.Errorf("%s costs %v, want %v", name, v[0], v[1])
		}
	}
	if u := r.Used; !near(u.CoreHours, 4) || !near(u.CoreHoursUsed, 1) || !near(u.AIRequests, 15) || !near(u.DataGB, 3) || !near(u.GPUHours, 0.5) || !near(u.PublishedGBHours, 24) {
		t.Errorf("used %+v", u)
	}
}

func TestEachHourIsPricedAtTheRatesOfItsTime(t *testing.T) {
	f := newFixture(t)
	used := rates()
	used.Basis, used.PerVCPUHour = "used", 1
	f.inForce(t, "2026-12-10 00:00Z", rates())
	f.inForce(t, "2026-12-20 00:00Z", used)
	f.hour(t, "2026-12-09 23:00Z") // before any rates: no price
	f.hour(t, "2026-12-19 23:00Z")
	f.hour(t, "2026-12-20 00:00Z")

	rows, err := f.svc.Report(t.Context(), december(), "day")
	if err != nil || len(rows) != 3 {
		t.Fatalf("%+v %v", rows, err)
	}
	if r := rows[0]; r.Key != "2026-12-09" || r.Currency != "" || r.Cost.Total != 0 || !near(r.Used.CoreHours, 4) {
		t.Errorf("before the first rates: %+v", r)
	}
	if !near(rows[1].Cost.CPU, 0.2) || !near(rows[2].Cost.CPU, 1) || !near(rows[2].Cost.Memory, 0.02) {
		t.Errorf("cpu %v then %v, memory %v; want 0.2 for 4 cores given, 1 for 1 core used, 0.02 for 2 GB used", rows[1].Cost.CPU, rows[2].Cost.CPU, rows[2].Cost.Memory)
	}
}

func TestReportsKeepToTheReachAndTheFilters(t *testing.T) {
	f := newFixture(t)
	f.hour(t, "2026-12-10 09:00Z")
	bob := f.row(t, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	risk := f.row(t, `INSERT INTO groups (name, cost_centre) VALUES ('Risk', '200') RETURNING id::text`)
	f.exec(t, `INSERT INTO usage_hourly SELECT (jsonb_populate_record(u, jsonb_build_object('igloo_id', gen_random_uuid(), 'user_id', $1::text, 'billing_group_id', $2::text, 'cost_centre', '200', 'template_id', 'r'))).* FROM usage_hourly u`, bob, risk)

	for name, c := range map[string]struct {
		change func(*Filter)
		by     string
		want   []string
	}{
		"everyone":          {func(*Filter) {}, "user", []string{f.owner, bob}},
		"nobody":            {func(q *Filter) { q.Reach = Reach{} }, "user", nil},
		"oneself":           {func(q *Filter) { q.Reach = Reach{User: bob} }, "user", []string{bob}},
		"a group":           {func(q *Filter) { q.Reach = Reach{Groups: []string{f.quant}} }, "group", []string{f.quant}},
		"a cost centre":     {func(q *Filter) { q.Reach = Reach{CostCentres: []string{"200"}} }, "cost_centre", []string{"200"}},
		"one person":        {func(q *Filter) { q.User = f.owner }, "user", []string{f.owner}},
		"one group":         {func(q *Filter) { q.Group = risk }, "cost_centre", []string{"200"}},
		"one cost centre":   {func(q *Filter) { q.CostCentre = "100" }, "template", []string{"base"}},
		"one template":      {func(q *Filter) { q.Template = "r" }, "group", []string{risk}},
		"one igloo":         {func(q *Filter) { q.Igloo = f.igloo }, "month", []string{"2026-12"}},
		"reach and filter":  {func(q *Filter) { q.Reach, q.User = Reach{Groups: []string{f.quant}}, bob }, "user", nil},
		"outside the dates": {func(q *Filter) { q.To = when("2026-12-10 09:00Z") }, "user", nil},
	} {
		q := december()
		c.change(&q)
		rows, err := f.svc.Report(t.Context(), q, c.by)
		if err != nil {
			t.Fatal(name, err)
		}
		var got []string
		for _, r := range rows {
			got = append(got, r.Key)
		}
		slices.Sort(got)
		slices.Sort(c.want)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
	rows, _ := f.svc.Report(t.Context(), december(), "group")
	if labels := []string{rows[0].Label, rows[1].Label}; !slices.Contains(labels, "Quant") || !slices.Contains(labels, "Risk") {
		t.Errorf("labels %v", labels)
	}
	if _, err := f.svc.Report(t.Context(), december(), "colour"); err == nil {
		t.Error("an unknown grouping was accepted")
	}
}

// Months and days are the organisation's, not UTC's.
func TestAMonthBeginsAtMidnightInTheDisplayTimeZone(t *testing.T) {
	f := newFixture(t)
	f.svc.settings.(values)["system.display_tz"] = `"America/New_York"`
	f.hour(t, "2026-12-01 04:00Z")
	f.hour(t, "2026-12-01 05:00Z")
	q := december()
	q.From = when("2026-11-01 00:00Z")
	rows, err := f.svc.Report(t.Context(), q, "month")
	if err != nil || len(rows) != 2 || rows[0].Key != "2026-11" || rows[1].Key != "2026-12" {
		t.Errorf("%+v %v", rows, err)
	}
	from, to, err := f.svc.Month("2026-12")
	if err != nil || !from.Equal(when("2026-12-01 05:00Z")) || !to.Equal(when("2027-01-01 05:00Z")) {
		t.Errorf("December is %v to %v, %v", from, to, err)
	}
}

func TestRatesApplyFromTheNextHourAtTheEarliest(t *testing.T) {
	f := newFixture(t)
	f.now = when("2026-12-22 09:20Z")
	for name, c := range map[string]struct{ from, want time.Time }{
		"now":         {time.Time{}, when("2026-12-22 10:00Z")},
		"in the past": {when("2026-12-01 00:00Z"), when("2026-12-22 10:00Z")},
		"later":       {when("2027-01-01 00:00Z"), when("2027-01-01 00:00Z")},
		"mid-hour":    {when("2027-01-01 00:20Z"), when("2027-01-01 01:00Z")}, // the hour it falls in already has a price
	} {
		r := rates()
		r.EffectiveFrom = c.from
		got, err := f.svc.AddRates(t.Context(), r, f.owner)
		if err != nil || !got.EffectiveFrom.Equal(c.want) {
			t.Errorf("%s: from %v, want %v (%v)", name, got.EffectiveFrom, c.want, err)
		}
		if err := f.svc.RemoveRates(t.Context(), got.ID); err != nil {
			t.Errorf("%s: rates not in force yet could not be removed: %v", name, err)
		}
	}
	f.inForce(t, "2026-12-01 00:00Z", rates())
	all, err := f.svc.AllRates(t.Context())
	if err != nil || len(all) != 1 || all[0].CreatedByName != "Alice" || all[0].PerGPUHour["a100"] != 3 {
		t.Fatalf("%+v %v", all, err)
	}
	if err := f.svc.RemoveRates(t.Context(), all[0].ID); code(err) != "in_force" {
		t.Errorf("rates in force were removed: %v", err)
	}
}

func TestRatesThatMakeNoSenseAreRefused(t *testing.T) {
	f := newFixture(t)
	f.inForce(t, "2026-12-01 00:00Z", rates())
	january := when("2027-01-01 00:00Z")
	for name, c := range map[string]struct {
		change func(*Rates)
		code   string
	}{
		"a price below nothing":       {func(r *Rates) { r.PerVCPUHour = -1 }, "invalid"},
		"a price beyond reason":       {func(r *Rates) { r.PerGBEgress = 1e9 }, "invalid"},
		"no currency":                 {func(r *Rates) { r.Currency = "pounds" }, "invalid"},
		"an unknown basis":            {func(r *Rates) { r.Basis = "guess" }, "invalid"},
		"a GPU price below nothing":   {func(r *Rates) { r.PerGPUHour = map[string]float64{"a100": -3} }, "invalid"},
		"a new currency mid-month":    {func(r *Rates) { r.Currency, r.EffectiveFrom = "EUR", january.AddDate(0, 0, 14) }, "invalid"},
		"a new currency at half past": {func(r *Rates) { r.Currency, r.EffectiveFrom = "EUR", january.Add(30*time.Minute) }, "invalid"},
		"a new currency on the 1st":   {func(r *Rates) { r.Currency, r.EffectiveFrom = "EUR", january }, ""},
		"pounds before euros mid-Dec": {func(r *Rates) { r.EffectiveFrom = january.AddDate(0, 0, -5) }, ""},
	} {
		r := rates()
		r.EffectiveFrom = january.AddDate(0, 1, 0)
		c.change(&r)
		got, err := f.svc.AddRates(t.Context(), r, f.owner)
		if code(err) != c.code {
			t.Errorf("%s: %v, want %q", name, err, c.code)
		}
		if err == nil {
			if err := f.svc.RemoveRates(t.Context(), got.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	r := rates()
	r.EffectiveFrom = january
	if _, err := f.svc.AddRates(t.Context(), r, f.owner); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AddRates(t.Context(), r, f.owner); code(err) != "conflict" {
		t.Errorf("two sets of rates from the same hour: %v", err)
	}
}

func code(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// The estimate of spec §14.3: today's rates x the size x 8 h a day for 21
// days, and the disk for the whole month.
func TestTheEstimateIsRatesTimesSizeTimesWorkingHours(t *testing.T) {
	f := newFixture(t)
	v := f.svc.settings.(values)
	v["usage.estimate_hours_per_day"], v["usage.estimate_days"] = `8`, `21`
	size := Size{Cores: 4, MemoryMB: 8192, DiskGB: 20, GPU: "a100", GPUs: 1}
	if e, err := f.svc.Estimate(t.Context(), size); err != nil || e != nil {
		t.Errorf("an estimate with no rates: %+v %v", e, err)
	}
	f.inForce(t, "2026-12-01 00:00Z", rates())
	e, err := f.svc.Estimate(t.Context(), size)
	// 168 h x (4 x 0.05 + 8 x 0.01 + 3) + 20 GB x 30 days x 0.1
	if err != nil || e == nil || !near(e.Monthly, 168*3.28+60) || e.Currency != "GBP" || e.HoursPerDay != 8 || e.Days != 21 {
		t.Errorf("%+v %v", e, err)
	}
	size.Windows = true
	if w, _ := f.svc.Estimate(t.Context(), size); w == nil || !near(w.Monthly-e.Monthly, 168*0.4) {
		t.Errorf("a Windows VM adds %+v", w)
	}
}

func TestMonthlyRowsArePerPersonAndCostCentreAndAddUp(t *testing.T) {
	f := newFixture(t)
	r := rates()
	r.PerVCPUHour = 0.0012 // 4 cores cost £0.0048 an hour
	f.inForce(t, "2026-11-01 00:00Z", r)
	f.hour(t, "2026-11-30 09:00Z")
	f.hour(t, "2026-12-10 09:00Z")
	f.hour(t, "2026-12-10 10:00Z")
	f.hour(t, "2026-12-10 11:00Z", `cost_centre = '200'`)
	q := december()
	q.From = when("2026-11-01 00:00Z")
	lines, err := f.svc.Monthly(t.Context(), q)
	if err != nil || len(lines) != 3 {
		t.Fatalf("%+v %v", lines, err)
	}
	for i, want := range []string{"2026-11 100", "2026-12 100", "2026-12 200"} {
		l := lines[i]
		if got := l.Month + " " + l.CostCentre; got != want || l.Label != "Alice" || l.Key != f.owner {
			t.Errorf("line %d is %s for %s, want %s", i, got, l.Label, want)
		}
		c := l.Cost
		if sum := c.CPU + c.Memory + c.Disk + c.Snapshots + c.Archive + c.Backups + c.Egress + c.AI + c.GPU + c.Windows; !near(sum*100, c.Total*100) {
			t.Errorf("line %d: the parts make %v and the total is %v", i, sum, c.Total)
		}
	}
	if lines[1].Cost.CPU != 0.01 || lines[0].Cost.CPU != 0 {
		t.Errorf("cpu %v and %v, want whole pence", lines[1].Cost.CPU, lines[0].Cost.CPU)
	}
}

func TestTheHourlyExportHasEveryHour(t *testing.T) {
	f := newFixture(t)
	f.inForce(t, "2026-12-01 00:00Z", rates())
	f.hour(t, "2026-12-10 09:00Z")
	f.hour(t, "2026-12-10 10:00Z")
	var got []HourRow
	if err := f.svc.EachHour(t.Context(), december(), func(r HourRow) error { got = append(got, r); return nil }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[0].Hour.Equal(when("2026-12-10 09:00Z")) || got[0].UserName != "Alice" || got[0].GroupName != "Quant" || !near(got[0].Cost.Total, 3.09) ||
		got[0].AIRequests["anthropic"] != 10 || got[0].GPUHours["a100"] != 0.5 {
		t.Errorf("%+v", got)
	}
	stop := errors.New("stop")
	if err := f.svc.EachHour(t.Context(), december(), func(HourRow) error { return stop }); !errors.Is(err, stop) {
		t.Errorf("the caller's error is lost: %v", err)
	}
}

// What an access reviewer sees beside a person (spec §13.3): this quarter in
// the organisation's time zone, each currency apart, hours without a price
// left out.
func TestQuarterCostsStartWithTheQuarter(t *testing.T) {
	f := newFixture(t)
	if got, err := f.svc.QuarterCosts(t.Context(), []string{f.owner}); err != nil || got != nil {
		t.Fatalf("before any rates = %v, %v; want nothing to show", got, err)
	}
	f.inForce(t, "2026-10-01 00:00Z", Rates{Currency: "GBP", Basis: "allocated", PerVCPUHour: 1})
	f.inForce(t, "2026-11-01 00:00Z", Rates{Currency: "EUR", Basis: "allocated", PerVCPUHour: 1})
	f.svc.settings.(values)["system.display_tz"] = `"Europe/London"`
	// The quarter began at 23:00 UTC, London being an hour ahead: that hour
	// has no price yet, the one before it is last quarter's.
	for _, at := range []string{"2026-09-30 22:00Z", "2026-09-30 23:00Z", "2026-10-02 09:00Z", "2026-10-03 09:00Z", "2026-12-10 09:00Z"} {
		f.hour(t, at)
	}
	got, err := f.svc.QuarterCosts(t.Context(), []string{f.owner, "00000000-0000-0000-0000-000000000001"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[f.owner]) != 2 || got[f.owner][0].Currency != "GBP" || got[f.owner][1].Currency != "EUR" ||
		math.Abs(got[f.owner][0].Total-2*got[f.owner][1].Total) > 1e-9 || got[f.owner][1].Total <= 0 {
		t.Fatalf("costs = %+v", got)
	}
}
