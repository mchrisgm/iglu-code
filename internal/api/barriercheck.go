package api

import (
	"context"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/identity"
)

// barrierStop is barrier_check of spec §5.9 for a cross-user action: the
// barrier keeping the caller from other, or nil. A stop is recorded for the
// barriers page and audited. Holders of barriers.exempt, such as compliance
// itself, are never stopped.
func (s *Server) barrierStop(ctx context.Context, session identity.Session, other, purpose string) (*barriers.Stop, error) {
	stop, err := s.barrierBetween(ctx, session, other)
	if err != nil || stop == nil {
		return nil, err
	}
	if err := s.barriers.Stopped(ctx, stop, session.UserID, other, purpose); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "barrier.blocked", TargetType: "barrier", TargetID: stop.BarrierID, Outcome: audit.Denied,
		Details: map[string]any{"other": other, "purpose": purpose, "mode": stop.Mode}})
	return stop, nil
}

// barrierBetween is barrierStop without the record, for hiding people a
// caller merely lists or searches for: not finding someone is no attempt.
func (s *Server) barrierBetween(ctx context.Context, session identity.Session, other string) (*barriers.Stop, error) {
	if s.barriers == nil || other == "" || other == session.UserID {
		return nil, nil
	}
	if s.roles != nil {
		held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
		if err != nil {
			return nil, err
		}
		if slices.Contains(held.Names(), "barriers.exempt") {
			return nil, nil
		}
	}
	return s.barriers.Check(ctx, session.UserID, other)
}
