package metering

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Reach is whose usage someone may see: everyone's, or that of one person,
// of these billing groups and of these cost centres.
type Reach struct {
	Everywhere          bool
	User                string
	Groups, CostCentres []string
}

// Filter chooses the hours a report counts, from From until before To.
type Filter struct {
	From, To                                 time.Time
	Reach                                    Reach
	User, Group, Igloo, CostCentre, Template string
}

// Used is what was used.
type Used struct {
	CoreHours, CoreHoursUsed, MemoryGBHours, MemoryGBHoursUsed                    float64
	DiskGBHours, SnapshotGBHours, ArchiveGBHours, BackupGBHours, PublishedGBHours float64
	EgressGB, DataGB, AIRequests, AIGB, SiteRequests, SiteGB, JobHours            float64
	GPUHours, WindowsVMHours                                                      float64
}

// Cost is what it cost, by what it is charged for.
type Cost struct {
	CPU, Memory, Disk, Snapshots, Archive, Backups, Egress, AI, GPU, Windows, Total float64
}

// Row is one line of a report. A key has a line for each currency it was
// charged in; Currency is empty for hours before the first rates.
type Row struct {
	Key, Label, Currency string
	Igloos               int
	Used                 Used
	Cost                 Cost
}

// Groupings are what a report can add up by.
var Groupings = []string{"month", "day", "igloo", "user", "group", "cost_centre", "template"}

func (s *Service) zone() (*time.Location, error) {
	var name string
	if err := s.settings.Decode("system.display_tz", &name); err != nil {
		return nil, err
	}
	zone, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC, nil //nolint:nilerr // a zone this server does not know reads as UTC, as elsewhere
	}
	return zone, nil
}

// Month is when a month (2026-12) begins and ends in the organisation's time
// zone.
func (s *Service) Month(month string) (from, to time.Time, err error) {
	zone, err := s.zone()
	if err != nil {
		return from, to, err
	}
	if from, err = time.ParseInLocation("2006-01", month, zone); err != nil {
		return from, to, &Problem{"invalid", "Give the month as 2026-12.", "month"}
	}
	return from, from.AddDate(0, 1, 0), nil
}

// ThisMonth is the month it is in the organisation's time zone.
func (s *Service) ThisMonth() (string, error) {
	zone, err := s.zone()
	if err != nil {
		return "", err
	}
	return s.Now().In(zone).Format("2006-01"), nil
}

// Amount is money in one currency.
type Amount struct {
	Currency string
	Total    float64
}

// QuarterCosts is what each person's igloos cost since the calendar quarter
// began, for the people whose igloos cost anything; nil before the first
// rates (spec §13.3).
func (s *Service) QuarterCosts(ctx context.Context, users []string) (map[string][]Amount, error) {
	rates, err := s.RatesNow(ctx)
	if err != nil || rates == nil {
		return nil, err
	}
	zone, err := s.zone()
	if err != nil {
		return nil, err
	}
	now := s.Now().In(zone)
	quarter := time.Date(now.Year(), (now.Month()-1)/3*3+1, 1, 0, 0, 0, 0, zone)
	rows, err := store.New(s.db).CostsByUserSince(ctx, store.CostsByUserSinceParams{Users: keys(users), FromHour: at(quarter)})
	if err != nil {
		return nil, fmt.Errorf("metering: quarter costs: %w", err)
	}
	out := map[string][]Amount{}
	for _, r := range rows {
		out[r.UserID.String()] = append(out[r.UserID.String()], Amount{r.Currency, r.Total})
	}
	return out, nil
}

func maybe(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func keys(ids []string) []pgtype.UUID {
	out := make([]pgtype.UUID, len(ids))
	for i, id := range ids {
		out[i] = key(id)
	}
	return out
}

func (s *Service) report(ctx context.Context, f Filter, by string) ([]store.UsageReportRow, error) {
	zone, err := s.zone()
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.db).UsageReport(ctx, store.UsageReportParams{GroupBy: by, Tz: zone.String(), FromHour: at(f.From), ToHour: at(f.To),
		Everywhere: f.Reach.Everywhere, ReachUser: key(f.Reach.User), ReachGroups: keys(f.Reach.Groups), ReachCostCentres: append([]string{}, f.Reach.CostCentres...),
		UserID: key(f.User), GroupID: key(f.Group), IglooID: key(f.Igloo), CostCentre: maybe(f.CostCentre), TemplateID: maybe(f.Template)})
	if err != nil {
		return nil, fmt.Errorf("metering: report: %w", err)
	}
	return rows, nil
}

func (c Cost) sum() Cost {
	c.Total = c.CPU + c.Memory + c.Disk + c.Snapshots + c.Archive + c.Backups + c.Egress + c.AI + c.GPU + c.Windows
	return c
}

// pence rounds every part, so that the parts of a line and the lines of a
// statement add up to what is printed.
func (c Cost) pence() Cost {
	for _, v := range []*float64{&c.CPU, &c.Memory, &c.Disk, &c.Snapshots, &c.Archive, &c.Backups, &c.Egress, &c.AI, &c.GPU, &c.Windows} {
		*v = math.Round(*v*100) / 100
	}
	c = c.sum()
	c.Total = math.Round(c.Total*100) / 100
	return c
}

func rowOf(r store.UsageReportRow) Row {
	return Row{Key: r.Key, Label: r.Label, Currency: r.Currency, Igloos: int(r.Igloos),
		Used: Used{CoreHours: r.CoreHours, CoreHoursUsed: r.CoreHoursUsed, MemoryGBHours: r.MemoryGbHours, MemoryGBHoursUsed: r.MemoryGbHoursUsed,
			DiskGBHours: r.DiskGbHours, SnapshotGBHours: r.SnapshotGbHours, ArchiveGBHours: r.ArchiveGbHours, BackupGBHours: r.BackupGbHours,
			PublishedGBHours: r.PublishedGbHours, EgressGB: r.EgressGb, DataGB: r.DataGb, AIRequests: r.AiRequests, AIGB: r.AiGb,
			SiteRequests: r.SiteRequests, SiteGB: r.SiteGb, JobHours: r.JobHours, GPUHours: r.GpuHours, WindowsVMHours: r.WindowsVmHours},
		Cost: Cost{CPU: r.CpuCost, Memory: r.MemoryCost, Disk: r.DiskCost, Snapshots: r.SnapshotCost, Archive: r.ArchiveCost, Backups: r.BackupCost,
			Egress: r.EgressCost, AI: r.AiCost, GPU: r.GpuCost, Windows: r.WindowsCost}.sum()}
}

// Report adds up usage and cost by one of Groupings: months and days in
// order, the rest by cost, the largest first.
func (s *Service) Report(ctx context.Context, f Filter, by string) ([]Row, error) {
	if !slices.Contains(Groupings, by) {
		return nil, &Problem{"invalid", "Group by " + strings.Join(Groupings[:len(Groupings)-1], ", ") + " or template.", "group_by"}
	}
	rows, err := s.report(ctx, f, by)
	if err != nil {
		return nil, err
	}
	out := make([]Row, len(rows))
	for i, r := range rows {
		out[i] = rowOf(r)
	}
	if by != "month" && by != "day" {
		slices.SortStableFunc(out, func(a, b Row) int {
			switch {
			case a.Cost.Total > b.Cost.Total:
				return -1
			case a.Cost.Total < b.Cost.Total:
				return 1
			}
			return 0
		})
	}
	return out, nil
}

// Line is what one person's igloos cost one cost centre in one month, in
// whole pence. Its Key is the person.
type Line struct {
	Month, CostCentre string
	Row
}

// Monthly is the chargeback: a line per month, cost centre and person.
func (s *Service) Monthly(ctx context.Context, f Filter) ([]Line, error) {
	rows, err := s.report(ctx, f, "line")
	if err != nil {
		return nil, err
	}
	out := make([]Line, len(rows))
	for i, r := range rows {
		out[i] = Line{Month: r.Key[:len("2006-01")], CostCentre: r.CostCentre, Row: rowOf(r)}
		out[i].Key, out[i].Cost = text(r.UserID), out[i].Cost.pence()
	}
	slices.SortStableFunc(out, func(a, b Line) int {
		for _, d := range []int{strings.Compare(a.Month, b.Month), strings.Compare(a.CostCentre, b.CostCentre), strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label))} {
			if d != 0 {
				return d
			}
		}
		return 0
	})
	return out, nil
}

// HourRow is one hour of one igloo.
type HourRow struct {
	Hour                                                                                        time.Time
	IglooID, IglooName, TemplateID, UserID, UserName, UserEmail, GroupID, GroupName, CostCentre string
	Currency                                                                                    string
	Used                                                                                        Used
	Cost                                                                                        Cost
	AIRequests, GPUHours                                                                        map[string]float64
}

const hoursPage = 5000

// EachHour gives every hour of the filter to fn, oldest first, and stops at
// its first error. It reads a page at a time, so an export of months never
// sits whole in memory nor holds a transaction open.
func (s *Service) EachHour(ctx context.Context, f Filter, fn func(HourRow) error) error {
	p := store.UsageHoursParams{FromHour: at(f.From), ToHour: at(f.To), AfterHour: at(f.From.Add(-time.Hour)), AfterIgloo: pgtype.UUID{Valid: true},
		Everywhere: f.Reach.Everywhere, ReachUser: key(f.Reach.User), ReachGroups: keys(f.Reach.Groups), ReachCostCentres: append([]string{}, f.Reach.CostCentres...),
		UserID: key(f.User), GroupID: key(f.Group), IglooID: key(f.Igloo), CostCentre: maybe(f.CostCentre), TemplateID: maybe(f.Template), MaxRows: hoursPage}
	for {
		rows, err := store.New(s.db).UsageHours(ctx, p)
		if err != nil {
			return fmt.Errorf("metering: hours: %w", err)
		}
		for _, r := range rows {
			if err := fn(hourOf(r)); err != nil {
				return err
			}
		}
		if len(rows) < hoursPage {
			return nil
		}
		last := rows[len(rows)-1].UsageCost
		p.AfterHour, p.AfterIgloo = last.Hour, last.IglooID
	}
}

func hourOf(r store.UsageHoursRow) HourRow {
	c := r.UsageCost
	out := HourRow{Hour: c.Hour.Time.UTC(), IglooID: c.IglooID.String(), IglooName: c.IglooName, TemplateID: c.TemplateID, UserID: c.UserID.String(),
		UserName: r.UserName, UserEmail: r.UserEmail, GroupID: text(c.BillingGroupID), GroupName: r.GroupName, CostCentre: c.CostCentre, Currency: c.Currency,
		AIRequests: prices(c.AiRequestsJson), GPUHours: prices(c.GpuHoursJson),
		Used: Used{CoreHours: c.CpuCoreHoursAlloc, CoreHoursUsed: c.CpuCoreHoursUsed, MemoryGBHours: c.MemGbHoursAlloc, MemoryGBHoursUsed: c.MemGbHoursUsed,
			DiskGBHours: c.DiskGbHoursRootfs, SnapshotGBHours: c.DiskGbHoursSnapshots, ArchiveGBHours: c.DiskGbHoursArchive, BackupGBHours: c.DiskGbHoursBackup,
			PublishedGBHours: c.DiskGbHoursPublished, EgressGB: c.EgressGb, DataGB: c.DataGb, AIGB: c.AiGb, SiteRequests: float64(c.SiteRequests), SiteGB: c.SiteGb,
			JobHours: c.JobHours, WindowsVMHours: c.WindowsVmHours},
		Cost: Cost{CPU: c.CpuCost, Memory: c.MemoryCost, Disk: c.DiskCost, Snapshots: c.SnapshotCost, Archive: c.ArchiveCost, Backups: c.BackupCost,
			Egress: c.EgressCost, AI: c.AiCost, GPU: c.GpuCost, Windows: c.WindowsCost}.sum()}
	for _, n := range out.AIRequests {
		out.Used.AIRequests += n
	}
	for _, h := range out.GPUHours {
		out.Used.GPUHours += h
	}
	return out
}

// Days is the time from the beginning of the first day to the end of the last
// in the organisation's time zone. Without a first day it is this month's, and
// without a last one today.
func (s *Service) Days(first, last *time.Time) (from, to time.Time, err error) {
	zone, err := s.zone()
	if err != nil {
		return from, to, err
	}
	today := s.Now().In(zone)
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, zone) }
	from, to = time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, zone), day(today)
	if first != nil {
		from = day(*first)
	}
	if last != nil {
		to = day(*last)
	}
	to = to.AddDate(0, 0, 1)
	if !from.Before(to) || to.Sub(from) > 1101*24*time.Hour {
		return from, to, &Problem{"invalid", "Choose a last day on or after the first, and at most 1100 days in all.", "to"}
	}
	return from, to, nil
}

// Statement is what one cost centre owes for a month.
type Statement struct {
	CostCentre, Currency string
	Lines                []Line
	Total                Cost
}

// Statements is the chargeback of the filter's month, a statement per cost
// centre and currency; usage from before the first rates has no currency.
func (s *Service) Statements(ctx context.Context, f Filter) ([]Statement, error) {
	lines, err := s.Monthly(ctx, f)
	if err != nil {
		return nil, err
	}
	var out []Statement
	at := map[[2]string]int{}
	for _, l := range lines {
		k := [2]string{l.CostCentre, l.Currency}
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			out = append(out, Statement{CostCentre: l.CostCentre, Currency: l.Currency})
		}
		out[i].Lines = append(out[i].Lines, l)
		t := &out[i].Total
		c := l.Cost
		*t = Cost{CPU: t.CPU + c.CPU, Memory: t.Memory + c.Memory, Disk: t.Disk + c.Disk, Snapshots: t.Snapshots + c.Snapshots, Archive: t.Archive + c.Archive,
			Backups: t.Backups + c.Backups, Egress: t.Egress + c.Egress, AI: t.AI + c.AI, GPU: t.GPU + c.GPU, Windows: t.Windows + c.Windows}.pence()
	}
	return out, nil
}

// RatesBetween are the rates in force at any time from one moment to another,
// oldest first.
func (s *Service) RatesBetween(ctx context.Context, from, to time.Time) ([]Rates, error) {
	all, err := s.AllRates(ctx) // newest first
	if err != nil {
		return nil, err
	}
	var out []Rates
	for _, r := range all {
		if r.EffectiveFrom.Before(to) {
			out = append(out, r)
			if !r.EffectiveFrom.After(from) {
				break
			}
		}
	}
	slices.Reverse(out)
	return out, nil
}
