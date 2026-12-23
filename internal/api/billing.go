package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/metering"
)

var errBillingGroup = refused{status: http.StatusUnprocessableEntity, body: Error{Error: "billing_group",
	Message: "You cannot bill an igloo to that team. Pick one of the teams the dialog offers."}}

// billingChoices is the group user's new igloos are billed to and, where
// usage.allow_billing_group_choice lets them pick, the teams they are in
// (spec §14.2).
func (s *Server) billingChoices(ctx context.Context, user string, ents map[string]entitlements.Field) (BillingChoices, error) {
	out := BillingChoices{Groups: []NamedRef{}}
	def, err := s.billingFor(ctx, user, ents)
	if err != nil || s.quotas == nil {
		return out, err
	}
	var choose bool
	if err := s.settings.Decode("usage.allow_billing_group_choice", &choose); err != nil {
		return out, err
	}
	all, err := s.quotas.BillingChoices(ctx, user)
	for _, g := range all {
		ref := NamedRef{Id: g.ID.Bytes, Name: g.Name}
		if g.ID.String() == def {
			out.Default = &ref
		}
		if choose && (!g.IsBuiltin || g.ID.String() == def) {
			out.Groups = append(out.Groups, ref)
		}
	}
	return out, err
}

// pickBilling is the group an igloo of user's is billed to: the one asked
// for, when they may pick it, or the default when asked is empty.
func (s *Server) pickBilling(ctx context.Context, user string, ents map[string]entitlements.Field, asked string) (string, *refused, error) {
	if asked == "" {
		group, err := s.billingFor(ctx, user, ents)
		return group, nil, err
	}
	may, err := s.billingChoices(ctx, user, ents)
	if err != nil {
		return "", nil, err
	}
	is := func(g NamedRef) bool { return g.Id.String() == asked }
	if may.Default != nil && is(*may.Default) || slices.ContainsFunc(may.Groups, is) {
		return asked, nil, nil
	}
	return "", &errBillingGroup, nil
}

func text(id *openapi_types.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// costAndBudgets is what the dialog shows under the size: the cost of a
// month at today's rates, and how the budgets of its group and those above
// stand (spec §14.3, §6).
func (s *Server) costAndBudgets(ctx context.Context, owner, group, kind string, settings map[string]json.RawMessage) (*CostEstimate, *[]BudgetStatus, error) {
	if s.metering == nil {
		return nil, nil, nil
	}
	size := metering.Size{Cores: settingInt(settings, "igloos.cores"), MemoryMB: settingInt(settings, "igloos.memory_mb"), DiskGB: settingInt(settings, "igloos.disk_gb"), Windows: kind == igloos.KindWindowsVM}
	size.GPU, size.GPUs = igloos.PricedGPU(settings)
	e, err := s.metering.Estimate(ctx, size)
	if err != nil {
		return nil, nil, err
	}
	var cost *CostEstimate
	if e != nil {
		cost = &CostEstimate{Monthly: e.Monthly, Currency: e.Currency, HoursPerDay: e.HoursPerDay, Days: e.Days}
	}
	var at pgtype.UUID
	budgets := []BudgetStatus{}
	if at.Scan(group) == nil {
		st, err := s.metering.Statuses(ctx, owner, at)
		if err != nil {
			return nil, nil, err
		}
		budgets = budgetStatuses(st)
	}
	return cost, &budgets, nil
}

func settingInt(settings map[string]json.RawMessage, key string) (n int) {
	_ = json.Unmarshal(settings[key], &n) // validated already; nothing counts as none
	return n
}
