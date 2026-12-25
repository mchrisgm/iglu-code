package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/ops"
)

var errNoOps = errors.New("operational controls not configured")

// freezeOf is a freeze as the API gives it; admin adds its targets and reason.
func freezeOf(f ops.Freeze, now time.Time, admin bool) Freeze {
	out := Freeze{Id: uuidOf(f.ID), Scope: FreezeScope(f.Scope), Message: f.Message, Eta: f.ETA, StartsAt: f.StartsAt, InForce: f.InForce(now)}
	if f.StopID != "" {
		yes := true
		out.FromEmergencyStop = &yes
	}
	if admin {
		targets := append([]string{}, f.Targets...)
		out.Targets, out.Reason = &targets, &f.Reason
	}
	return out
}

func (s *Server) freezeList(ctx context.Context) ([]Freeze, error) {
	if s.ops == nil {
		return nil, errNoOps
	}
	all, err := s.ops.Freezes(ctx)
	if err != nil {
		return nil, err
	}
	now := s.ops.Now()
	out := make([]Freeze, len(all))
	for i, f := range all {
		out[i] = freezeOf(f, now, true)
	}
	return out, nil
}

// ListFreezes gives the banner its freezes (spec §15.1).
func (s *Server) ListFreezes(ctx context.Context, _ ListFreezesRequestObject) (ListFreezesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListFreezes401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	if s.ops == nil {
		return nil, errNoOps
	}
	all, err := s.ops.Freezes(ctx)
	if err != nil {
		return nil, err
	}
	// A freeze an emergency stop left on named people shows only to them.
	list := []Freeze{}
	for _, f := range all {
		if f.Scope != ops.ScopeUsers || slices.Contains(f.Targets, session.UserID) {
			list = append(list, freezeOf(f, s.ops.Now(), false))
		}
	}
	return ListFreezes200JSONResponse{Freezes: list}, nil
}

// ListAdminFreezes gives admins the freezes with their targets and reasons.
func (s *Server) ListAdminFreezes(ctx context.Context, _ ListAdminFreezesRequestObject) (ListAdminFreezesResponseObject, error) {
	list, err := s.freezeList(ctx)
	if err != nil {
		return nil, err
	}
	return ListAdminFreezes200JSONResponse{Freezes: list}, nil
}

// CreateFreeze freezes creates, starts and resumes in a scope.
func (s *Server) CreateFreeze(ctx context.Context, request CreateFreezeRequestObject) (CreateFreezeResponseObject, error) {
	if s.ops == nil {
		return nil, errNoOps
	}
	in := request.Body
	bad := func(field, message string) (CreateFreezeResponseObject, error) {
		return CreateFreeze400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: message, Details: &map[string]any{"field": field}}}, nil
	}
	now := s.ops.Now()
	f := ops.Freeze{Scope: string(in.Scope), Message: in.Message, ETA: in.Eta, StartsAt: now, Reason: strings.TrimSpace(in.Reason)}
	if in.Targets != nil {
		f.Targets = *in.Targets
	}
	if in.StartsAt != nil && in.StartsAt.After(now) {
		f.StartsAt = *in.StartsAt
	}
	if f.Reason == "" || utf8.RuneCountInString(f.Reason) > 500 {
		return bad("reason", "Give a reason, at most 500 characters.")
	}
	if field, problem := f.Check(now); problem != "" {
		return bad(field, problem)
	}
	known, err := s.ops.Known(ctx, f.Scope, f.Targets)
	if err != nil {
		return nil, err
	}
	if !known {
		return bad("targets", "Each target must be an existing "+strings.TrimSuffix(f.Scope, "s")+".")
	}
	session, _ := currentSession(ctx)
	err = s.together(ctx, func(ctx context.Context) (err error) {
		if f, err = s.ops.Freeze(ctx, f, session.UserID); err != nil {
			return err
		}
		details := map[string]any{"scope": f.Scope, "targets": f.Targets, "message": f.Message, "starts_at": f.StartsAt, "reason": f.Reason}
		if f.ETA != nil {
			details["eta"] = *f.ETA
		}
		s.record(ctx, audit.Event{Action: "ops.freeze", TargetType: "freeze", TargetID: f.ID, Outcome: audit.Success, Details: details})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if s.status != nil {
		s.status.Forget()
	}
	return CreateFreeze201JSONResponse(freezeOf(f, now, true)), nil
}

// LiftFreeze ends a freeze, or cancels one that has not started.
func (s *Server) LiftFreeze(ctx context.Context, request LiftFreezeRequestObject) (LiftFreezeResponseObject, error) {
	if s.ops == nil {
		return nil, errNoOps
	}
	session, _ := currentSession(ctx)
	id := request.Freeze.String()
	err := s.recording(ctx, audit.Event{Action: "ops.freeze_lift", TargetType: "freeze", TargetID: id, Outcome: audit.Success},
		func(ctx context.Context) error { return s.ops.Lift(ctx, id, session.UserID) })
	switch {
	case errors.Is(err, ops.ErrNoFreeze):
		return LiftFreeze404JSONResponse{Error: "not_found", Message: "There is no open freeze with that id."}, nil
	case err != nil:
		return nil, err
	}
	if s.status != nil {
		s.status.Forget()
	}
	return LiftFreeze204Response{}, nil
}
