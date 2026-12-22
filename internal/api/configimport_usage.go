package api

import (
	"net/http"
	"reflect"
	"time"

	"github.com/mchrisgm/iglu-code/internal/configio"
)

// groupBudget sets a group's budget as its file has it. A file from before
// budgets travelled, or a merge that brings none, leaves it.
func (im *importer) groupBudget(path, id string, f *configio.GroupFile, replace bool) error {
	if f.Budget == nil || im.s.metering == nil {
		return nil
	}
	now, err := im.s.metering.Budget(im.ctx, id)
	if err != nil {
		return err
	}
	want := *f.Budget
	if reflect.DeepEqual(want, configio.GroupBudget{Amount: now.Amount, AlertThresholds: now.Thresholds}) || !replace && want.Amount == nil {
		return nil
	}
	_, err = im.call(path, "PutBudget", http.MethodPut, "/api/admin/budgets/"+id, PutBudgetJSONBody{Amount: want.Amount, AlertThresholds: &want.AlertThresholds, Version: now.Version})
	return err
}

// usageRates adds the bundle's rates. Its ones in force begin with the next
// full hour, since what an hour cost is never rewritten; ones to come replace
// what is set to begin then.
func (im *importer) usageRates(objects []configio.Object) error {
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		if im.s.metering == nil {
			return &stepRefused{o.Path, "Usage metering is not available."}
		}
		f := o.Value.(*configio.RatesFile)
		if f.From != nil && !f.From.After(im.s.metering.Now()) {
			return &stepRefused{o.Path, "These rates were to begin at " + f.From.UTC().Format("15:04 on 2 January 2006") + " UTC, which has passed. Leave them out, and set them again if they still hold."}
		}
		if action != ImportResultAppliedActionCreate {
			action = ImportResultAppliedActionUpdate // one set of rates holds at a time
			if err := im.dropRates(o.Path, f.From); err != nil {
				return err
			}
		}
		if _, err := im.call(o.Path, "AddUsageRates", http.MethodPost, "/api/admin/usage-rates", UsageRatesDraft{EffectiveFrom: f.From, Currency: f.Currency,
			Basis: UsageRatesDraftBasis(f.Basis), PerVcpuHourRunning: &f.PerVCPUHour, PerGbRamHourRunning: &f.PerRAMGBHour, PerGbDayDisk: &f.PerGBDayDisk,
			PerGbDaySnapshot: &f.PerGBDaySnapshot, PerGbDayArchive: &f.PerGBDayArchive, PerGbDayBackup: &f.PerGBDayBackup, PerGbEgress: &f.PerGBEgress,
			PerWindowsVmHour: &f.PerWindowsVMHour, PerAiRequest: &f.PerAIRequest, PerGpuHour: &f.PerGPUHour}); err != nil {
			return err
		}
		im.note(o.Path, action)
	}
	return nil
}

// dropRates removes the rates set to begin at from, if any.
func (im *importer) dropRates(path string, from *time.Time) error {
	if from == nil {
		return nil
	}
	all, err := im.s.metering.AllRates(im.ctx)
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.EffectiveFrom.Equal(*from) {
			_, err := im.call(path, "RemoveUsageRates", http.MethodDelete, "/api/admin/usage-rates/"+r.ID, nil)
			return err
		}
	}
	return nil
}
