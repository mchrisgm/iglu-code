package metering

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// defaultThresholds are the percentages of a budget at which its owners and
// finance are told (spec §14.4).
var defaultThresholds = []int{50, 80, 100}

// Budget is a group's money for a month, for what is billed to it and to the
// groups below it (spec §14.4). Version 0 means it never had one.
type Budget struct {
	Group, GroupName, CostCentre string
	// Amount is per month, in the currency of the rates; nil means no budget.
	Amount     *float64
	Thresholds []int
	Version    int

	UpdatedBy, UpdatedByName string
	UpdatedAt                time.Time
	ChangeRequest            string

	// Month is this month, and MonthName its name; the rest is about it.
	Month, MonthName string
	Currency         string
	Spent, ToppedUp  float64
	// Waiting says that a top-up waits for a decision.
	Waiting bool
	// TopUps are this month's; Budgets leaves them out.
	TopUps []TopUp
}

// TopUp is more money for one month.
type TopUp struct {
	ID, Month, Reason, Status, Note                        string
	Amount                                                 float64
	RequestedBy, RequestedByName, DecidedBy, DecidedByName string
	RequestedAt, DecidedAt                                 time.Time
}

// limit is the month's money: the budget and its approved top-ups; 0 without
// a budget.
func (b Budget) limit() float64 {
	if b.Amount == nil {
		return 0
	}
	return *b.Amount + b.ToppedUp
}

// Percent is how much of the month's money is spent, rounded down, so that
// 100 means used up.
func (b Budget) Percent() int {
	if b.Amount == nil {
		return 0
	}
	return int(min(b.Spent*100/b.limit()+1e-9, 1_000_000))
}

// UsedUp says whether the month's money is spent.
func (b Budget) UsedUp() bool { return b.Amount != nil && b.Percent() >= 100 }

// BudgetDraft is a budget to set, over the version read.
type BudgetDraft struct {
	Amount     *float64
	Thresholds []int // none means the default ones
	Version    int
}

const maxBudget = 1_000_000_000

func (d *BudgetDraft) check() *Problem {
	if d.Amount != nil && (*d.Amount <= 0 || *d.Amount > maxBudget || math.IsNaN(*d.Amount)) {
		return &Problem{"invalid", "Give the budget as an amount over 0, or none for no budget.", "amount"}
	}
	if len(d.Thresholds) == 0 {
		d.Thresholds = defaultThresholds
	}
	d.Thresholds = slices.Compact(slices.Sorted(slices.Values(d.Thresholds)))
	if len(d.Thresholds) > 10 || d.Thresholds[0] < 1 || d.Thresholds[len(d.Thresholds)-1] > 200 {
		return &Problem{"invalid", "Give at most 10 alert percentages, each from 1 to 200.", "alert_thresholds"}
	}
	return nil
}

// Money writes an amount for people: £1,234.50, or CHF 1,234.50.
func Money(currency string, v float64) string {
	sign, ok := map[string]string{"GBP": "£", "EUR": "€", "USD": "$", "": ""}[currency]
	if !ok {
		sign = currency + " "
	}
	return sign + message.NewPrinter(language.BritishEnglish).Sprintf("%.2f", v)
}

func (s *Service) budgets(ctx context.Context, groups ...pgtype.UUID) ([]Budget, error) {
	month, err := s.ThisMonth()
	if err != nil {
		return nil, err
	}
	from, _, err := s.Month(month)
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.db).BudgetStatuses(ctx, store.BudgetStatusesParams{Groups: append([]pgtype.UUID{}, groups...), Month: month})
	if err != nil {
		return nil, fmt.Errorf("metering: budgets: %w", err)
	}
	var currency string
	if len(rows) > 0 {
		now, err := s.RatesNow(ctx)
		if err != nil {
			return nil, err
		}
		if now != nil {
			currency = now.Currency
		}
	}
	waiting, err := store.New(s.db).PendingTopUps(ctx, month)
	if err != nil {
		return nil, fmt.Errorf("metering: top-ups: %w", err)
	}
	out := make([]Budget, len(rows))
	for i, r := range rows {
		b := Budget{Group: r.ID.String(), GroupName: r.Name, CostCentre: r.CostCentre, Thresholds: defaultThresholds, Version: int(r.Version),
			UpdatedBy: text(r.UpdatedBy), UpdatedByName: r.UpdatedByName, UpdatedAt: r.UpdatedAt.Time, ChangeRequest: text(r.ChangeRequestID),
			Month: month, MonthName: from.Format("January"), Currency: currency, Spent: r.Spent, ToppedUp: r.ToppedUp,
			Waiting: slices.Contains(waiting, r.ID)}
		if r.Amount.Valid {
			b.Amount = &r.Amount.Float64
		}
		if r.Version > 0 {
			b.Thresholds = nil
			for _, t := range r.AlertThresholds {
				b.Thresholds = append(b.Thresholds, int(t))
			}
		}
		out[i] = b
	}
	return out, nil
}

// Budgets lists the groups with a budget, by name.
func (s *Service) Budgets(ctx context.Context) ([]Budget, error) { return s.budgets(ctx) }

// Budget is one group's, with this month's top-ups; a group without one shows
// what it spent.
func (s *Service) Budget(ctx context.Context, group string) (Budget, error) {
	k := key(group)
	k.Valid = true // no id at all would ask for every group
	found, err := s.budgets(ctx, k)
	if err != nil {
		return Budget{}, err
	}
	if len(found) == 0 {
		return Budget{}, &Problem{"not_found", "There is no group with that id.", ""}
	}
	b := found[0]
	rows, err := store.New(s.db).BudgetTopUps(ctx, store.BudgetTopUpsParams{GroupID: k, Month: b.Month})
	if err != nil {
		return Budget{}, fmt.Errorf("metering: top-ups: %w", err)
	}
	for _, r := range rows {
		t := topUpOf(r.BudgetTopup)
		t.RequestedByName, t.DecidedByName = r.RequestedByName, r.DecidedByName
		b.TopUps = append(b.TopUps, t)
	}
	return b, nil
}

func topUpOf(r store.BudgetTopup) TopUp {
	return TopUp{ID: r.ID.String(), Month: r.Month, Reason: r.Reason, Status: r.Status, Note: r.Note, Amount: r.Amount,
		RequestedBy: text(r.RequestedBy), RequestedAt: r.RequestedAt.Time, DecidedBy: text(r.DecidedBy), DecidedAt: r.DecidedAt.Time}
}

// SetBudget sets a group's budget, or takes it away.
func (s *Service) SetBudget(ctx context.Context, group string, d BudgetDraft, by string) (Budget, error) {
	if p := d.check(); p != nil {
		return Budget{}, p
	}
	if _, err := s.Budget(ctx, group); err != nil { // no such group
		return Budget{}, err
	}
	var amount pgtype.Float8
	if d.Amount != nil {
		amount = pgtype.Float8{Float64: *d.Amount, Valid: true}
	}
	thresholds := make([]int32, len(d.Thresholds))
	for i, t := range d.Thresholds {
		thresholds[i] = int32(t) //nolint:gosec // G115: 1 to 200
	}
	q := store.New(s.db)
	var n int64
	var err error
	if d.Version == 0 {
		n, err = q.InsertGroupBudget(ctx, store.InsertGroupBudgetParams{GroupID: key(group), Amount: amount, AlertThresholds: thresholds, UpdatedBy: key(by)})
	} else {
		n, err = q.UpdateGroupBudget(ctx, store.UpdateGroupBudgetParams{GroupID: key(group), Amount: amount, AlertThresholds: thresholds, UpdatedBy: key(by), Version: int32(d.Version)}) //nolint:gosec // G115: a version read from Iglu
	}
	if err != nil {
		return Budget{}, fmt.Errorf("metering: set budget: %w", err)
	}
	if n == 0 {
		return Budget{}, &Problem{"stale", "Someone changed this budget since you read it. Load it again and redo your change.", ""}
	}
	return s.Budget(ctx, group)
}

// AskTopUp asks for more money for this month; finance is told.
func (s *Service) AskTopUp(ctx context.Context, group string, amount float64, reason, by string) (TopUp, error) {
	reason = strings.TrimSpace(reason)
	if amount <= 0 || amount > maxBudget || math.IsNaN(amount) {
		return TopUp{}, &Problem{"invalid", "Give the amount to add, over 0.", "amount"}
	}
	if reason == "" || len([]rune(reason)) > 500 {
		return TopUp{}, &Problem{"invalid", "Say why, in 1 to 500 characters.", "reason"}
	}
	b, err := s.Budget(ctx, group)
	if err != nil {
		return TopUp{}, err
	}
	if b.Amount == nil {
		return TopUp{}, &Problem{"no_budget", b.GroupName + " has no budget, so there is nothing to top up.", ""}
	}
	row, err := store.New(s.db).InsertTopUp(ctx, store.InsertTopUpParams{GroupID: key(group), Month: b.Month, Amount: amount, Reason: reason, RequestedBy: key(by)})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return TopUp{}, &Problem{"conflict", "A top-up for this month is already waiting for a decision.", ""}
	}
	if err != nil {
		return TopUp{}, fmt.Errorf("metering: ask for a top-up: %w", err)
	}
	t := topUpOf(row)
	finance, err := s.Finance(ctx, group, b.CostCentre)
	if err != nil { // it waits on the budgets page all the same
		slog.ErrorContext(ctx, "who decides about a budget could not be read", "event", "budget.finance_failed", "group_id", group, "error", err.Error())
	}
	s.tell(ctx, slices.DeleteFunc(finance, func(id string) bool { return id == by }), notify.Notice{
		Kind: notify.BudgetTopUpPending, Severity: "warning", Link: budgetPage(group),
		Title: fmt.Sprintf("%s asks for %s more for %s", b.GroupName, Money(b.Currency, amount), b.MonthName), Body: reason,
	})
	return t, nil
}

// DecideTopUp approves or rejects a top-up; nobody decides their own.
func (s *Service) DecideTopUp(ctx context.Context, group, id string, approve bool, note, by string) (TopUp, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 500 {
		return TopUp{}, &Problem{"invalid", "Give the note in at most 500 characters.", "note"}
	}
	month, err := s.ThisMonth()
	if err != nil {
		return TopUp{}, err
	}
	status := map[bool]string{true: "approved", false: "rejected"}[approve]
	var t TopUp
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.LockTopUp(ctx, store.LockTopUpParams{ID: key(id), GroupID: key(group)})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return &Problem{"not_found", "There is no such top-up.", ""}
		case err != nil:
			return err
		case row.Status != "pending":
			return &Problem{"decided", "This top-up was already " + row.Status + ".", ""}
		case text(row.RequestedBy) == by:
			return &Problem{"own_request", "Someone else has to decide a top-up you asked for.", ""}
		case row.Month != month:
			return &Problem{"over", "The month this top-up was for is over.", ""}
		}
		t = topUpOf(row)
		t.Status, t.Note, t.DecidedBy, t.DecidedAt = status, note, by, s.Now()
		return q.DecideTopUp(ctx, store.DecideTopUpParams{ID: row.ID, Status: status, Note: note, DecidedBy: key(by), DecidedAt: at(t.DecidedAt)})
	})
	var p *Problem
	if errors.As(err, &p) {
		return TopUp{}, p
	}
	if err != nil {
		return TopUp{}, fmt.Errorf("metering: decide a top-up: %w", err)
	}
	b, err := s.Budget(ctx, group)
	if err != nil || t.RequestedBy == "" {
		return t, err
	}
	s.tell(ctx, []string{t.RequestedBy}, notify.Notice{
		Kind: notify.BudgetTopUpDecided, Severity: "info", Link: budgetPage(group),
		Title: fmt.Sprintf("Your top-up of %s for %s was %s", Money(b.Currency, t.Amount), b.GroupName, status), Body: note,
	})
	return t, nil
}

func budgetPage(group string) string { return "/admin/groups/" + group + "/budget" }

// tell sends a notice about something already done, so a failure is only logged.
func (s *Service) tell(ctx context.Context, users []string, n notify.Notice) {
	if _, err := s.Notices.Send(ctx, users, n); err != nil {
		slog.ErrorContext(ctx, "a budget notice could not be sent", "event", "budget.notice_failed", "kind", n.Kind, "error", err.Error())
	}
}

// used is the nearest used-up budget up a billing group's chain, if any.
func (s *Service) used(ctx context.Context, group pgtype.UUID) (*Budget, error) {
	all, err := s.Above(ctx, group)
	if err != nil {
		return nil, err
	}
	for _, b := range all {
		if b.UsedUp() {
			return &b, nil
		}
	}
	return nil, nil
}

// Above lists the budgets that igloos billed to a group count against: its
// own and those of the groups above it, the nearest first.
func (s *Service) Above(ctx context.Context, group pgtype.UUID) ([]Budget, error) {
	if !group.Valid {
		return nil, nil
	}
	ids, err := store.New(s.db).BudgetedUp(ctx, group)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	found, err := s.budgets(ctx, ids...)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(found, func(a, b Budget) int { return slices.Index(ids, key(a.Group)) - slices.Index(ids, key(b.Group)) })
	return found, nil
}

// Stop is why an igloo of owner's billed to group may not start: a budget it
// counts against is used up and the owner's policies stop there (spec §14.4).
// It is empty when it may.
func (s *Service) Stop(ctx context.Context, owner, group pgtype.UUID) (string, error) {
	b, err := s.used(ctx, group)
	if b == nil || err != nil {
		return "", err
	}
	stops, err := s.HardStop(ctx, owner.String())
	if !stops || err != nil {
		return "", err
	}
	return "Your team's budget for " + b.MonthName + " is used up. Ask your group owner.", nil
}

// BudgetStatus is how much of a team's budget is used, without the amounts:
// what its members may see. State is ok; near, past the last alert threshold
// below 100%; or used_up. BlocksStarts says that their new starts wait.
type BudgetStatus struct {
	Group, GroupName, MonthName, State string
	Percent                            int
	BlocksStarts                       bool
}

// Statuses are the budgets that igloos of owner's billed to groups count
// against, each once.
func (s *Service) Statuses(ctx context.Context, owner string, groups ...pgtype.UUID) ([]BudgetStatus, error) {
	var out []BudgetStatus
	for _, g := range groups {
		all, err := s.Above(ctx, g)
		if err != nil {
			return nil, err
		}
		for _, b := range all {
			if slices.ContainsFunc(out, func(o BudgetStatus) bool { return o.Group == b.Group }) {
				continue
			}
			st := BudgetStatus{Group: b.Group, GroupName: b.GroupName, MonthName: b.MonthName, State: "ok", Percent: b.Percent()}
			below := slices.DeleteFunc(slices.Clone(b.Thresholds), func(t int) bool { return t >= 100 })
			switch {
			case b.UsedUp():
				st.State = "used_up"
				if st.BlocksStarts, err = s.HardStop(ctx, owner); err != nil {
					return nil, err
				}
			case len(below) > 0 && st.Percent >= below[len(below)-1]:
				st.State = "near"
			}
			out = append(out, st)
		}
	}
	return out, nil
}

// Mine is what a person's igloos cost this month, and how the budgets they
// count against stand (spec §14.5).
type Mine struct {
	Month, MonthName, Currency string
	Cost                       Cost
	Budgets                    []BudgetStatus
}

// Mine reads it. The cost leaves out what was used before the first rates.
func (s *Service) Mine(ctx context.Context, user string) (Mine, error) {
	month, err := s.ThisMonth()
	if err != nil {
		return Mine{}, err
	}
	from, to, err := s.Month(month)
	if err != nil {
		return Mine{}, err
	}
	out := Mine{Month: month, MonthName: from.Format("January")}
	now, err := s.RatesNow(ctx)
	if err != nil {
		return Mine{}, err
	}
	if now != nil {
		out.Currency = now.Currency
	}
	rows, err := s.Report(ctx, Filter{From: from, To: to, Reach: Reach{User: user}, User: user}, "month") // User is for the index
	if err != nil {
		return Mine{}, err
	}
	for _, r := range rows {
		if r.Currency != "" { // one a month (D-628)
			out.Currency, out.Cost = r.Currency, r.Cost
		}
	}
	groups, err := s.BilledTo(ctx, user)
	if err != nil {
		return Mine{}, err
	}
	out.Budgets, err = s.Statuses(ctx, user, groups...)
	return out, err
}

// BilledTo lists the groups that user's igloos are billed to.
func (s *Service) BilledTo(ctx context.Context, user string) ([]pgtype.UUID, error) {
	groups, err := store.New(s.db).BillingGroupsOf(ctx, key(user))
	if err != nil {
		return nil, fmt.Errorf("metering: billing groups: %w", err)
	}
	return groups, nil
}

// Budgeted says whether igloos billed to group count against a budget.
func (s *Service) Budgeted(ctx context.Context, group pgtype.UUID) (bool, error) {
	if !group.Valid {
		return false, nil
	}
	ids, err := store.New(s.db).BudgetedUp(ctx, group)
	return len(ids) > 0, err
}

var watcher = audit.Actor{Display: "Iglu (budgets)"}

// WatchBudgets adds up what each group spent this month, and tells a group's
// owners and finance of every alert threshold its budget crossed since (spec
// §14.4): one notice for the highest, an audit event for each.
// shortcut: the whole month is added up again each time, so a start is held
// against figures a few minutes old; keep running totals if that takes long.
func (s *Service) WatchBudgets(ctx context.Context) error {
	month, err := s.ThisMonth()
	if err != nil {
		return err
	}
	from, to, err := s.Month(month)
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	if err := q.RefreshGroupSpend(ctx, store.RefreshGroupSpendParams{Month: month, FromHour: at(from), ToHour: at(to), At: at(s.Now())}); err != nil {
		return fmt.Errorf("metering: group spend: %w", err)
	}
	all, err := s.Budgets(ctx)
	if err != nil {
		return err
	}
	events, err := q.BudgetEvents(ctx, month)
	if err != nil {
		return fmt.Errorf("metering: budget events: %w", err)
	}
	var errs []error
	for _, b := range all {
		var crossed []int
		for _, t := range b.Thresholds {
			if b.Percent() >= t {
				crossed = append(crossed, t)
			}
		}
		fresh := slices.DeleteFunc(slices.Clone(crossed), func(t int) bool {
			return slices.ContainsFunc(events, func(e store.BudgetEvent) bool { return e.GroupID.String() == b.Group && int(e.Threshold) == t })
		})
		if err := s.crossed(ctx, b, crossed, fresh); err != nil {
			errs = append(errs, fmt.Errorf("metering: budget of %s: %w", b.Group, err))
		}
	}
	return errors.Join(errs...)
}

// crossed keeps which thresholds a budget has crossed, and tells of the fresh
// ones. The notice goes first: should the rest fail, the next pass finds it
// sent.
func (s *Service) crossed(ctx context.Context, b Budget, all, fresh []int) error {
	if len(fresh) > 0 {
		top := fresh[len(fresh)-1]
		people, err := s.Finance(ctx, b.Group, b.CostCentre)
		if err != nil {
			return err
		}
		owners, err := store.New(s.pool).GroupOwnerIDs(ctx, key(b.Group))
		if err != nil {
			return err
		}
		for _, o := range owners {
			people = append(people, o.String())
		}
		n := notify.Notice{Kind: notify.BudgetAlert, Severity: "warning", Link: budgetPage(b.Group),
			Title: fmt.Sprintf("%s has used %d%% of %s's budget", b.GroupName, b.Percent(), b.MonthName),
			Body:  fmt.Sprintf("%s of %s is spent.", Money(b.Currency, b.Spent), Money(b.Currency, b.limit()))}
		if b.UsedUp() {
			n.Title = fmt.Sprintf("%s has used up %s's budget", b.GroupName, b.MonthName)
			n.Body += " People whose policies stop at the budget cannot start igloos billed to it. A group owner can ask for a top-up."
		}
		once := fmt.Sprintf("budget:%s/%s/%d/%.2f", b.Group, b.Month, top, b.limit())
		if _, err := s.Notices.SendOnce(ctx, once, slices.Compact(slices.Sorted(slices.Values(people))), n); err != nil {
			return err
		}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		kept := make([]int32, len(all))
		for i, t := range all {
			kept[i] = int32(t) //nolint:gosec // G115: 1 to 200
		}
		if err := q.DeleteBudgetEvents(ctx, store.DeleteBudgetEventsParams{GroupID: key(b.Group), Month: b.Month, Crossed: kept}); err != nil {
			return err
		}
		for _, t := range fresh {
			n, err := q.InsertBudgetEvent(ctx, store.InsertBudgetEventParams{GroupID: key(b.Group), Month: b.Month, Threshold: int32(t), Spent: b.Spent, Budget: b.limit(), At: at(s.Now())}) //nolint:gosec // G115: 1 to 200
			if err != nil || n == 0 {                                                                                                                                                         // another server was first
				return err
			}
			if err := s.Audit.Record(ctx, tx, audit.Event{Actor: watcher, Action: "budget.threshold", TargetType: "group", TargetID: b.Group, Outcome: audit.Success,
				Details: map[string]any{"month": b.Month, "threshold": t, "spent": math.Round(b.Spent*100) / 100, "budget": b.limit(), "currency": b.Currency}}); err != nil {
				return err
			}
		}
		return nil
	})
}
