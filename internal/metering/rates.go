package metering

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Problem is a refusal the caller can show.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "metering: " + p.Code + ": " + p.Message }

// Rates are what usage costs from an hour on (spec §14.3).
type Rates struct {
	ID            string
	EffectiveFrom time.Time
	Currency      string
	// Basis is allocated or used: what running time is charged for.
	Basis string

	PerVCPUHour, PerRAMGBHour, PerGBDayDisk, PerGBDaySnapshot, PerGBDayArchive, PerGBDayBackup, PerGBEgress, PerWindowsVMHour float64
	// PerAIRequest is by provider, PerGPUHour by model; one not named is free.
	PerAIRequest, PerGPUHour map[string]float64

	CreatedBy, CreatedByName string
	CreatedAt                time.Time
	ChangeRequest            string
}

func key(id string) (k pgtype.UUID) {
	_ = k.Scan(id) // not an id: none
	return k
}

func text(id pgtype.UUID) string {
	if !id.Valid {
		return ""
	}
	return id.String()
}

func prices(raw []byte) map[string]float64 {
	out := map[string]float64{}
	_ = json.Unmarshal(raw, &out) // our own column
	return out
}

func ratesOf(r store.UsageRate, by string) Rates {
	return Rates{ID: r.ID.String(), EffectiveFrom: r.EffectiveFrom.Time.UTC(), Currency: r.Currency, Basis: r.Basis,
		PerVCPUHour: r.PerVcpuHourRunning, PerRAMGBHour: r.PerGbRamHourRunning, PerGBDayDisk: r.PerGbDayDisk, PerGBDaySnapshot: r.PerGbDaySnapshot,
		PerGBDayArchive: r.PerGbDayArchive, PerGBDayBackup: r.PerGbDayBackup, PerGBEgress: r.PerGbEgress, PerWindowsVMHour: r.PerWindowsVmHour,
		PerAIRequest: prices(r.PerAiRequestJson), PerGPUHour: prices(r.PerGpuHourJson),
		CreatedBy: text(r.CreatedBy), CreatedByName: by, CreatedAt: r.CreatedAt.Time, ChangeRequest: text(r.ChangeRequestID)}
}

// AllRates lists every set of rates, the newest first.
func (s *Service) AllRates(ctx context.Context) ([]Rates, error) {
	return allRates(ctx, store.New(s.db))
}

func allRates(ctx context.Context, q *store.Queries) ([]Rates, error) {
	rows, err := q.ListUsageRates(ctx)
	if err != nil {
		return nil, fmt.Errorf("metering: rates: %w", err)
	}
	out := make([]Rates, len(rows))
	for i, r := range rows {
		out[i] = ratesOf(r.UsageRate, r.CreatedByName)
	}
	return out, nil
}

// RatesNow are the rates in force, or nil before the first.
func (s *Service) RatesNow(ctx context.Context) (*Rates, error) {
	all, err := s.AllRates(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		if !r.EffectiveFrom.After(s.Now()) {
			return &r, nil
		}
	}
	return nil, nil
}

const maxPrice = 1_000_000

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func (r Rates) problem() *Problem {
	if !currencyCode.MatchString(r.Currency) {
		return &Problem{"invalid", "Give the currency as three capital letters, such as GBP.", "currency"}
	}
	if r.Basis != "allocated" && r.Basis != "used" {
		return &Problem{"invalid", "Charge running time for what an igloo was given (allocated) or for what it used (used).", "basis"}
	}
	price := func(field string, v float64) *Problem {
		if v < 0 || v > maxPrice || math.IsNaN(v) {
			return &Problem{"invalid", "Give a price from 0 to 1,000,000.", field}
		}
		return nil
	}
	for _, p := range []struct {
		field string
		v     float64
	}{{"per_vcpu_hour_running", r.PerVCPUHour}, {"per_gb_ram_hour_running", r.PerRAMGBHour}, {"per_gb_day_disk", r.PerGBDayDisk},
		{"per_gb_day_snapshot", r.PerGBDaySnapshot}, {"per_gb_day_archive", r.PerGBDayArchive}, {"per_gb_day_backup", r.PerGBDayBackup},
		{"per_gb_egress", r.PerGBEgress}, {"per_windows_vm_hour", r.PerWindowsVMHour}} {
		if bad := price(p.field, p.v); bad != nil {
			return bad
		}
	}
	for field, named := range map[string]map[string]float64{"per_ai_request": r.PerAIRequest, "per_gpu_hour": r.PerGPUHour} {
		if len(named) > 200 {
			return &Problem{"invalid", "Give at most 200 prices.", field}
		}
		for name, v := range named {
			if name == "" || len(name) > 100 {
				return &Problem{"invalid", "Give each price a name of 1 to 100 characters.", field}
			}
			if bad := price(field, v); bad != nil {
				return bad
			}
		}
	}
	return nil
}

// AddRates adds a set of rates from r.EffectiveFrom on, or the next full hour.
// What an hour costs is never rewritten, so rates that would have begun
// already begin with the next hour; a change request may be approved after the
// date it asks for.
func (s *Service) AddRates(ctx context.Context, r Rates, by string) (Rates, error) {
	if p := r.problem(); p != nil {
		return Rates{}, p
	}
	if next := s.Now().UTC().Truncate(time.Hour).Add(time.Hour); r.EffectiveFrom.Before(next) {
		r.EffectiveFrom = next
	}
	if hour := r.EffectiveFrom.Truncate(time.Hour); hour.Before(r.EffectiveFrom) {
		r.EffectiveFrom = hour.Add(time.Hour)
	}
	ai, _ := json.Marshal(or(r.PerAIRequest))
	gpu, _ := json.Marshal(or(r.PerGPUHour))
	var out Rates
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockUsageRates(ctx); err != nil {
			return err
		}
		all, err := allRates(ctx, q)
		if err != nil {
			return err
		}
		if err := s.oneCurrencyAMonth(append(all, r)); err != nil {
			return err
		}
		row, err := q.InsertUsageRates(ctx, store.InsertUsageRatesParams{EffectiveFrom: at(r.EffectiveFrom), Currency: r.Currency, Basis: r.Basis,
			PerVcpuHourRunning: r.PerVCPUHour, PerGbRamHourRunning: r.PerRAMGBHour, PerGbDayDisk: r.PerGBDayDisk, PerGbDaySnapshot: r.PerGBDaySnapshot,
			PerGbDayArchive: r.PerGBDayArchive, PerGbDayBackup: r.PerGBDayBackup, PerGbEgress: r.PerGBEgress, PerWindowsVmHour: r.PerWindowsVMHour,
			PerAiRequestJson: ai, PerGpuHourJson: gpu, CreatedBy: key(by)})
		out = ratesOf(row, "")
		return err
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return Rates{}, &Problem{"conflict", "Other rates already begin then. Remove those first, or choose another time.", "effective_from"}
	}
	var p *Problem
	if err != nil && !errors.As(err, &p) {
		err = fmt.Errorf("metering: add rates: %w", err)
	}
	return out, err
}

func or(m map[string]float64) map[string]float64 {
	if m == nil {
		return map[string]float64{}
	}
	return m
}

// oneCurrencyAMonth refuses rates that would put two currencies in one month,
// where no total, budget or statement could add them up.
func (s *Service) oneCurrencyAMonth(all []Rates) error {
	zone, err := s.zone()
	if err != nil {
		return err
	}
	slices.SortFunc(all, func(a, b Rates) int { return a.EffectiveFrom.Compare(b.EffectiveFrom) })
	for i := 1; i < len(all); i++ {
		from := all[i].EffectiveFrom
		local := from.In(zone)
		first := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, zone)
		// The first hour of a month may begin some minutes into it.
		if all[i].Currency != all[i-1].Currency && from.Sub(first) >= time.Hour {
			return &Problem{"invalid", fmt.Sprintf("%s has to begin on the first of a month, so that no month mixes %s and %s.",
				all[i].Currency, all[i-1].Currency, all[i].Currency), "effective_from"}
		}
	}
	return nil
}

// RemoveRates removes rates that have not begun.
func (s *Service) RemoveRates(ctx context.Context, id string) error {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockUsageRates(ctx); err != nil {
			return err
		}
		all, err := allRates(ctx, q)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(r Rates) bool { return r.ID == id })
		if i < 0 {
			return &Problem{Code: "not_found", Message: "There are no rates with that id."}
		}
		n, err := q.DeleteUsageRates(ctx, store.DeleteUsageRatesParams{ID: key(id), Now: at(s.Now())})
		if err == nil && n == 0 {
			err = &Problem{Code: "in_force", Message: "These rates have begun, and past hours keep their price. Add new rates instead."}
		}
		if err != nil {
			return err
		}
		return s.oneCurrencyAMonth(slices.Delete(all, i, i+1))
	})
	var p *Problem
	if err != nil && !errors.As(err, &p) {
		err = fmt.Errorf("metering: remove rates: %w", err)
	}
	return err
}

// Size is what an estimate is for.
type Size struct {
	Cores, MemoryMB, DiskGB int
	GPU                     string
	GPUs                    int
	Windows                 bool
}

// Estimate is what an igloo would cost in a month, and what it assumes.
type Estimate struct {
	Monthly           float64
	Currency          string
	HoursPerDay, Days int
}

// Estimate prices a size at the rates in force, running as many hours a day
// and days a month as the settings assume, with its disk kept for 30 days
// (spec §14.3). Nil while there are no rates.
func (s *Service) Estimate(ctx context.Context, size Size) (*Estimate, error) {
	r, err := s.RatesNow(ctx)
	if err != nil || r == nil {
		return nil, err
	}
	e := Estimate{Currency: r.Currency}
	if err := errors.Join(s.settings.Decode("usage.estimate_hours_per_day", &e.HoursPerDay), s.settings.Decode("usage.estimate_days", &e.Days)); err != nil {
		return nil, err
	}
	hourly := float64(size.Cores)*r.PerVCPUHour + float64(size.MemoryMB)/1024*r.PerRAMGBHour + float64(size.GPUs)*r.PerGPUHour[size.GPU]
	if size.Windows {
		hourly += r.PerWindowsVMHour
	}
	e.Monthly = hourly*float64(e.HoursPerDay*e.Days) + float64(size.DiskGB)*30*r.PerGBDayDisk
	return &e, nil
}
