package api

import (
	"context"
	"errors"
	"log/slog"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

var breakGlassRefused = ErrorJSONResponse{Error: "break_glass_refused", Message: "That password or code did not work, or the break-glass account is not switched on."}

// SignInBreakGlass signs in with the break-glass account (spec §4). Every
// attempt is audited; a sign-in alerts every admin.
func (s *Server) SignInBreakGlass(ctx context.Context, request SignInBreakGlassRequestObject) (SignInBreakGlassResponseObject, error) {
	if s.signInLimited(ctx) {
		return SignInBreakGlass429JSONResponse(tooManySignIns), nil
	}
	if s.home != nil {
		return SignInBreakGlass401JSONResponse{breakGlassRefused}, nil // one person, who has a passcode (D-977)
	}
	x := ctx.Value(exchangeKey{}).(exchange)
	token, err := s.identity.SignInBreakGlass(ctx, request.Body.Password, request.Body.Code,
		identity.Client{IP: ClientIP(ctx), UserAgent: truncate(x.r.UserAgent(), 512)})
	if errors.Is(err, identity.ErrBreakGlassRefused) {
		slog.WarnContext(ctx, "break-glass sign-in refused", "event", "auth.break_glass_refused")
		s.record(ctx, audit.Event{Actor: audit.Actor{Provider: string(identity.BreakGlass)}, Action: "auth.break_glass", Outcome: audit.Denied})
		return SignInBreakGlass401JSONResponse{breakGlassRefused}, nil
	}
	if err != nil {
		return nil, err
	}
	if old, err := x.cookie(sessionCookie); err == nil {
		if err := s.identity.SignOut(ctx, old.Value); err != nil {
			slog.ErrorContext(ctx, "cannot end the replaced session", "event", "auth.session_end_failed", "error", err.Error())
		}
	}
	session, err := s.identity.Session(ctx, token)
	if err != nil {
		return nil, err
	}
	slog.WarnContext(ctx, "the break-glass account signed in", "event", "auth.break_glass_signed_in", "user_id", session.UserID)
	s.record(ctx, audit.Event{Actor: s.auditActor(ctx, session), Action: "auth.break_glass", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success})
	s.alertAdmins(ctx, notify.Notice{
		Kind:  notify.BreakGlassUsed,
		Title: "Someone signed in with the break-glass account",
		Body:  "From " + ClientIP(ctx).String() + ". Everything the session does is in the audit log. If nobody expected this, run iglu-admin breakglass disable on the Iglu host.",
		Link:  "/admin/audit?action=auth.break_glass",
	})
	setCookie(ctx, sessionCookie, token, 0)
	return SignInBreakGlass204Response{}, nil
}

// alertAdmins sends n to everyone who holds roles.manage, which the built-in
// roles give to admin alone.
func (s *Server) alertAdmins(ctx context.Context, n notify.Notice) {
	if s.roles == nil || s.notify == nil {
		return
	}
	to, err := s.roles.Holders(ctx, "roles.manage")
	if err == nil {
		_, err = s.notify.Send(ctx, to, n)
	}
	if err != nil {
		slog.ErrorContext(ctx, "admins not alerted", "event", "notify.admins_failed", "kind", n.Kind, "error", err.Error())
	}
}
