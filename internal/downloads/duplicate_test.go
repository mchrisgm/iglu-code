package downloads

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// An approval to duplicate an igloo goes through the people who approve
// downloads, holds for a week and is used once (spec §25.1, D-706).
func TestLeaveToDuplicateIsAskedForGivenAndUsedOnce(t *testing.T) {
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var ana, boss, second, igloo string
	for name, id := range map[string]*string{"Ana": &ana, "Boss": &boss, "Second": &second} {
		if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name) VALUES ($1, 'models') RETURNING id::text`, ana).Scan(&igloo); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s := New(pool, "", func() time.Duration { return 72 * time.Hour })
	s.Now, s.Notify = func() time.Time { return now }, notify.New(pool)
	var asked string
	s.Policy = func(_ context.Context, _, field string) (Rules, []string, error) {
		asked = field
		return Rules{Approvers: []string{"user:" + boss, "user:" + second}, MinApprovals: 2, LinkExpiryHours: 1, SelfApproveBelowKB: 1 << 20}, nil, nil
	}
	ask := Ask{IglooID: igloo, IglooName: "models", RequesterID: ana, Justification: " Try the new solver "}
	problem := func(err error) string {
		if p, ok := errors.AsType[*Problem](err); ok {
			return p.Code + " " + p.Field
		}
		return ""
	}

	if _, err := s.AskDuplicate(ctx, Ask{IglooID: igloo, IglooName: "models", RequesterID: ana, Justification: " "}); problem(err) != "invalid justification" {
		t.Errorf("without a reason: %v", err)
	}
	req, err := s.AskDuplicate(ctx, ask)
	if err != nil || req.Status != "pending" || req.Kind != Duplicate || req.ApprovalsNeeded != 1 || req.Justification != "Try the new solver" || asked != "features.duplicate" {
		t.Fatalf("asked: %+v %v, by the policy step of %s", req, err, asked)
	}
	if _, err := s.AskDuplicate(ctx, ask); problem(err) != "already_asked " {
		t.Errorf("asked twice: %v", err)
	}
	if mine, err := s.Mine(ctx, ana); err != nil || len(mine) != 0 {
		t.Errorf("it is among the person's downloads: %+v %v", mine, err)
	}
	if got, err := s.Approvals(ctx, Approver{UserID: boss}); err != nil || len(got) != 1 || got[0].Kind != Duplicate {
		t.Fatalf("to decide: %+v %v", got, err)
	}
	if _, err := s.Decide(ctx, req.ID, Approver{UserID: ana}, true, ""); problem(err) != "self_approval " {
		t.Errorf("approved their own: %v", err)
	}

	got, err := s.Decide(ctx, req.ID, Approver{UserID: boss}, true, "Fine")
	if err != nil || got.Status != "approved" || got.UsesLeft == nil || *got.UsesLeft != 1 || !got.LinkExpiresAt.Equal(now.Add(7*24*time.Hour).Truncate(time.Microsecond)) {
		t.Fatalf("approved: %+v %v", got, err)
	}
	if _, err := s.Decided(ctx, got, "Fine"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take(ctx, req.ID, ana); problem(err) != "link_spent " {
		t.Errorf("it works as a download link: %v", err)
	}
	if open, err := s.DuplicateLeave(ctx, igloo, ana); err != nil || open == nil || open.Status != "approved" {
		t.Fatalf("the approval that waits to be used: %+v %v", open, err)
	}
	if open, err := s.DuplicateLeave(ctx, igloo, boss); err != nil || open != nil {
		t.Errorf("someone else's approval: %+v %v", open, err)
	}
	use := store.UseDuplicateApprovalParams{IglooID: pgUUID(igloo), RequesterID: pgUUID(ana), Now: pgtype.Timestamptz{Time: now, Valid: true}}
	for i, want := range []int64{1, 0} {
		if n, err := store.New(pool).UseDuplicateApproval(ctx, use); err != nil || n != want {
			t.Errorf("use %d took %d approvals, want %d (%v)", i+1, n, want, err)
		}
	}
	if open, err := s.DuplicateLeave(ctx, igloo, ana); err != nil || open != nil {
		t.Errorf("a used approval still counts: %+v %v", open, err)
	}

	// One nobody uses ends after a week, and one nobody decides when a download would.
	late, err := s.AskDuplicate(ctx, ask)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(73 * time.Hour)
	if err := s.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Get(ctx, late.ID); err != nil || r.Status != "expired" {
		t.Errorf("undecided after three days: %+v %v", r, err)
	}
	// Nobody decides about an igloo that is gone, and its owner knows why.
	moot, err := s.AskDuplicate(ctx, ask)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Get(ctx, moot.ID); err != nil || r.Status != "pending" {
		t.Errorf("while the igloo exists: %+v %v", r, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE igloos SET status = 'deleting' WHERE id = $1`, igloo); err != nil {
		t.Fatal(err)
	}
	if err := s.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if r, err := s.Get(ctx, moot.ID); err != nil || r.Status != "expired" {
		t.Errorf("after the igloo went: %+v %v", r, err)
	}
	var titles []string
	if err := pool.QueryRow(ctx, `SELECT array_agg(title ORDER BY created_at) FROM notifications WHERE user_id = $1`, ana).Scan(&titles); err != nil {
		t.Fatal(err)
	}
	if len(titles) != 2 || titles[0] != "You may duplicate models" || titles[1] != "Your request to duplicate models expired" {
		t.Errorf("Ana was told %q", titles)
	}
}
