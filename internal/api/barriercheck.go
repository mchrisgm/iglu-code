package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// barrierStop is barrier_check of spec §5.9 for a cross-user action: the
// barrier keeping the caller from other, or nil. A stop is recorded for the
// barriers page and audited. Holders of barriers.exempt, such as compliance
// itself, are never stopped.
// on names what of other's the caller reaches, which a crossing to that
// alone opens.
func (s *Server) barrierStop(ctx context.Context, session identity.Session, other, purpose string, on ...barriers.Resource) (*barriers.Stop, error) {
	stop, err := s.barrierBetween(ctx, session, other, on...)
	if err != nil || stop == nil {
		return nil, err
	}
	return stop, s.stopped(ctx, session, stop, other, purpose, map[string]any{"mode": stop.Mode})
}

// stopped records an attempt a barrier stopped, audits it and, on the
// fourth in a day by the same person, alerts compliance (spec §5.9, §17).
func (s *Server) stopped(ctx context.Context, session identity.Session, stop *barriers.Stop, other, purpose string, details map[string]any) error {
	n, err := s.barriers.Stopped(ctx, stop, session.UserID, other, purpose)
	if err != nil {
		return err
	}
	details["other"], details["purpose"] = other, purpose
	s.record(ctx, audit.Event{Action: "barrier.blocked", TargetType: "barrier", TargetID: stop.BarrierID, Outcome: audit.Denied, Details: details})
	if n == barriers.AlertAfter+1 {
		s.tell(ctx, s.holders(ctx, "barriers.manage", session.UserID), notify.Notice{Kind: notify.BarrierAttempts, Severity: "warning",
			Link: "/admin/barriers", Title: session.DisplayName + " was stopped by information barriers " + strconv.Itoa(n) + " times today",
			Body: "The last attempt was stopped by " + stop.Name + "."})
	}
	return nil
}

// barrierBetween is barrierStop without the record, for hiding people a
// caller merely lists or searches for: not finding someone is no attempt.
func (s *Server) barrierBetween(ctx context.Context, session identity.Session, other string, on ...barriers.Resource) (*barriers.Stop, error) {
	if s.barriers == nil || other == "" || other == session.UserID {
		return nil, nil
	}
	if exempt, err := s.barrierExempt(ctx, session); err != nil || exempt {
		return nil, err
	}
	return s.barriers.Check(ctx, session.UserID, other, on...)
}

func (s *Server) barrierExempt(ctx context.Context, session identity.Session) (bool, error) {
	if s.roles == nil {
		return false, nil
	}
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return false, err
	}
	return slices.Contains(held.Names(), "barriers.exempt"), nil
}

// barred are the people a barrier keeps the caller from, by id, for leaving
// them and what is theirs out of admin lists (spec §5.9).
func (s *Server) barred(ctx context.Context, session identity.Session) (map[string]bool, error) {
	if s.barriers == nil {
		return nil, nil
	}
	if exempt, err := s.barrierExempt(ctx, session); err != nil || exempt {
		return nil, err
	}
	ids, err := s.barriers.Barred(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// barredThings answers whether a barrier keeps the caller from owner's
// resource, for lists: barred, less what a crossing to that alone opens.
func (s *Server) barredThings(ctx context.Context, session identity.Session) (func(owner, kind, id string) bool, error) {
	people, err := s.barred(ctx, session)
	if err != nil || len(people) == 0 {
		return func(string, string, string) bool { return false }, err
	}
	opened, err := s.barriers.Opened(ctx, session.UserID)
	return func(owner, kind, id string) bool {
		return people[owner] && !opened[barriers.Resource{Kind: kind, ID: id}]
	}, err
}

// barrierHidden stands for the name of an igloo and its owner where an
// admin across a barrier must still see that it is there, to empty a node or
// release a quarantine.
const barrierHidden = "Hidden by an information barrier"

// barrierJoin refuses adding people to a group (into: the groups they would
// now be under, when that is not group itself) when it would put one of
// them on both sides of a barrier (spec §5.9), naming the barrier, unless a
// barriers.manage holder gives a reason to override. Each refusal is a
// stopped attempt; an override is audited.
func (s *Server) barrierJoin(ctx context.Context, group string, users []string, reason *string, into ...string) (refused, bool, error) {
	if s.barriers == nil || len(users) == 0 {
		return refused{}, false, nil
	}
	if len(into) == 0 {
		into = []string{group}
	}
	conflicts, err := s.barriers.Conflicts(ctx, users, into...)
	if err != nil || len(conflicts) == 0 {
		return refused{}, false, err
	}
	session, held, err := s.actor(ctx)
	if err != nil {
		return refused{}, false, err
	}
	list := make([]map[string]string, len(conflicts))
	for i, c := range conflicts {
		list[i] = map[string]string{"user": c.User, "barrier": c.Barrier, "barrier_id": c.BarrierID}
	}
	if reason != nil {
		why := strings.TrimSpace(*reason)
		if !slices.Contains(held.Names(), "barriers.manage") {
			return refused{status: http.StatusForbidden, body: Error{Error: "forbidden", Message: "Denied: only barriers.manage holders may override an information barrier."}}, true, nil
		}
		if n := utf8.RuneCountInString(why); n < 10 || n > 500 {
			return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "Give a reason of 10 to 500 characters for the override."},
				details: map[string]any{"field": "barrier_override_reason"}}, true, nil
		}
		s.record(ctx, audit.Event{Action: "barrier.override", TargetType: "group", TargetID: group, Outcome: audit.Success,
			Details: map[string]any{"conflicts": list, "reason": why}})
		return refused{}, false, nil
	}
	for _, c := range conflicts {
		stop := &barriers.Stop{BarrierID: c.BarrierID, Name: c.Barrier}
		if err := s.stopped(ctx, session, stop, c.User, barriers.Membership, map[string]any{"group": group}); err != nil {
			return refused{}, false, err
		}
	}
	return refused{status: http.StatusConflict, body: Error{Error: "barrier_conflict",
		Message: "This would put someone on both sides of the information barrier " + strconv.Quote(conflicts[0].Barrier) + ". Ask compliance to override it with a reason."},
		details: map[string]any{"conflicts": list}}, true, nil
}
