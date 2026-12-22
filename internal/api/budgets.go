package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/metering"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

func (r refused) VisitListBudgetsResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitGetBudgetResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitPutBudgetResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitAskBudgetTopUpResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitDecideBudgetTopUpResponse(w http.ResponseWriter) error { return r.write(w) }

// managesBudget says whether a role lets its holder set a budget and decide
// its top-ups.
func (s *Server) managesBudget(ctx context.Context, held roles.Permissions, b metering.Budget) (bool, error) {
	on, err := s.roles.GroupResource(ctx, b.Group, b.CostCentre)
	return held.Authorize("budgets.manage", on).Allowed, err
}

// ListBudgets lists the budgets the caller's role reaches (spec §14.4).
func (s *Server) ListBudgets(ctx context.Context, _ ListBudgetsRequestObject) (ListBudgetsResponseObject, error) {
	_, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	all, err := s.metering.Budgets(ctx)
	if err != nil {
		return nil, err
	}
	out := ListBudgets200JSONResponse{Budgets: []GroupBudget{}}
	everywhere, _, _ := held.Reach("budgets.manage")
	for _, b := range all {
		may := everywhere
		if !may {
			if may, err = s.managesBudget(ctx, held, b); err != nil {
				return nil, err
			}
		}
		if may {
			row := budgetOut(b)
			row.CanManage = true
			out.Budgets = append(out.Budgets, row)
		}
	}
	return out, nil
}

// GetBudget returns a group's budget, what is spent and its top-ups.
func (s *Server) GetBudget(ctx context.Context, request GetBudgetRequestObject) (GetBudgetResponseObject, error) {
	b, err := s.metering.Budget(ctx, request.Group.String())
	if r, ok := usageRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := s.budgetView(ctx, b)
	return GetBudget200JSONResponse(out), err
}

// budgetView is one group's budget as the caller sees it.
func (s *Server) budgetView(ctx context.Context, b metering.Budget) (GroupBudget, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return GroupBudget{}, err
	}
	out := budgetOut(b)
	topUps := make([]BudgetTopUp, len(b.TopUps))
	for i, t := range b.TopUps {
		topUps[i] = topUpOut(t, session)
	}
	out.TopUps = &topUps
	if out.CanManage, err = s.managesBudget(ctx, held, b); err != nil {
		return GroupBudget{}, err
	}
	ask := out.CanManage
	if !ask {
		if ask, err = s.owns(ctx, session, "AskBudgetTopUp", b.Group); err != nil {
			return GroupBudget{}, err
		}
	}
	out.CanAsk = &ask
	return out, nil
}

// PutBudget sets a group's budget at the version read.
func (s *Server) PutBudget(ctx context.Context, request PutBudgetRequestObject) (PutBudgetResponseObject, error) {
	session, _ := currentSession(ctx)
	in := request.Body
	d := metering.BudgetDraft{Amount: in.Amount, Version: in.Version}
	if in.AlertThresholds != nil {
		d.Thresholds = *in.AlertThresholds
	}
	b, err := s.metering.SetBudget(ctx, request.Group.String(), d, session.UserID)
	if r, ok := usageRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "budget.change", TargetType: "group", TargetID: b.Group, Outcome: audit.Success,
		Details: map[string]any{"amount": b.Amount, "alert_thresholds": b.Thresholds, "version": b.Version}})
	out, err := s.budgetView(ctx, b)
	return PutBudget200JSONResponse(out), err
}

// AskBudgetTopUp asks for more money for this month.
func (s *Server) AskBudgetTopUp(ctx context.Context, request AskBudgetTopUpRequestObject) (AskBudgetTopUpResponseObject, error) {
	session, _ := currentSession(ctx)
	group := request.Group.String()
	t, err := s.metering.AskTopUp(ctx, group, request.Body.Amount, request.Body.Reason, session.UserID)
	if r, ok := usageRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "budget.top_up_ask", TargetType: "group", TargetID: group, Outcome: audit.Success,
		Details: map[string]any{"top_up": t.ID, "month": t.Month, "amount": t.Amount, "reason": t.Reason}})
	return AskBudgetTopUp201JSONResponse(topUpOut(t, session)), nil
}

// DecideBudgetTopUp approves or rejects one.
func (s *Server) DecideBudgetTopUp(ctx context.Context, request DecideBudgetTopUpRequestObject) (DecideBudgetTopUpResponseObject, error) {
	session, _ := currentSession(ctx)
	group := request.Group.String()
	t, err := s.metering.DecideTopUp(ctx, group, request.Topup.String(), request.Body.Approve, deref(request.Body.Note), session.UserID)
	if r, ok := usageRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	action := map[bool]string{true: "budget.top_up_approve", false: "budget.top_up_reject"}[request.Body.Approve]
	s.record(ctx, audit.Event{Action: action, TargetType: "group", TargetID: group, Outcome: audit.Success,
		Details: map[string]any{"top_up": t.ID, "month": t.Month, "amount": t.Amount, "requested_by": t.RequestedBy, "note": t.Note}})
	return DecideBudgetTopUp200JSONResponse(topUpOut(t, session)), nil
}

// GetMyUsage is the Dashboard's cost this month and team budgets (spec §14.5).
func (s *Server) GetMyUsage(ctx context.Context, _ GetMyUsageRequestObject) (GetMyUsageResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetMyUsage401JSONResponse{unauthenticated}, nil
	}
	m, err := s.metering.Mine(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	return GetMyUsage200JSONResponse{Month: m.Month, MonthName: m.MonthName, Currency: m.Currency, Cost: costOut(m.Cost), Budgets: budgetStatuses(m.Budgets)}, nil
}

func budgetStatuses(all []metering.BudgetStatus) []BudgetStatus {
	out := make([]BudgetStatus, len(all))
	for i, b := range all {
		out[i] = BudgetStatus{Group: NamedRef{Id: mustUUID(b.Group), Name: b.GroupName}, MonthName: b.MonthName, Percent: b.Percent,
			State: BudgetStatusState(b.State), BlocksStarts: b.BlocksStarts}
	}
	return out
}

func budgetOut(b metering.Budget) GroupBudget {
	out := GroupBudget{Group: NamedRef{Id: mustUUID(b.Group), Name: b.GroupName}, CostCentre: b.CostCentre, Version: b.Version, Amount: b.Amount,
		AlertThresholds: b.Thresholds, Month: b.Month, Currency: b.Currency, Spent: b.Spent, ToppedUp: b.ToppedUp, Percent: b.Percent(), UsedUp: b.UsedUp(),
		Waiting: b.Waiting, UpdatedBy: someone(b.UpdatedBy, b.UpdatedByName)}
	if b.Version > 0 {
		out.UpdatedAt = &b.UpdatedAt
	}
	if b.ChangeRequest != "" {
		id := mustUUID(b.ChangeRequest)
		out.ChangeRequest = &id
	}
	return out
}

func topUpOut(t metering.TopUp, session identity.Session) BudgetTopUp {
	out := BudgetTopUp{Id: mustUUID(t.ID), Amount: t.Amount, Reason: t.Reason, Status: BudgetTopUpStatus(t.Status), RequestedAt: t.RequestedAt,
		RequestedBy: someone(t.RequestedBy, t.RequestedByName), DecidedBy: someone(t.DecidedBy, t.DecidedByName), Mine: t.RequestedBy == session.UserID}
	if !t.DecidedAt.IsZero() {
		out.DecidedAt = &t.DecidedAt
	}
	if t.Note != "" {
		out.Note = &t.Note
	}
	return out
}

// someone names a person, or nobody.
func someone(id, name string) *NamedRef {
	if id == "" {
		return nil
	}
	return &NamedRef{Id: mustUUID(id), Name: name}
}

// budgetRules is a budget view without what is spent, its top-ups or what the
// reader may do: what a version and a change request's before and after keep.
func budgetRules(view []byte, _ string) json.RawMessage {
	var one map[string]json.RawMessage
	if json.Unmarshal(view, &one) != nil {
		return nil
	}
	for _, k := range []string{"month", "spent", "topped_up", "percent", "used_up", "waiting", "can_manage", "can_ask", "top_ups"} {
		delete(one, k)
	}
	raw, _ := json.Marshal(one) // was JSON
	return raw
}
