package api

import (
	"context"
	"log/slog"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
)

// record writes an audit event (spec §21) for the request ctx belongs to.
// An event with no actor is done by the signed-in person, if there is one.
//
// shortcut: the event is written after the change, in a transaction of its
// own, so a crash between the two loses the event; issue #113 moves each
// event into its change's transaction. A failed write is logged in full.
func (s *Server) record(ctx context.Context, e audit.Event) {
	if s.audit == nil {
		return
	}
	if rp, ok := ctx.Value(replayKey{}).(replay); ok && rp.trial {
		return // a change being tried, then undone: nothing happened
	}
	if e.Actor.UserID == "" {
		if session, ok := currentSession(ctx); ok {
			e.Actor = s.auditActor(ctx, session)
		}
	}
	e.RequestID = RequestID(ctx)
	if err := s.audit.Write(ctx, e); err != nil {
		slog.ErrorContext(ctx, "audit event not written", "action", e.Action, "outcome", e.Outcome,
			"target_type", e.TargetType, "target_id", e.TargetID, "actor", e.Actor.UserID, "error", err.Error())
	}
}

// auditActor describes the person behind session, with the roles they hold
// now and where they called from.
func (s *Server) auditActor(ctx context.Context, session identity.Session) audit.Actor {
	a := audit.Actor{
		UserID: session.UserID, Display: session.DisplayName, Provider: string(session.AuthProvider),
		SessionID: session.Ref, Roles: []string{},
	}
	if session.AuthProvider == identity.Microsoft {
		a.UPN = session.Email
	}
	if addr := ClientIP(ctx); addr.IsValid() {
		a.IP = addr.String()
	}
	if x, ok := ctx.Value(exchangeKey{}).(exchange); ok {
		a.UserAgent = truncate(x.r.UserAgent(), 512)
	}
	if s.roles != nil {
		held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
		if err != nil {
			slog.ErrorContext(ctx, "roles unknown for an audit event", "error", err.Error())
		}
		for _, g := range held.Grants {
			if !slices.Contains(a.Roles, g.Role) {
				a.Roles = append(a.Roles, g.Role)
			}
		}
		slices.Sort(a.Roles)
	}
	return a
}
