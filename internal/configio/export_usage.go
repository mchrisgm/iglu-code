package configio

import (
	"context"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metering"
)

// groupBudget is a group's monthly budget (spec §14.4), in the currency of
// the rates. As with groupQuotas, a bundle that lacks it predates it.
type groupBudget struct {
	Amount          *float64 `json:"amount,omitempty" yaml:"amount,omitempty"`
	AlertThresholds []int    `json:"alert_thresholds" yaml:"alert_thresholds"`
}

// GroupBudget is a bundle's groupBudget.
type GroupBudget = groupBudget

// ratesFile is what usage costs (spec §14.3): the rates in force, without a
// date, or ones to come. Past rates are history, which imports never touch.
type ratesFile struct {
	From     *time.Time `json:"from,omitempty" yaml:"from,omitempty"`
	Currency string     `json:"currency" yaml:"currency"`
	Basis    string     `json:"basis" yaml:"basis"`

	PerVCPUHour      float64 `json:"per_vcpu_hour_running" yaml:"per_vcpu_hour_running"`
	PerRAMGBHour     float64 `json:"per_gb_ram_hour_running" yaml:"per_gb_ram_hour_running"`
	PerGBDayDisk     float64 `json:"per_gb_day_disk" yaml:"per_gb_day_disk"`
	PerGBDaySnapshot float64 `json:"per_gb_day_snapshot" yaml:"per_gb_day_snapshot"`
	PerGBDayArchive  float64 `json:"per_gb_day_archive" yaml:"per_gb_day_archive"`
	PerGBDayBackup   float64 `json:"per_gb_day_backup" yaml:"per_gb_day_backup"`
	PerGBEgress      float64 `json:"per_gb_egress" yaml:"per_gb_egress"`
	PerWindowsVMHour float64 `json:"per_windows_vm_hour" yaml:"per_windows_vm_hour"`

	PerAIRequest map[string]float64 `json:"per_ai_request" yaml:"per_ai_request"`
	PerGPUHour   map[string]float64 `json:"per_gpu_hour" yaml:"per_gpu_hour"`
}

// RatesFile is a bundle's ratesFile.
type RatesFile = ratesFile

func (e *Exporter) metering() *metering.Service {
	m := metering.New(e.Pool, e.Settings)
	m.Now = e.Now
	return m
}

func (e *Exporter) budgetOf(ctx context.Context, group string) (*groupBudget, error) {
	b, err := e.metering().Budget(ctx, group)
	if err != nil {
		return nil, err
	}
	return &groupBudget{Amount: b.Amount, AlertThresholds: b.Thresholds}, nil
}

func (e *Exporter) rateFiles(ctx context.Context) ([]file, error) {
	all, err := e.metering().AllRates(ctx) // the newest first
	if err != nil {
		return nil, err
	}
	var out []file
	for _, r := range all {
		f := &ratesFile{Currency: r.Currency, Basis: r.Basis, PerVCPUHour: r.PerVCPUHour, PerRAMGBHour: r.PerRAMGBHour, PerGBDayDisk: r.PerGBDayDisk,
			PerGBDaySnapshot: r.PerGBDaySnapshot, PerGBDayArchive: r.PerGBDayArchive, PerGBDayBackup: r.PerGBDayBackup, PerGBEgress: r.PerGBEgress,
			PerWindowsVMHour: r.PerWindowsVMHour, PerAIRequest: r.PerAIRequest, PerGPUHour: r.PerGPUHour}
		if !r.EffectiveFrom.After(e.Now()) {
			return append(out, file{kind: "usage_rates", path: "usage-rates/in-force", object: f}), nil
		}
		from := r.EffectiveFrom.UTC()
		f.From = &from
		out = append(out, file{kind: "usage_rates", path: "usage-rates/" + from.Format("2006-01-02-15"), object: f})
	}
	return out, nil
}
