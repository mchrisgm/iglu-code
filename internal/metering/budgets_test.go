package metering

import (
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

type budgetFixture struct {
	*fixture
	finance, dave string // finance decides; Dave owns Quant
	stops         bool
}

// newBudgetFixture prices an hour of Alice's igloo at £3.09.
func newBudgetFixture(t *testing.T) *budgetFixture {
	f := &budgetFixture{fixture: newFixture(t), stops: true}
	f.inForce(t, "2026-12-01 00:00Z", rates())
	f.finance, f.dave = f.row(t, `INSERT INTO users (display_name) VALUES ('Fay') RETURNING id::text`), f.row(t, `INSERT INTO users (display_name) VALUES ('Dave') RETURNING id::text`)
	f.exec(t, `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, f.quant, f.dave)
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	f.svc.Audit = audit.New(f.pool, keys)
	f.svc.Notices = notify.New(f.pool)
	f.svc.Finance = func(context.Context, string, string) ([]string, error) { return []string{f.finance, f.dave}, nil }
	f.svc.HardStop = func(context.Context, string) (bool, error) { return f.stops, nil }
	return f
}

// budget gives a group a budget.
func (f *budgetFixture) budget(t *testing.T, group string, amount float64, thresholds ...int) {
	t.Helper()
	b, err := f.svc.Budget(t.Context(), group)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetBudget(t.Context(), group, BudgetDraft{Amount: &amount, Thresholds: thresholds, Version: b.Version}, f.finance); err != nil {
		t.Fatal(err)
	}
}

func (f *budgetFixture) watch(t *testing.T) {
	t.Helper()
	if err := f.svc.WatchBudgets(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func (f *budgetFixture) stop(t *testing.T, group string) string {
	t.Helper()
	msg, err := f.svc.Stop(t.Context(), key(f.owner), key(group))
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func TestABudgetWarnsOnceAtEachThreshold(t *testing.T) {
	f := newBudgetFixture(t)
	f.budget(t, f.quant, 5) // 50, 80 and 100% by default
	f.hour(t, "2026-12-10 09:00Z")
	f.watch(t)
	f.watch(t)
	titles := func() string {
		return f.row(t, `SELECT coalesce(string_agg(u.display_name || ': ' || n.title, '; ' ORDER BY n.id), '') FROM notifications n JOIN users u ON u.id = n.user_id`)
	}
	if got := titles(); got != "Dave: Quant has used 61% of December's budget; Fay: Quant has used 61% of December's budget" &&
		got != "Fay: Quant has used 61% of December's budget; Dave: Quant has used 61% of December's budget" {
		t.Errorf("at £3.09 of £5: %s", got)
	}
	f.hour(t, "2026-12-10 10:00Z") // £6.18: 80 and 100% at once
	f.watch(t)
	if n := f.num(t, `SELECT count(*) FROM notifications WHERE title = 'Quant has used up December''s budget'`); n != 2 {
		t.Errorf("past two thresholds at once: %v people told, want 2, once each: %s", n, titles())
	}
	if got := f.row(t, `SELECT string_agg(details_json->>'threshold', ' ' ORDER BY id) FROM audit_events WHERE action = 'budget.threshold'`); got != "50 80 100" {
		t.Errorf("audited thresholds: %s", got)
	}
	// Raised to £10: 50% is still crossed, the others may be crossed again.
	f.budget(t, f.quant, 10)
	f.watch(t)
	if got := f.row(t, `SELECT string_agg(threshold::text, ' ') FROM budget_events`); got != "50" {
		t.Errorf("events after the raise: %s", got)
	}
}

func TestAUsedUpBudgetStopsStarts(t *testing.T) {
	f := newBudgetFixture(t)
	top := f.row(t, `INSERT INTO groups (name) VALUES ('Technology') RETURNING id::text`)
	f.exec(t, `INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`, f.quant, top)
	f.hour(t, "2026-12-10 09:00Z")
	f.hour(t, "2026-11-30 09:00Z") // last month's does not count
	f.watch(t)
	if msg := f.stop(t, f.quant); msg != "" {
		t.Errorf("without a budget: %s", msg)
	}
	f.budget(t, top, 3) // what is billed below counts
	const used = "Your team's budget for December is used up. Ask your group owner."
	if msg := f.stop(t, f.quant); msg != used {
		t.Errorf("used up above: %q", msg)
	}
	f.stops = false
	if msg := f.stop(t, f.quant); msg != "" {
		t.Errorf("a policy that does not stop: %s", msg)
	}
	f.stops = true
	if msg, err := f.svc.Stop(t.Context(), key(f.owner), pgtype.UUID{}); msg != "" || err != nil {
		t.Errorf("billed to no group: %q %v", msg, err)
	}
	f.budget(t, top, 4) // a raise lifts it at once
	if msg := f.stop(t, f.quant); msg != "" {
		t.Errorf("after the raise: %s", msg)
	}
	f.budget(t, top, 2)
	f.now = when("2027-01-01 00:00Z")
	if msg := f.stop(t, f.quant); msg != "" {
		t.Errorf("in the new month: %s", msg)
	}
}

func TestATopUpIsDecidedByAnother(t *testing.T) {
	f := newBudgetFixture(t)
	f.hour(t, "2026-12-10 09:00Z")
	f.watch(t)
	ctx := t.Context()
	var p *Problem
	if _, err := f.svc.AskTopUp(ctx, f.quant, 2, "Year end", f.dave); !errors.As(err, &p) || p.Code != "no_budget" {
		t.Errorf("without a budget: %v", err)
	}
	f.budget(t, f.quant, 3)
	for _, bad := range []struct {
		amount float64
		reason string
	}{{0, "x"}, {-1, "x"}, {1, " "}, {1, strings.Repeat("x", 501)}} {
		if _, err := f.svc.AskTopUp(ctx, f.quant, bad.amount, bad.reason, f.dave); !errors.As(err, &p) || p.Code != "invalid" {
			t.Errorf("%v %q: %v", bad.amount, bad.reason, err)
		}
	}
	asked, err := f.svc.AskTopUp(ctx, f.quant, 2, "Year end", f.dave)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AskTopUp(ctx, f.quant, 5, "More", f.dave); !errors.As(err, &p) || p.Code != "conflict" {
		t.Errorf("a second one while the first waits: %v", err)
	}
	if n := f.num(t, `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE kind = 'budget.top_up_pending' AND u.display_name = 'Fay'`); n != 1 {
		t.Errorf("finance told %v times", n)
	}
	if n := f.num(t, `SELECT count(*) FROM notifications n JOIN users u ON u.id = n.user_id WHERE kind = 'budget.top_up_pending' AND u.display_name = 'Dave'`); n != 0 {
		t.Error("the asker was asked to decide")
	}
	if _, err := f.svc.DecideTopUp(ctx, f.quant, asked.ID, true, "", f.dave); !errors.As(err, &p) || p.Code != "own_request" {
		t.Errorf("one's own: %v", err)
	}
	if f.stop(t, f.quant) == "" {
		t.Error("a top-up that waits already counts")
	}
	if _, err := f.svc.DecideTopUp(ctx, f.quant, asked.ID, true, "Agreed", f.finance); err != nil {
		t.Fatal(err)
	}
	if msg := f.stop(t, f.quant); msg != "" {
		t.Errorf("after the top-up: %s", msg)
	}
	if _, err := f.svc.DecideTopUp(ctx, f.quant, asked.ID, false, "", f.finance); !errors.As(err, &p) || p.Code != "decided" {
		t.Errorf("deciding twice: %v", err)
	}
	b, err := f.svc.Budget(ctx, f.quant)
	if err != nil || b.ToppedUp != 2 || len(b.TopUps) != 1 || b.TopUps[0].Status != "approved" || !near(b.Spent, 3.09) || b.Percent() != 61 {
		t.Errorf("%+v %v", b, err)
	}

	// It is for one month, and waits no longer than it.
	late, err := f.svc.AskTopUp(ctx, f.quant, 9, "Late", f.dave)
	if err != nil {
		t.Fatal(err)
	}
	f.now = when("2027-01-02 09:00Z")
	if _, err := f.svc.DecideTopUp(ctx, f.quant, late.ID, true, "", f.finance); !errors.As(err, &p) || p.Code != "over" {
		t.Errorf("last month's: %v", err)
	}
	if b, err := f.svc.Budget(ctx, f.quant); err != nil || b.ToppedUp != 0 || b.Spent != 0 {
		t.Errorf("January: %+v %v", b, err)
	}
}

func TestBudgetsAreChecked(t *testing.T) {
	f := newBudgetFixture(t)
	ctx := t.Context()
	amount := func(v float64) *float64 { return &v }
	var p *Problem
	for name, d := range map[string]BudgetDraft{
		"no money":            {Amount: amount(0)},
		"a threshold over":    {Amount: amount(5), Thresholds: []int{50, 201}},
		"a threshold of zero": {Amount: amount(5), Thresholds: []int{0}},
		"too many":            {Amount: amount(5), Thresholds: []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}},
	} {
		if _, err := f.svc.SetBudget(ctx, f.quant, d, f.finance); !errors.As(err, &p) || p.Code != "invalid" {
			t.Errorf("%s: %v", name, err)
		}
	}
	b, err := f.svc.SetBudget(ctx, f.quant, BudgetDraft{Amount: amount(1000), Thresholds: []int{90, 50, 90}}, f.finance)
	if err != nil || b.Version != 1 || !slices.Equal(b.Thresholds, []int{50, 90}) {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := f.svc.SetBudget(ctx, f.quant, BudgetDraft{Amount: amount(5)}, f.finance); !errors.As(err, &p) || p.Code != "stale" {
		t.Errorf("at an old version: %v", err)
	}
	if _, err := f.svc.Budget(ctx, f.owner); !errors.As(err, &p) || p.Code != "not_found" {
		t.Errorf("no such group: %v", err)
	}
	if b, err := f.svc.SetBudget(ctx, f.quant, BudgetDraft{Version: 1}, f.finance); err != nil || b.Amount != nil || b.Version != 2 {
		t.Errorf("taking it away: %+v %v", b, err)
	}
	if all, err := f.svc.Budgets(ctx); err != nil || len(all) != 0 {
		t.Errorf("groups without a budget are listed: %+v %v", all, err)
	}
}

func TestMoneyIsWrittenForPeople(t *testing.T) {
	for want, v := range map[string]struct {
		currency string
		amount   float64
	}{"£1,234.50": {"GBP", 1234.5}, "CHF 0.10": {"CHF", 0.1}, "12.00": {"", 12}} {
		if got := Money(v.currency, v.amount); got != want {
			t.Errorf("%s, want %s", got, want)
		}
	}
}

// People see how far along their team's budgets are, never the amounts (spec
// §12.2, §29.1): what a new igloo would count against, and what theirs do.
func TestStatusesSayHowMuchOfABudgetIsUsed(t *testing.T) {
	ctx := t.Context()
	f := newBudgetFixture(t)
	f.budget(t, f.quant, 4, 50, 75, 100)
	f.hour(t, "2026-12-10 09:00Z") // £3.09
	f.watch(t)
	want := func(state string, percent int, blocks bool) {
		t.Helper()
		got, err := f.svc.Statuses(ctx, f.owner, key(f.quant))
		if err != nil || len(got) != 1 || got[0] != (BudgetStatus{Group: f.quant, GroupName: "Quant", MonthName: "December", State: state, Percent: percent, BlocksStarts: blocks}) {
			t.Errorf("got %+v, %v; want %s at %d%%, blocks %v", got, err, state, percent, blocks)
		}
	}
	want("near", 77, false)
	f.budget(t, f.quant, 5, 50, 75, 100)
	want("ok", 61, false)
	f.budget(t, f.quant, 3, 50, 75, 100)
	want("used_up", 103, true)
	f.stops = false
	want("used_up", 103, false)

	mine, err := f.svc.Mine(ctx, f.owner)
	if err != nil || mine.Month != "2026-12" || mine.MonthName != "December" || mine.Currency != "GBP" || !near(mine.Cost.Total, 3.09) || len(mine.Budgets) != 1 {
		t.Errorf("mine %+v, %v", mine, err)
	}
	other, err := f.svc.Mine(ctx, f.finance)
	if err != nil || other.Currency != "GBP" || other.Cost.Total != 0 || len(other.Budgets) != 0 {
		t.Errorf("without igloos %+v, %v", other, err)
	}
}
