package api

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/metering"
)

// A group's budget travels with the group, and rates by when they start: the
// ones in force have no date, so an import that changes them starts new ones
// and never rewrites what an hour cost (spec §13.4, §14.3).
func TestAnImportPutsBackBudgetsAndRates(t *testing.T) {
	s, pool := changeServer(t)
	s.metering = metering.New(pool, s.settings)
	carol := signIn(t, s, "microsoft", "carol") // the only approver: bootstrap mode applies at once
	ctx := t.Context()
	carolID := userID(t, pool, "Carol Clark")
	g, err := s.groups.Create(ctx, groups.Draft{Name: "Advisory", Owners: []string{carolID}})
	if err != nil {
		t.Fatal(err)
	}
	budget := 800.0
	if _, err := s.metering.SetBudget(ctx, g.ID, metering.BudgetDraft{Amount: &budget, Thresholds: []int{60, 100}}, carolID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO usage_rates (effective_from, currency, basis, per_vcpu_hour_running, per_gb_ram_hour_running, per_gb_day_disk, per_gb_day_snapshot,
		per_gb_day_archive, per_gb_day_backup, per_gb_egress, per_windows_vm_hour, per_ai_request_json, per_gpu_hour_json)
		VALUES ('2026-01-01Z', 'GBP', 'allocated', 0.05, 0.01, 0, 0, 0, 0, 0, 0, '{"claude":0.002}', '{}')`); err != nil {
		t.Fatal(err)
	}
	later := time.Now().UTC().Truncate(time.Hour).AddDate(1, 0, 0)
	if _, err := s.metering.AddRates(ctx, metering.Rates{EffectiveFrom: later, Currency: "GBP", Basis: "used", PerVCPUHour: 0.06}, carolID); err != nil {
		t.Fatal(err)
	}
	bundle := send(s, http.MethodPost, "/api/admin/export", `{"kinds":["groups","usage_rates"]}`, carol).Body.Bytes()
	check := func() map[string]string {
		t.Helper()
		v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
		got := map[string]string{}
		for _, o := range v.Objects {
			if string(o.Action) != "unchanged" {
				got[o.Path] = string(o.Action)
			}
		}
		if len(v.Problems) > 0 {
			t.Errorf("problems: %v", v.Problems)
		}
		return got
	}
	if got := check(); len(got) != 0 {
		t.Fatalf("right after the export: %v; want nothing to do", got)
	}

	// Since the export: no budget, dearer cores, and the later rates went.
	if _, err := s.metering.SetBudget(ctx, g.ID, metering.BudgetDraft{Version: 1}, carolID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM usage_rates WHERE effective_from > now()`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO usage_rates (effective_from, currency, basis, per_vcpu_hour_running, per_gb_ram_hour_running, per_gb_day_disk, per_gb_day_snapshot,
		per_gb_day_archive, per_gb_day_backup, per_gb_egress, per_windows_vm_hour, per_ai_request_json, per_gpu_hour_json)
		VALUES ('2026-02-01Z', 'GBP', 'allocated', 0.5, 0.01, 0, 0, 0, 0, 0, 0, '{}', '{}')`); err != nil {
		t.Fatal(err)
	}
	upcoming := "usage-rates/" + later.Format("2006-01-02-15")
	if got := check(); len(got) != 3 || got["groups/advisory"] != "update" || got["usage-rates/in-force"] != "update" || got[upcoming] != "create" {
		t.Fatalf("diff = %v", got)
	}
	v := decode[ImportValidation](t, upload(s, "/api/admin/import/validate", bundle, carol))
	rec := propose(s, http.MethodPost, "/api/admin/import", `{"import_id":"`+v.Id.String()+`","strategy":"overwrite","mirror":true}`, "Put them back", carol)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d %s", rec.Code, rec.Body)
	}
	b, err := s.metering.Budget(ctx, g.ID)
	if err != nil || b.Amount == nil || *b.Amount != 800 || !slices.Equal(b.Thresholds, []int{60, 100}) {
		t.Errorf("budget = %+v, %v; want £800 with alerts at 60 and 100", b, err)
	}
	all, err := s.metering.AllRates(ctx)
	if err != nil || len(all) != 4 {
		t.Fatalf("rates = %+v, %v; want the two in the past, the bundle's from the next hour, and the later ones", all, err)
	}
	if next := all[1]; next.PerVCPUHour != 0.05 || next.PerAIRequest["claude"] != 0.002 || !next.EffectiveFrom.After(time.Now()) || time.Until(next.EffectiveFrom) > time.Hour {
		t.Errorf("the bundle's rates in force came back as %+v; want them from the next full hour", next)
	}
	if !all[0].EffectiveFrom.Equal(later) || all[0].Basis != "used" || all[2].PerVCPUHour != 0.5 {
		t.Errorf("rates = %+v", all)
	}
}
