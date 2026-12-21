package pending

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// FlagAfter is how long an open invitation waits before it is flagged as
// never signed in (spec §4.2).
const FlagAfter = 60 * 24 * time.Hour

// Flagged is whether an open invitation has waited FlagAfter or longer.
func (p Person) Flagged(now time.Time) bool {
	return p.Status == Pending && now.Sub(p.CreatedAt) >= FlagAfter
}

// retryBatch bounds one pass of daily lookups, so a slow directory cannot
// hold the worker for long; the rest wait for the next pass.
const retryBatch = 100

// RetryLookups asks dir again about open invitations it has not found,
// each at most once a day (spec §4.2), and audits every result. A record
// whose account turns out to sign in already, or another record to hold
// it, is stored as failed with the reason in the audit event.
func (s *Service) RetryLookups(ctx context.Context, dir Directory, log *audit.Log) (int, error) {
	q := store.New(s.pool)
	due, err := q.PendingToLookUp(ctx, store.PendingToLookUpParams{
		Before: pgtype.Timestamptz{Time: s.now().Add(-20 * time.Hour), Valid: true}, Max: retryBatch})
	if err != nil {
		return 0, fmt.Errorf("pending: retry lookups: %w", err)
	}
	for _, r := range due {
		id := r.ID.String()
		f, result, err := s.Look(ctx, dir, id, r.InvitedBy, r.EmailNormalised)
		details := map[string]any{"result": result}
		var p *Problem
		if errors.As(err, &p) {
			result, details["result"], details["reason"] = LookupFailed, LookupFailed, p.Code
		} else if err != nil {
			return 0, err
		}
		if err := s.Record(ctx, id, f, result); err != nil {
			if !errors.As(err, &p) {
				return 0, err
			}
			details["result"], details["reason"] = LookupFailed, p.Code
			if err := s.Record(ctx, id, Found{}, LookupFailed); err != nil {
				return 0, err
			}
		}
		write(ctx, log, audit.Event{Action: "pending_user.lookup", TargetType: "pending_user", TargetID: id, Outcome: audit.Success, Details: details})
	}
	return len(due), nil
}

// Expire closes open invitations older than identity.pending_expiry_days,
// and suspends people whose invitation's access has ended when nothing
// else gives them any (spec §4.2). Both are audited.
func (s *Service) Expire(ctx context.Context, log *audit.Log) error {
	days := 90.0
	if s.Settings != nil {
		if err := s.Settings.Decode("identity.pending_expiry_days", &days); err != nil {
			return fmt.Errorf("pending: expire: %w", err)
		}
	}
	now := s.now()
	at := pgtype.Timestamptz{Time: now, Valid: true}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		expired, err := q.ExpirePending(ctx, store.ExpirePendingParams{Now: at,
			Before: pgtype.Timestamptz{Time: now.Add(-time.Duration(days * float64(24*time.Hour))), Valid: true}})
		if err != nil {
			return fmt.Errorf("pending: expire: %w", err)
		}
		var events []audit.Event
		for _, r := range expired {
			events = append(events, audit.Event{Action: "pending_user.expire", TargetType: "pending_user", TargetID: r.ID.String(),
				Outcome: audit.Success, Details: map[string]any{"after_days": days}})
		}
		lapsed, err := q.PendingLapsed(ctx, at)
		if err != nil {
			return fmt.Errorf("pending: lapse: %w", err)
		}
		for _, r := range lapsed {
			// 'manual': an admin lifts it like any suspension by hand (D-463).
			if err := q.SuspendUser(ctx, store.SuspendUserParams{ID: r.ClaimedUserID, SuspendedReason: pgtype.Text{String: "manual", Valid: true}}); err != nil {
				return fmt.Errorf("pending: lapse: %w", err)
			}
			if err := q.MarkPendingLapsed(ctx, store.MarkPendingLapsedParams{Now: at, ID: r.ID}); err != nil {
				return fmt.Errorf("pending: lapse: %w", err)
			}
			events = append(events, audit.Event{Action: "pending_user.lapse", TargetType: "user", TargetID: r.ClaimedUserID.String(),
				Outcome: audit.Success, Details: map[string]any{"pending_user": r.ID.String()}})
		}
		if log == nil || len(events) == 0 {
			return nil
		}
		return log.Record(ctx, tx, events...)
	})
}

func write(ctx context.Context, log *audit.Log, e audit.Event) {
	if log == nil {
		return
	}
	if err := log.Write(ctx, e); err != nil {
		slog.ErrorContext(ctx, "audit event not written", "event", "audit.write_failed", "action", e.Action, "error", err.Error())
	}
}
