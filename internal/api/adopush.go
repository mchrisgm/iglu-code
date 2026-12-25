package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"log/slog"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// PushApp is the Azure DevOps push app (entra.PushApp, D-169 5c).
type PushApp interface {
	AuthURL(state, secret string, manage bool) string
	Exchange(ctx context.Context, code, secret string) (subject, refreshToken string, err error)
}

// pushState is the state of a trip to the push app. It names the user, so
// only their own session in the browser holding the login secret can finish
// it, and it can never equal a sign-in or link state: the labels differ.
// manage is part of it, so the callback knows which scope was asked for.
func pushState(userID, secret string, manage bool) string {
	label := "iglu ado push state:"
	if manage {
		label = "iglu ado manage state:"
	}
	sum := sha256.Sum256([]byte(label + userID + ":" + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// mayPushToADO reads the person's source.providers and source.git_push.
func (s *Server) mayPushToADO(ctx context.Context, userID string) (bool, error) {
	if s.source == nil {
		return false, nil
	}
	return s.source.MayPush(ctx, userID, source.AzureDevOps)
}

// wantsADOManage says the person's policies let them create repositories
// and give them an Azure DevOps location; only they are asked for
// vso.code_manage.
func (s *Server) wantsADOManage(ctx context.Context, userID string) (bool, error) {
	ents, err := s.entitlements.For(ctx, userID)
	if err != nil || !entitled[bool](ents, "projects.create_repos") {
		return false, err
	}
	for _, id := range entitled[[]string](ents, "projects.repo_locations") {
		l, err := s.repoLocations.Get(ctx, id)
		if _, gone := projectsRefusal(err); gone {
			continue
		}
		if err != nil {
			return false, err
		}
		if l.Enabled && l.Provider == source.AzureDevOps {
			return true, nil
		}
	}
	return false, nil
}

// GetAdoPush implements StrictServerInterface.
func (s *Server) GetAdoPush(ctx context.Context, _ GetAdoPushRequestObject) (GetAdoPushResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetAdoPush401JSONResponse{unauthenticated}, nil
	}
	allowed, err := s.mayPushToADO(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	wanted, err := s.wantsADOManage(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	at, manage, linked, err := s.identity.PushLinked(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := AdoPushLink{Available: s.pushApp != nil, Allowed: allowed || wanted, Linked: linked, ManageWanted: wanted, Manage: manage}
	if linked {
		out.LinkedAt = &at
	}
	return GetAdoPush200JSONResponse(out), nil
}

// StartAdoPush implements StrictServerInterface: the person consents to the
// push app at Microsoft.
func (s *Server) StartAdoPush(ctx context.Context, _ StartAdoPushRequestObject) (StartAdoPushResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return StartAdoPush401JSONResponse{unauthenticated}, nil
	}
	if s.pushApp == nil {
		return StartAdoPush404JSONResponse{Error: "not_found", Message: "Pushing to Azure DevOps is not set up on this Iglu."}, nil
	}
	allowed, err := s.mayPushToADO(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	manage, err := s.wantsADOManage(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	if !allowed && !manage {
		return StartAdoPush403JSONResponse{Error: "not_allowed", Message: "Your policies do not let you push to Azure DevOps."}, nil
	}
	secret, limited, err := s.beginLogin(ctx)
	if err != nil {
		return nil, err
	}
	if limited {
		return StartAdoPush429JSONResponse(tooManySignIns), nil
	}
	return StartAdoPush200JSONResponse{Location: s.pushApp.AuthURL(pushState(session.UserID, secret, manage), secret, manage)}, nil
}

// FinishAdoPush implements StrictServerInterface: Microsoft's redirect back
// from the push app. It always goes back to the Profile page with a fixed
// code the page turns into words.
func (s *Server) FinishAdoPush(ctx context.Context, request FinishAdoPushRequestObject) (FinishAdoPushResponseObject, error) {
	x := ctx.Value(exchangeKey{}).(exchange)
	done := func(query string) (FinishAdoPushResponseObject, error) {
		location := "/profile?" + query
		return FinishAdoPush302Response{Headers: FinishAdoPush302ResponseHeaders{Location: &location}}, nil
	}
	sent, _ := x.r.Cookie(loginCookie)
	setCookie(ctx, loginCookie, "", -1) // single use
	session, signedIn := currentSession(ctx)
	fail := func(code, reason string) (FinishAdoPushResponseObject, error) {
		slog.WarnContext(ctx, "azure devops push link refused", "event", "auth.ado_push_refused", "user_id", session.UserID, "reason", reason)
		if signedIn {
			s.record(ctx, audit.Event{Action: "identity.ado_push_link", TargetType: "user", TargetID: session.UserID, Outcome: audit.Denied,
				Details: map[string]any{"reason": code}})
		}
		return done("push_error=" + code)
	}
	state, code := deref(request.Params.State), deref(request.Params.Code)
	matches := func(manage bool) bool {
		return subtle.ConstantTimeCompare([]byte(pushState(session.UserID, sent.Value, manage)), []byte(state)) == 1
	}
	manage := false
	switch {
	case s.pushApp == nil || !signedIn || sent == nil || sent.Value == "":
		return fail("failed", "no push app, session or login secret")
	case !matches(false) && !matches(true):
		return fail("failed", "state does not match")
	case request.Params.Error != nil || code == "":
		return fail("denied", "Microsoft returned no code")
	}
	manage = matches(true)
	// Policies may have changed while the person was at Microsoft.
	allowed, err := s.mayPushToADO(ctx, session.UserID)
	wanted, werr := s.wantsADOManage(ctx, session.UserID)
	if err != nil || werr != nil || manage && !wanted || !manage && !allowed {
		return fail("not_allowed", "may not push to Azure DevOps")
	}
	subject, refresh, err := s.pushApp.Exchange(ctx, code, sent.Value)
	if err != nil {
		return fail("failed", "code exchange failed: "+err.Error())
	}
	err = s.recording(ctx, audit.Event{Action: "identity.ado_push_link", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success},
		func(ctx context.Context) error {
			return s.identity.LinkPush(ctx, session.UserID, subject, refresh, manage)
		})
	switch {
	case errors.Is(err, identity.ErrOtherAccount):
		return fail("other_account", "consented with another Microsoft account")
	case err != nil:
		slog.ErrorContext(ctx, "azure devops push link failed", "event", "auth.ado_push_failed", "user_id", session.UserID, "error", err.Error())
		return fail("failed", "internal error")
	}
	return done("push_linked=1")
}

// UnlinkAdoPush implements StrictServerInterface.
func (s *Server) UnlinkAdoPush(ctx context.Context, _ UnlinkAdoPushRequestObject) (UnlinkAdoPushResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return UnlinkAdoPush401JSONResponse{unauthenticated}, nil
	}
	switch err := s.identity.UnlinkPush(ctx, session.UserID); {
	case errors.Is(err, identity.ErrNotLinked):
		return UnlinkAdoPush404JSONResponse{Error: "not_found", Message: "The Azure DevOps push app is not linked."}, nil
	case err != nil:
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "identity.ado_push_unlink", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success})
	return UnlinkAdoPush204Response{}, nil
}
