package api

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/metering"
)

type usageFixture struct {
	s                 *Server
	pool              *pgxpool.Pool
	now               time.Time
	alice, dave, erin *http.Cookie
	carol             *http.Cookie
	aliceID, daveID   string
	tech, quant       string
}

// usageServer has December 2026 with Alice's igloo billed to Quant (cost
// centre CC-1), under Technology, and Dave's to Technology (CC-2): two hours
// each of 4 cores and 8 GB. Dave owns Technology, Carol is an administrator,
// Erin runs finance for CC-1.
func usageServer(t *testing.T) *usageFixture {
	t.Helper()
	s, pool := changeServer(t)
	f := &usageFixture{s: s, pool: pool, now: time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)}
	s.metering = metering.New(pool, s.settings)
	s.metering.Now = func() time.Time { return f.now }
	f.alice, f.dave, f.erin, f.carol = signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "erin"), signIn(t, s, "microsoft", "carol")
	f.aliceID, f.daveID = userID(t, pool, "Alice Adams"), userID(t, pool, "Dave Diaz")
	f.tech, f.quant = f.row(t, `INSERT INTO groups (name, cost_centre) VALUES ('Technology', 'CC-2') RETURNING id::text`), f.row(t, `INSERT INTO groups (name, cost_centre) VALUES ('Quant', 'CC-1') RETURNING id::text`)
	f.exec(t, `INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`, f.quant, f.tech)
	f.exec(t, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, f.tech, f.daveID)
	f.exec(t, `INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json)
		SELECT id, 'user', $1, '{"type":"cost_centres","values":["CC-1"]}' FROM roles WHERE name = 'finance'`, userID(t, pool, "Erin Evans"))
	f.hour(t, "2026-12-10 09:00Z", f.aliceID, f.quant, "CC-1", "risk")
	f.hour(t, "2026-12-10 10:00Z", f.aliceID, f.quant, "CC-1", "risk")
	f.hour(t, "2026-12-10 09:00Z", f.daveID, f.tech, "CC-2", "=cmd")
	f.hour(t, "2026-12-11 09:00Z", f.daveID, f.tech, "CC-2", "=cmd")
	f.exec(t, `INSERT INTO usage_rates (effective_from, currency, basis, per_vcpu_hour_running, per_gb_ram_hour_running, per_gb_day_disk, per_gb_day_snapshot,
		per_gb_day_archive, per_gb_day_backup, per_gb_egress, per_windows_vm_hour, per_ai_request_json, per_gpu_hour_json)
		VALUES ('2026-01-01Z', 'GBP', 'allocated', 0.05, 0.01, 0, 0, 0, 0, 0, 0, '{}', '{}')`) // £0.28 an hour
	return f
}

func (f *usageFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (f *usageFixture) row(t *testing.T, sql string, args ...any) (out string) {
	t.Helper()
	if err := f.pool.QueryRow(t.Context(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (f *usageFixture) hour(t *testing.T, at, user, group, centre, name string) {
	t.Helper()
	f.exec(t, `INSERT INTO usage_hourly (igloo_id, hour, user_id, billing_group_id, cost_centre, igloo_name, template_id, cpu_core_hours_alloc, cpu_core_hours_used,
		mem_gb_hours_alloc, mem_gb_hours_used, disk_gb_hours_rootfs, disk_gb_hours_snapshots, disk_gb_hours_archive, disk_gb_hours_backup, disk_gb_hours_published,
		egress_gb, data_gb, ai_gb, site_requests, site_gb, job_hours, windows_vm_hours)
		VALUES (md5($5)::uuid, $1::text::timestamptz, $2, $3, $4, $5, 'base', 4, 1, 8, 2, 20, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)`, at, user, group, centre, name)
}

const december = "&from=2026-12-01&to=2026-12-31"

func TestUsageShowsEachPersonWhatTheyMaySee(t *testing.T) {
	f := usageServer(t)
	for _, c := range []struct {
		name   string
		who    *http.Cookie
		query  string
		status int
		want   []string
		total  float64
	}{
		{"Alice's own", f.alice, "group_by=user", 200, []string{f.aliceID}, 0.56},
		{"Alice's groups, of which she owns none", f.alice, "group_by=user&scope=groups", 403, nil, 0},
		{"everyone's for Alice", f.alice, "group_by=user&scope=all", 403, nil, 0},
		{"Alice asking for Dave", f.alice, "group_by=user&user=" + f.daveID, 200, nil, 0},
		{"the owner's groups, with the one below", f.dave, "group_by=group&scope=groups", 200, []string{f.tech, f.quant}, 1.12},
		{"everyone's for a group owner", f.dave, "group_by=user&scope=all", 403, nil, 0},
		{"finance for one cost centre", f.erin, "group_by=cost_centre&scope=all", 200, []string{"CC-1"}, 0.56},
		{"an administrator", f.carol, "group_by=month&scope=all", 200, []string{"2026-12"}, 1.12},
		{"a filter", f.carol, "group_by=igloo&scope=all&cost_centre=CC-2", 200, []string{f.row(t, `SELECT md5('=cmd')::uuid::text`)}, 0.56},
		{"one day", f.carol, "group_by=day&scope=all&user=" + f.daveID, 200, []string{"2026-12-10", "2026-12-11"}, 0.56},
	} {
		rec := call(f.s, http.MethodGet, "/api/usage?"+c.query+december, c.who)
		if rec.Code != c.status {
			t.Errorf("%s = %d %s", c.name, rec.Code, rec.Body)
			continue
		}
		if c.status != 200 {
			continue
		}
		got := decode[UsageReport](t, rec)
		var keys []string
		total := 0.0
		for _, r := range got.Rows {
			keys = append(keys, r.Key)
			total += r.Cost.Total
		}
		slices.Sort(keys)
		slices.Sort(c.want)
		if !slices.Equal(keys, c.want) || fmt.Sprintf("%.2f", total) != fmt.Sprintf("%.2f", c.total) {
			t.Errorf("%s: %v costing %.2f, want %v costing %.2f", c.name, keys, total, c.want, c.total)
		}
	}
	if got := decode[UsageReport](t, call(f.s, http.MethodGet, "/api/usage", f.dave)); string(got.GroupBy) != "month" || got.From.String() != "2026-12-01" || got.To.String() != "2026-12-22" ||
		len(got.Scopes) != 2 || got.Scopes[1] != "groups" {
		t.Errorf("by default: %+v", got)
	}
	for _, q := range []string{"group_by=colour", "scope=ours", "from=2026-12-02&to=2026-12-01", "from=2020-01-01&to=2026-12-01"} {
		if rec := call(f.s, http.MethodGet, "/api/usage?"+q, f.carol); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", q, rec.Code, rec.Body)
		}
	}
	if rec := call(f.s, http.MethodGet, "/api/usage"); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
}

func TestUsageExportsAsCSV(t *testing.T) {
	f := usageServer(t)
	rec := call(f.s, http.MethodGet, "/api/usage/export?scope=all"+december, f.carol)
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if rec.Code != 200 || len(lines) != 3 || !strings.HasPrefix(lines[0], "month,cost_centre,user_id,user,currency,igloos,") ||
		!strings.HasPrefix(lines[1], "2026-12,CC-1,"+f.aliceID+",Alice Adams,GBP,1,") || !strings.HasSuffix(lines[1], ",0.56") {
		t.Errorf("monthly = %d\n%s", rec.Code, rec.Body)
	}
	if d := rec.Header().Get("Content-Disposition"); !strings.Contains(d, `filename="iglu-usage-month-2026-12-01-to-2026-12-31.csv"`) {
		t.Errorf("file name: %s", d)
	}
	rec = call(f.s, http.MethodGet, "/api/usage/export?detail=hour&scope=all"+december, f.carol)
	lines = strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if rec.Code != 200 || len(lines) != 5 || !strings.HasPrefix(lines[1], "2026-12-10T09:00:00Z,") || !strings.Contains(rec.Body.String(), ",'=cmd,") {
		t.Errorf("hourly = %d\n%s", rec.Code, rec.Body)
	}
	if rec := call(f.s, http.MethodGet, "/api/usage/export?detail=hour&scope=all"+december, f.alice); rec.Code != http.StatusForbidden {
		t.Errorf("Alice exporting everyone's = %d", rec.Code)
	}
	if n := f.row(t, `SELECT count(*)::text FROM audit_events WHERE action = 'usage.export' AND details_json->>'scope' = 'all'`); n != "2" {
		t.Errorf("%s exports audited, want 2", n)
	}
}

func TestTheChargebackHasAStatementPerCostCentre(t *testing.T) {
	f := usageServer(t)
	rec := call(f.s, http.MethodGet, "/api/admin/chargeback?month=2026-12", f.carol)
	got := decode[Chargeback](t, rec)
	if rec.Code != 200 || got.Complete || len(got.Rates) != 1 || len(got.Statements) != 2 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if st := got.Statements[0]; st.CostCentre != "CC-1" || st.Currency != "GBP" || len(st.Lines) != 1 || st.Lines[0].Name != "Alice Adams" || st.Total.Total != 0.56 || st.Total.Cpu != 0.4 {
		t.Errorf("statement %+v", st)
	}
	if got := decode[Chargeback](t, call(f.s, http.MethodGet, "/api/admin/chargeback?month=2026-12", f.erin)); len(got.Statements) != 1 || got.Statements[0].CostCentre != "CC-1" {
		t.Errorf("finance for CC-1 reads %+v", got.Statements)
	}
	if rec := call(f.s, http.MethodGet, "/api/admin/chargeback?month=2026-12", f.dave); rec.Code != http.StatusForbidden {
		t.Errorf("a group owner = %d", rec.Code)
	}
	if rec := call(f.s, http.MethodGet, "/api/admin/chargeback?month=2026-13", f.carol); rec.Code != http.StatusBadRequest {
		t.Errorf("no such month = %d", rec.Code)
	}
	f.exec(t, `UPDATE users SET display_name = '<b>Alice</b>' WHERE id = $1`, f.aliceID)
	rec = call(f.s, http.MethodGet, "/api/admin/chargeback?format=html&month=2026-12&cost_centre=CC-1", f.carol)
	if page := rec.Body.String(); rec.Code != 200 || !strings.Contains(page, "£0.56") || !strings.Contains(page, "December 2026") || strings.Contains(page, "<b>Alice") || strings.Contains(page, "CC-2") {
		t.Errorf("page = %d %s", rec.Code, page)
	}
}

const newRates = `{"currency":"GBP","basis":"used","per_vcpu_hour_running":0.1,"per_ai_request":{"anthropic":0.01}`

func TestRatesGoThroughChangeApproval(t *testing.T) {
	f := usageServer(t)
	const path = "/api/admin/usage-rates"
	if rec := send(f.s, http.MethodPost, path, newRates+`}`, f.alice); rec.Code != http.StatusForbidden {
		t.Errorf("Alice sets rates = %d", rec.Code)
	}
	// Bootstrap mode: applied at once, and still a change request.
	rec := send(f.s, http.MethodPost, path, newRates+`,"effective_from":"2027-01-01T00:00:00Z"}`, f.carol)
	got := decode[UsageRates](t, rec)
	if rec.Code != http.StatusCreated || got.InForce || got.PerVcpuHourRunning == nil || *got.PerVcpuHourRunning != 0.1 || !got.EffectiveFrom.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	list := decode[ListUsageRates200JSONResponse](t, call(f.s, http.MethodGet, path, f.carol)).Rates
	if len(list) != 2 || list[0].InForce || !list[1].InForce || list[0].CreatedBy == nil || list[0].ChangeRequest == nil {
		t.Errorf("list = %+v", list)
	}
	if rec := send(f.s, http.MethodPost, path, newRates+`,"effective_from":"2027-01-01T00:00:00Z"}`, f.carol); rec.Code != http.StatusConflict {
		t.Errorf("twice from the same hour = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodPost, path, strings.Replace(newRates, "0.1", "-1", 1)+`}`, f.carol); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "per_vcpu_hour_running") {
		t.Errorf("a negative price = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodDelete, path+"/"+list[1].Id.String(), "", f.carol); rec.Code != http.StatusConflict {
		t.Errorf("removing rates in force = %d %s", rec.Code, rec.Body)
	}
	if rec := send(f.s, http.MethodDelete, path+"/"+list[0].Id.String(), "", f.carol); rec.Code != http.StatusNoContent {
		t.Errorf("removing later rates = %d %s", rec.Code, rec.Body)
	}
	if n := f.row(t, `SELECT string_agg(action, ' ' ORDER BY id) FROM audit_events WHERE action LIKE 'usage_rates.%'`); n != "usage_rates.add usage_rates.remove" {
		t.Errorf("audited: %s", n)
	}

	// With a second approver the change waits, and one approved after the date
	// it names begins with the next full hour.
	f.exec(t, `INSERT INTO role_assignments (role_id, principal_type, principal_id, scope_json) SELECT id, 'user', $1, '{"type":"global"}' FROM roles WHERE name = 'approver'`, f.daveID)
	rec = propose(f.s, http.MethodPost, path, newRates+`,"effective_from":"2026-12-22T12:00:00Z"}`, "New year prices", f.carol)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("with an approver = %d %s", rec.Code, rec.Body)
	}
	f.now = f.now.AddDate(0, 0, 1)
	id := decode[proposed](t, rec).ChangeRequest.Id.String()
	if rec := send(f.s, http.MethodPost, "/api/admin/change-requests/"+url.PathEscape(id)+"/approve", `{"comment":"agreed"}`, f.dave); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if from := f.row(t, `SELECT max(effective_from)::text FROM usage_rates`); !strings.HasPrefix(from, "2026-12-23 10:00:00") {
		t.Errorf("rates approved late begin %s", from)
	}
}

// A reviewer sees what each person's igloos cost this quarter (spec §13.3).
func TestAReviewerSeesWhatAPersonCostThisQuarter(t *testing.T) {
	f := usageServer(t)
	f.exec(t, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, f.tech, f.aliceID)
	f.exec(t, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, f.tech, userID(t, f.pool, "Erin Evans"))
	f.hour(t, "2026-09-10 09:00Z", f.aliceID, f.quant, "CC-1", "risk") // last quarter
	c, err := f.s.reviews.Create(t.Context(), accessreviews.Draft{Name: "Q4", GroupIDs: []string{f.tech}, ReviewerRule: "group_owners", Cadence: "one_off",
		StartAt: time.Now().Add(-time.Minute), DueAt: time.Now().AddDate(0, 0, 14), AutoAction: "keep"}, f.daveID)
	if err != nil {
		t.Fatal(err)
	}
	costs := func(items []AccessReviewItem) string {
		out := ""
		for _, i := range items {
			if i.CostThisQuarter == nil {
				out += *i.UserName + " unknown; "
				continue
			}
			out += fmt.Sprintf("%s %v; ", *i.UserName, *i.CostThisQuarter)
		}
		return out
	}
	mine := decode[ListMyReviews200JSONResponse](t, call(f.s, http.MethodGet, "/api/reviews/mine", f.dave)).Items
	if got := costs(mine); got != "Alice Adams [{0.56 GBP}]; Erin Evans []; " {
		t.Errorf("Dave sees %q", got)
	}
	got, err := f.s.GetAccessReview(t.Context(), GetAccessReviewRequestObject{Id: mustUUID(c.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if got := costs(got.(GetAccessReview200JSONResponse).Items); got != "Alice Adams [{0.56 GBP}]; Erin Evans []; " {
		t.Errorf("the campaign shows %q", got)
	}
	f.exec(t, `DELETE FROM usage_rates`)
	if got := costs(decode[ListMyReviews200JSONResponse](t, call(f.s, http.MethodGet, "/api/reviews/mine", f.dave)).Items); got != "Alice Adams unknown; Erin Evans unknown; " {
		t.Errorf("without rates Dave sees %q", got)
	}
}
