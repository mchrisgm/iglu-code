package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/metering"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

var usageRefusals = map[string]int{"invalid": http.StatusUnprocessableEntity, "conflict": http.StatusConflict, "in_force": http.StatusConflict,
	"stale": http.StatusConflict, "not_found": http.StatusNotFound, "no_budget": http.StatusConflict, "decided": http.StatusConflict,
	"over": http.StatusConflict, "own_request": http.StatusForbidden}

func usageRefusal(err error) (refused, bool) {
	var p *metering.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	r := refused{status: usageRefusals[p.Code], body: Error{Error: p.Code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

// badUsage is the same for a query, where a wrong value answers 400.
func badUsage(err error) (refused, bool) {
	r, ok := usageRefusal(err)
	r.status, r.body.Error = http.StatusBadRequest, "bad_request"
	return r, ok
}

func (r refused) VisitGetUsageResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitExportUsageResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitGetChargebackResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitAddUsageRatesResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitRemoveUsageRatesResponse(w http.ResponseWriter) error { return r.write(w) }

// everyonesUsage is the part of the organisation whose usage a role lets the
// session see; none at all when both lists are empty and it is not everywhere.
func (s *Server) everyonesUsage(ctx context.Context, session identity.Session) (metering.Reach, error) {
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return metering.Reach{}, err
	}
	var reach metering.Reach
	var scopes []roles.Scope
	reach.Everywhere, reach.CostCentres, scopes = held.Reach("usage.read_all")
	reach.Groups, err = s.roles.GroupsIn(ctx, scopes)
	return reach, err
}

func reaches(r metering.Reach) bool { return r.Everywhere || len(r.Groups)+len(r.CostCentres) > 0 }

// usageReach is whose usage a scope covers for the session, and the scopes it
// may ask for (spec §14.5): oneself; the groups one owns and those below them;
// what a role reaches.
func (s *Server) usageReach(ctx context.Context, session identity.Session, scope string) (metering.Reach, []string, error) {
	reach := map[string]metering.Reach{"mine": {User: session.UserID}}
	if s.groups != nil && session.AuthProvider == identity.Microsoft { // as for every right of an owner
		_, visible, err := s.groups.OwnedBy(ctx, session.UserID)
		if err != nil {
			return metering.Reach{}, nil, err
		}
		if len(visible) > 0 {
			reach["groups"] = metering.Reach{Groups: slices.Sorted(maps.Keys(visible))}
		}
	}
	all, err := s.everyonesUsage(ctx, session)
	if err != nil {
		return metering.Reach{}, nil, err
	}
	if reaches(all) {
		reach["all"] = all
	}
	var may []string
	for _, name := range []string{"mine", "groups", "all"} {
		if _, ok := reach[name]; ok {
			may = append(may, name)
		}
	}
	return reach[scope], may, nil
}

var usageScopeWhy = map[string]string{
	"groups": "You own no group, so there is no team usage to show.",
	"all":    "Denied: seeing everyone's usage needs a role with usage.read_all, such as finance.",
}

type usageQuery struct {
	scope                 *string
	from, to              *openapi_types.Date
	user, group, igloo    *openapi_types.UUID
	costCentre, templateC *string
}

// usageFilter reads the parameters both usage routes take; a refusal has the
// answer.
func (s *Server) usageFilter(ctx context.Context, q usageQuery) (f metering.Filter, scope string, scopes []string, no *refused, err error) {
	session, ok := currentSession(ctx)
	if !ok {
		return f, scope, nil, &notSignedIn, nil
	}
	scope = "mine"
	if q.scope != nil {
		scope = *q.scope
	}
	if !slices.Contains([]string{"mine", "groups", "all"}, scope) {
		return f, scope, nil, &refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Choose mine, groups or all."}}, nil
	}
	if f.Reach, scopes, err = s.usageReach(ctx, session, scope); err != nil {
		return f, scope, nil, nil, err
	}
	if !slices.Contains(scopes, scope) {
		return f, scope, nil, &refused{status: http.StatusForbidden, body: Error{Error: "forbidden", Message: usageScopeWhy[scope]}}, nil
	}
	var first, last *time.Time
	if q.from != nil {
		first = &q.from.Time
	}
	if q.to != nil {
		last = &q.to.Time
	}
	f.From, f.To, err = s.metering.Days(first, last)
	if r, ok := badUsage(err); ok {
		return f, scope, nil, &r, nil
	}
	for _, id := range []struct {
		from *openapi_types.UUID
		to   *string
	}{{q.user, &f.User}, {q.group, &f.Group}, {q.igloo, &f.Igloo}} {
		if id.from != nil {
			*id.to = id.from.String()
		}
	}
	if scope == "mine" && f.User == "" {
		f.User = session.UserID // the reach says so already; this one uses the index
	}
	if q.costCentre != nil {
		f.CostCentre = *q.costCentre
	}
	if q.templateC != nil {
		f.Template = *q.templateC
	}
	return f, scope, scopes, nil, err
}

func usedOut(u metering.Used) UsageAmounts {
	return UsageAmounts{CoreHours: u.CoreHours, CoreHoursUsed: u.CoreHoursUsed, MemoryGbHours: u.MemoryGBHours, MemoryGbHoursUsed: u.MemoryGBHoursUsed,
		DiskGbHours: u.DiskGBHours, SnapshotGbHours: u.SnapshotGBHours, ArchiveGbHours: u.ArchiveGBHours, BackupGbHours: u.BackupGBHours,
		PublishedGbHours: u.PublishedGBHours, EgressGb: u.EgressGB, DataGb: u.DataGB, AiRequests: u.AIRequests, AiGb: u.AIGB, SiteRequests: u.SiteRequests,
		SiteGb: u.SiteGB, JobHours: u.JobHours, GpuHours: u.GPUHours, WindowsVmHours: u.WindowsVMHours}
}

func costOut(c metering.Cost) UsageCost {
	return UsageCost{Cpu: c.CPU, Memory: c.Memory, Disk: c.Disk, Snapshots: c.Snapshots, Archive: c.Archive, Backups: c.Backups, Egress: c.Egress,
		Ai: c.AI, Gpu: c.GPU, Windows: c.Windows, Total: c.Total}
}

// GetUsage is what igloos used and what it cost (spec §14.5).
func (s *Server) GetUsage(ctx context.Context, request GetUsageRequestObject) (GetUsageResponseObject, error) {
	p := request.Params
	f, scope, scopes, no, err := s.usageFilter(ctx, usageQuery{(*string)(p.Scope), p.From, p.To, p.User, p.Group, p.Igloo, p.CostCentre, p.Template})
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	by := "month"
	if p.GroupBy != nil {
		by = string(*p.GroupBy)
	}
	rows, err := s.metering.Report(ctx, f, by)
	if r, ok := badUsage(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out := GetUsage200JSONResponse{Scope: UsageReportScope(scope), GroupBy: by, From: openapi_types.Date{Time: f.From},
		To: openapi_types.Date{Time: f.To.AddDate(0, 0, -1)}, Rows: make([]UsageRow, len(rows))}
	for _, may := range scopes {
		out.Scopes = append(out.Scopes, UsageReportScopes(may))
	}
	for i, r := range rows {
		out.Rows[i] = UsageRow{Key: r.Key, Label: r.Label, Currency: r.Currency, Igloos: r.Igloos, Used: usedOut(r.Used), Cost: costOut(r.Cost)}
	}
	return out, nil
}

// ExportUsage writes the same usage as CSV.
func (s *Server) ExportUsage(ctx context.Context, request ExportUsageRequestObject) (ExportUsageResponseObject, error) {
	p := request.Params
	detail := "month"
	if p.Detail != nil {
		detail = string(*p.Detail)
	}
	if detail != "month" && detail != "hour" {
		return refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Choose month or hour."}}, nil
	}
	f, scope, _, no, err := s.usageFilter(ctx, usageQuery{(*string)(p.Scope), p.From, p.To, p.User, p.Group, p.Igloo, p.CostCentre, p.Template})
	if err != nil {
		return nil, err
	}
	if no != nil {
		return *no, nil
	}
	from, to := f.From.Format(time.DateOnly), f.To.AddDate(0, 0, -1).Format(time.DateOnly)
	s.record(ctx, audit.Event{Action: "usage.export", Outcome: audit.Success, Details: map[string]any{"scope": scope, "detail": detail, "from": from, "to": to}})
	return usageExport{ctx: ctx, metering: s.metering, filter: f, detail: detail, name: "iglu-usage-" + detail + "-" + from + "-to-" + to + ".csv"}, nil
}

// usageExport writes the rows as the response streams, so months of hours
// never sit whole in memory.
type usageExport struct {
	ctx      context.Context
	metering *metering.Service
	filter   metering.Filter
	detail   string
	name     string
}

func (x usageExport) VisitExportUsageResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+x.name+`"`)
	w.WriteHeader(http.StatusOK)
	write := x.months
	if x.detail == "hour" {
		write = x.hours
	}
	if err := write(w); err != nil {
		// The status is sent; a cut-short file is all that can be done.
		slog.ErrorContext(x.ctx, "usage export stopped", "event", "usage.export_stopped", "error", err.Error())
	}
	return nil
}

var (
	usedColumns = []string{"core_hours", "core_hours_used", "memory_gb_hours", "memory_gb_hours_used", "disk_gb_hours", "snapshot_gb_hours", "archive_gb_hours",
		"backup_gb_hours", "published_gb_hours", "egress_gb", "data_gb", "ai_requests", "ai_gb", "site_requests", "site_gb", "job_hours", "gpu_hours", "windows_vm_hours"}
	costColumns = []string{"cost_cpu", "cost_memory", "cost_disk", "cost_snapshots", "cost_archive", "cost_backups", "cost_egress", "cost_ai", "cost_gpu", "cost_windows", "cost_total"}
)

func usedCells(u metering.Used) []string {
	return amounts(-1, u.CoreHours, u.CoreHoursUsed, u.MemoryGBHours, u.MemoryGBHoursUsed, u.DiskGBHours, u.SnapshotGBHours, u.ArchiveGBHours,
		u.BackupGBHours, u.PublishedGBHours, u.EgressGB, u.DataGB, u.AIRequests, u.AIGB, u.SiteRequests, u.SiteGB, u.JobHours, u.GPUHours, u.WindowsVMHours)
}

func costCells(c metering.Cost, decimals int) []string {
	return amounts(decimals, c.CPU, c.Memory, c.Disk, c.Snapshots, c.Archive, c.Backups, c.Egress, c.AI, c.GPU, c.Windows, c.Total)
}

func amounts(decimals int, vs ...float64) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = strconv.FormatFloat(v, 'f', decimals, 64)
	}
	return out
}

func (x usageExport) months(w io.Writer) error {
	lines, err := x.metering.Monthly(x.ctx, x.filter)
	if err != nil {
		return err
	}
	c := csv.NewWriter(w)
	_ = c.Write(slices.Concat([]string{"month", "cost_centre", "user_id", "user", "currency", "igloos"}, usedColumns, costColumns)) // c.Error has it
	for _, l := range lines {
		_ = c.Write(slices.Concat([]string{l.Month, csvSafe(l.CostCentre), l.Key, csvSafe(l.Label), l.Currency, strconv.Itoa(l.Igloos)}, usedCells(l.Used), costCells(l.Cost, 2)))
	}
	c.Flush()
	return c.Error()
}

func (x usageExport) hours(w io.Writer) error {
	c := csv.NewWriter(w)
	_ = c.Write(slices.Concat([]string{"hour", "igloo_id", "igloo", "template", "user_id", "user", "user_email", "group_id", "group", "cost_centre"},
		usedColumns, []string{"ai_requests_by_provider", "gpu_hours_by_model", "currency"}, costColumns)) // c.Error has it
	err := x.metering.EachHour(x.ctx, x.filter, func(h metering.HourRow) error {
		ai, _ := json.Marshal(h.AIRequests) // numbers by name: always marshals
		gpu, _ := json.Marshal(h.GPUHours)
		return c.Write(slices.Concat([]string{h.Hour.Format(time.RFC3339), h.IglooID, csvSafe(h.IglooName), h.TemplateID, h.UserID, csvSafe(h.UserName), csvSafe(h.UserEmail),
			h.GroupID, csvSafe(h.GroupName), csvSafe(h.CostCentre)}, usedCells(h.Used), []string{string(ai), string(gpu), h.Currency}, costCells(h.Cost, 6)))
	})
	c.Flush()
	return errors.Join(err, c.Error())
}

// GetChargeback is a month's statement for each cost centre in the caller's
// reach (spec §14.5).
func (s *Server) GetChargeback(ctx context.Context, request GetChargebackRequestObject) (GetChargebackResponseObject, error) {
	p := request.Params
	html := p.Format != nil && *p.Format == "html"
	if p.Format != nil && !html && *p.Format != "json" {
		return refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Choose json or html."}}, nil
	}
	from, to, err := s.metering.Month(p.Month)
	if r, ok := badUsage(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	session, _ := currentSession(ctx)
	f := metering.Filter{From: from, To: to}
	if f.Reach, err = s.everyonesUsage(ctx, session); err != nil {
		return nil, err
	}
	if p.CostCentre != nil {
		f.CostCentre = *p.CostCentre
	}
	statements, err := s.metering.Statements(ctx, f)
	if err != nil {
		return nil, err
	}
	rates, err := s.metering.RatesBetween(ctx, from, to)
	if err != nil {
		return nil, err
	}
	out := Chargeback{Month: p.Month, Complete: !s.metering.Now().Before(to), Statements: make([]ChargebackStatement, len(statements)), Rates: ratesOut(rates, s.metering.Now())}
	for i, st := range statements {
		lines := make([]ChargebackLine, len(st.Lines))
		for j, l := range st.Lines {
			lines[j] = ChargebackLine{Name: l.Label, Igloos: l.Igloos, Used: usedOut(l.Used), Cost: costOut(l.Cost)}
			if l.Key != "" { // none for team templates
				user := mustUUID(l.Key)
				lines[j].User = &user
			}
		}
		out.Statements[i] = ChargebackStatement{CostCentre: st.CostCentre, Currency: st.Currency, Lines: lines, Total: costOut(st.Total)}
	}
	if !html {
		return GetChargeback200JSONResponse{Body: out}, nil
	}
	var page bytes.Buffer
	if err := chargebackPage.Execute(&page, chargebackView{Chargeback: out, Title: from.Format("January 2006"), At: s.metering.Now()}); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "usage.chargeback", Outcome: audit.Success, Details: map[string]any{"month": p.Month, "cost_centre": f.CostCentre}})
	name := `attachment; filename="iglu-chargeback-` + p.Month + `.html"`
	return GetChargeback200TexthtmlResponse{Body: &page, Headers: GetChargeback200ResponseHeaders{ContentDisposition: &name}, ContentLength: int64(page.Len())}, nil
}

type chargebackView struct {
	Chargeback
	Title string
	At    time.Time
}

var inEnglish = message.NewPrinter(language.BritishEnglish)

// chargebackPage is plain and self-contained so it prints, or saves as PDF,
// from any browser. html/template escapes every name.
var chargebackPage = template.Must(template.New("chargeback").Funcs(template.FuncMap{
	"day": func(t time.Time) string { return t.UTC().Format("2 January 2006") }, "money": metering.Money,
	"number": func(v float64) string { return inEnglish.Sprintf("%.1f", v) },
	"plus": func(vs ...float64) (sum float64) {
		for _, v := range vs {
			sum += v
		}
		return sum
	},
	"price": func(currency string, v *float64) string {
		if v == nil {
			return "free"
		}
		return currency + " " + strconv.FormatFloat(*v, 'f', -1, 64)
	},
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Chargeback for {{.Title}}</title>
<style>
@page { size: A4 landscape; margin: 14mm; }
body { font: 10pt/1.45 system-ui, sans-serif; color: #0b1b2e; margin: 0 auto; max-width: 75rem; padding: 1.5rem; }
h1 { font-size: 16pt; margin: 0 0 .25rem; }
h2 { font-size: 11pt; margin: 1.5rem 0 .5rem; }
p.meta { color: #3d4f63; margin: 0 0 1rem; }
section + section { break-before: page; margin-top: 3rem; }
table { border-collapse: collapse; width: 100%; }
th, td { text-align: right; padding: .3rem .5rem; border-bottom: 1px solid #c9d3de; font-variant-numeric: tabular-nums; }
th:first-child, td:first-child { text-align: left; }
tfoot td, tfoot th { border-top: 2px solid #0b1b2e; font-weight: 600; }
tr { break-inside: avoid; }
</style>
</head>
<body>
{{$v := .}}{{range .Statements}}{{$c := .Currency}}<section>
<h1>Cost centre {{.CostCentre}}</h1>
<p class="meta">Iglu chargeback for {{$v.Title}}{{if not $v.Complete}}, a month that is not over yet{{end}}. Made {{day $v.At}}.</p>
{{if $c}}<table>
<thead><tr><th scope="col">Person</th><th scope="col">Igloos</th><th scope="col">Core hours</th><th scope="col">Cores</th><th scope="col">Memory</th><th scope="col">Disk</th><th scope="col">Save points, archives, backups</th><th scope="col">Network</th><th scope="col">AI</th><th scope="col">GPU</th><th scope="col">Windows</th><th scope="col">Total</th></tr></thead>
<tbody>{{range .Lines}}<tr><td>{{or .Name "Deleted account"}}</td><td>{{.Igloos}}</td><td>{{number .Used.CoreHours}}</td><td>{{money $c .Cost.Cpu}}</td><td>{{money $c .Cost.Memory}}</td><td>{{money $c .Cost.Disk}}</td><td>{{money $c (plus .Cost.Snapshots .Cost.Archive .Cost.Backups)}}</td><td>{{money $c .Cost.Egress}}</td><td>{{money $c .Cost.Ai}}</td><td>{{money $c .Cost.Gpu}}</td><td>{{money $c .Cost.Windows}}</td><td>{{money $c .Cost.Total}}</td></tr>{{end}}</tbody>
<tfoot><tr><th scope="row">Total</th><td></td><td></td><td>{{money $c .Total.Cpu}}</td><td>{{money $c .Total.Memory}}</td><td>{{money $c .Total.Disk}}</td><td>{{money $c (plus .Total.Snapshots .Total.Archive .Total.Backups)}}</td><td>{{money $c .Total.Egress}}</td><td>{{money $c .Total.Ai}}</td><td>{{money $c .Total.Gpu}}</td><td>{{money $c .Total.Windows}}</td><td>{{money $c .Total.Total}}</td></tr></tfoot>
</table>{{else}}<table>
<thead><tr><th scope="col">Person</th><th scope="col">Igloos</th><th scope="col">Core hours</th></tr></thead>
<tbody>{{range .Lines}}<tr><td>{{or .Name "Deleted account"}}</td><td>{{.Igloos}}</td><td>{{number .Used.CoreHours}}</td></tr>{{end}}</tbody>
</table>
<p>This usage is from before the first rates, so it has no price.</p>{{end}}
</section>
{{else}}<h1>Chargeback for {{.Title}}</h1>
<p>Nothing was used.</p>
{{end}}{{if .Rates}}<h2>Rates</h2>
<table>
<thead><tr><th scope="col">From</th><th scope="col">Running time by</th><th scope="col">Core hour</th><th scope="col">GB memory hour</th><th scope="col">GB disk day</th><th scope="col">GB save point day</th><th scope="col">GB archive day</th><th scope="col">GB backup day</th><th scope="col">GB network</th><th scope="col">Windows hour</th></tr></thead>
<tbody>{{range .Rates}}{{$c := .Currency}}<tr><td>{{day .EffectiveFrom}}</td><td>what was {{.Basis}}</td><td>{{price $c .PerVcpuHourRunning}}</td><td>{{price $c .PerGbRamHourRunning}}</td><td>{{price $c .PerGbDayDisk}}</td><td>{{price $c .PerGbDaySnapshot}}</td><td>{{price $c .PerGbDayArchive}}</td><td>{{price $c .PerGbDayBackup}}</td><td>{{price $c .PerGbEgress}}</td><td>{{price $c .PerWindowsVmHour}}</td></tr>{{end}}</tbody>
</table>{{end}}
</body>
</html>
`))

func ratesOut(all []metering.Rates, now time.Time) []UsageRates {
	out := make([]UsageRates, len(all))
	var newest *UsageRates // that has begun: the ones in force
	for i, r := range all {
		out[i] = UsageRates{Id: mustUUID(r.ID), EffectiveFrom: r.EffectiveFrom, Currency: r.Currency, Basis: UsageRatesBasis(r.Basis), CreatedAt: r.CreatedAt,
			PerVcpuHourRunning: &r.PerVCPUHour, PerGbRamHourRunning: &r.PerRAMGBHour, PerGbDayDisk: &r.PerGBDayDisk, PerGbDaySnapshot: &r.PerGBDaySnapshot,
			PerGbDayArchive: &r.PerGBDayArchive, PerGbDayBackup: &r.PerGBDayBackup, PerGbEgress: &r.PerGBEgress, PerWindowsVmHour: &r.PerWindowsVMHour,
			PerAiRequest: &r.PerAIRequest, PerGpuHour: &r.PerGPUHour}
		out[i].CreatedBy = someone(r.CreatedBy, r.CreatedByName)
		if r.ChangeRequest != "" {
			id := mustUUID(r.ChangeRequest)
			out[i].ChangeRequest = &id
		}
		if !r.EffectiveFrom.After(now) && (newest == nil || r.EffectiveFrom.After(newest.EffectiveFrom)) {
			newest = &out[i]
		}
	}
	if newest != nil {
		newest.InForce = true
	}
	return out
}

// ListUsageRates lists what usage costs, by date (spec §14.3).
func (s *Server) ListUsageRates(ctx context.Context, _ ListUsageRatesRequestObject) (ListUsageRatesResponseObject, error) {
	all, err := s.metering.AllRates(ctx)
	if err != nil {
		return nil, err
	}
	return ListUsageRates200JSONResponse{Rates: ratesOut(all, s.metering.Now())}, nil
}

// AddUsageRates adds rates from a date on.
func (s *Server) AddUsageRates(ctx context.Context, request AddUsageRatesRequestObject) (AddUsageRatesResponseObject, error) {
	session, _ := currentSession(ctx)
	in := request.Body
	r := metering.Rates{Currency: in.Currency, Basis: string(in.Basis)}
	if in.EffectiveFrom != nil {
		r.EffectiveFrom = *in.EffectiveFrom
	}
	for _, p := range []struct {
		from *float64
		to   *float64
	}{{in.PerVcpuHourRunning, &r.PerVCPUHour}, {in.PerGbRamHourRunning, &r.PerRAMGBHour}, {in.PerGbDayDisk, &r.PerGBDayDisk}, {in.PerGbDaySnapshot, &r.PerGBDaySnapshot},
		{in.PerGbDayArchive, &r.PerGBDayArchive}, {in.PerGbDayBackup, &r.PerGBDayBackup}, {in.PerGbEgress, &r.PerGBEgress}, {in.PerWindowsVmHour, &r.PerWindowsVMHour}} {
		if p.from != nil {
			*p.to = *p.from
		}
	}
	if in.PerAiRequest != nil {
		r.PerAIRequest = *in.PerAiRequest
	}
	if in.PerGpuHour != nil {
		r.PerGPUHour = *in.PerGpuHour
	}
	r, err := s.metering.AddRates(ctx, r, session.UserID)
	if no, ok := usageRefusal(err); ok {
		return no, nil
	}
	if err != nil {
		return nil, err
	}
	r.CreatedByName = session.DisplayName
	s.record(ctx, audit.Event{Action: "usage_rates.add", TargetType: "usage_rates", TargetID: r.ID, Outcome: audit.Success,
		Details: map[string]any{"effective_from": r.EffectiveFrom, "currency": r.Currency}})
	return AddUsageRates201JSONResponse(ratesOut([]metering.Rates{r}, s.metering.Now())[0]), nil
}

// RemoveUsageRates removes rates that have not begun.
func (s *Server) RemoveUsageRates(ctx context.Context, request RemoveUsageRatesRequestObject) (RemoveUsageRatesResponseObject, error) {
	err := s.metering.RemoveRates(ctx, request.Id.String())
	if no, ok := usageRefusal(err); ok {
		return no, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "usage_rates.remove", TargetType: "usage_rates", TargetID: request.Id.String(), Outcome: audit.Success})
	return RemoveUsageRates204Response{}, nil
}
