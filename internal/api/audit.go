package api

import (
	"context"
	"log/slog"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// record writes an audit event (spec §21) for the request ctx belongs to.
// An event with no actor is done by the signed-in person, if there is one.
// Within together it is written with the change it records: both stay, or
// neither does.
//
// shortcut: the event of work that is not in Iglu's own database alone (an
// igloo's files, a repository, an export) is written right after it, so a
// crash between the two loses it. Such work would need an event before it as
// well as after. A failed write is logged in full.
func (s *Server) record(ctx context.Context, e audit.Event) {
	ctx = context.WithoutCancel(ctx) // a dropped connection must not lose the event
	if e.Action == "auth.login" || e.Action == "auth.break_glass" || e.Action == "auth.passcode" {
		provider := e.Actor.Provider
		// The provider of a refused attempt comes from the address, so only
		// the known ones become label values.
		if !slices.Contains(loginProviders, identity.Provider(provider)) {
			provider = "unknown"
		}
		metrics.Logins.WithLabelValues(provider, e.Outcome).Inc()
		s.noteSignIn(ctx, provider, e)
	}
	if s.audit == nil {
		return
	}
	if rp, ok := ctx.Value(replayKey{}).(replay); ok && rp.trial {
		return // a change being tried, then undone: nothing happened
	}
	if e.Actor.UserID == "" {
		if session, ok := currentSession(ctx); ok && session.UserID != "" { // "" is someone in a ticketing tool (§13.5)
			e.Actor = s.auditActor(ctx, session)
		}
	}
	e.RequestID = RequestID(ctx)
	if err := s.audit.Write(ctx, e); err != nil {
		slog.ErrorContext(ctx, "audit event not written", "event", "audit.write_failed", "action", e.Action, "outcome", e.Outcome,
			"target_type", e.TargetType, "target_id", e.TargetID, "user_id", e.Actor.UserID, "error", err.Error())
	}
}

// noteSignIn records a sign-in or a refused one for the anomaly rule about
// them (spec §17.1). Only someone who signed in is named.
func (s *Server) noteSignIn(ctx context.Context, provider string, e audit.Event) {
	if s.alerts == nil {
		return
	}
	user := ""
	if e.Outcome == audit.Success {
		user = e.Actor.UserID
	}
	if err := s.alerts.SignIn(ctx, provider, e.Outcome, user, ClientIP(ctx)); err != nil {
		slog.ErrorContext(ctx, "a sign-in was not recorded for the anomaly rules", "event", "alerts.sign_in_failed", "error", err.Error())
	}
}

// auditActor describes the person behind session, with the roles they hold
// now and where they called from. For a request an admin makes in someone
// else's name, that is the admin.
func (s *Server) auditActor(ctx context.Context, session identity.Session) audit.Actor {
	if rp, ok := ctx.Value(replayKey{}).(replay); ok && rp.by != nil {
		session = *rp.by
	}
	a := audit.Actor{
		UserID: session.UserID, Display: session.DisplayName, Provider: string(session.AuthProvider),
		SessionID: session.Ref, Roles: []string{},
	}
	if session.Company {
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
			slog.ErrorContext(ctx, "roles unknown for an audit event", "event", "audit.roles_unknown", "error", err.Error())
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

// loginProviders are the provider label values of iglu_logins_total.
var loginProviders = []identity.Provider{identity.Microsoft, identity.GitHub, identity.OIDC, identity.BreakGlass, identity.Home}
