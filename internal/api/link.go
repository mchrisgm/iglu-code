package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"log/slog"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/openid"
)

// linkState is the state for a trip to a provider that links an account. It
// names the user who asked, so the callback links only in that person's own
// session, and only in the browser that holds the login secret. It can never
// equal a sign-in state: the labels differ.
func linkState(userID, secret string) string {
	sum := sha256.Sum256([]byte("iglu link state:" + userID + ":" + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// StartLink begins linking another provider's account to the signed-in
// person (spec §4: only from an already-authenticated session). The account
// opens Iglu for as long as it stays linked, so this session's sign-in must be
// recent. GitHub has no way to ask for one, so its sessions link without; what
// they can add is a company account, which says who it belongs to.
func (s *Server) StartLink(ctx context.Context, request StartLinkRequestObject) (StartLinkResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return StartLink401JSONResponse{unauthenticated}, nil
	}
	if session.AuthProvider == identity.BreakGlass {
		return StartLink403JSONResponse{Error: "forbidden", Message: "The break-glass account cannot have other accounts linked to it."}, nil
	}
	provider, enabled := s.linkable(identity.Provider(request.Provider))
	if !enabled {
		return StartLink404JSONResponse(providerNotEnabled), nil
	}
	if session.Company && time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	secret, limited, err := s.beginLogin(ctx)
	if err != nil {
		return nil, err
	}
	if limited {
		return StartLink429JSONResponse(tooManySignIns), nil
	}
	location := provider.AuthURL(linkState(session.UserID, secret), secret)
	if location == openid.TryAgain {
		location = "/profile?link_error=down"
	}
	return StartLink200JSONResponse{Location: location}, nil
}

func (r refused) VisitStartLinkResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitUnlinkIdentityResponse(w http.ResponseWriter) error { return r.write(w) }

// finishLink is the callback of a trip StartLink began. The state has been
// checked against this session's user. It always goes back to the Profile
// page, with a fixed code the page turns into words.
func (s *Server) finishLink(ctx context.Context, request FinishLoginRequestObject, provider identity.Authenticator, session identity.Session, secret string) (FinishLoginResponseObject, error) {
	done := func(query string) (FinishLoginResponseObject, error) {
		location := "/profile?" + query
		return FinishLogin302Response{Headers: FinishLogin302ResponseHeaders{Location: &location}}, nil
	}
	fail := func(code, reason string) (FinishLoginResponseObject, error) {
		slog.WarnContext(ctx, "account link refused", "event", "auth.link_refused", "provider", string(request.Provider), "user_id", session.UserID, "reason", reason)
		return done("link_error=" + code)
	}
	code := deref(request.Params.Code)
	if request.Params.Error != nil || code == "" {
		return fail("failed", "the provider returned no code")
	}
	profile, err := provider.Exchange(ctx, code, secret)
	switch {
	case errors.Is(err, identity.ErrDenied):
		return fail("denied", "refused by the provider: "+err.Error())
	case err != nil:
		return fail("failed", "code exchange failed: "+err.Error())
	}
	err = s.recording(ctx, audit.Event{Action: "identity.link", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success,
		Details: map[string]any{"provider": string(profile.Provider)}},
		func(ctx context.Context) error { return s.identity.Link(ctx, session.UserID, profile) })
	switch {
	case errors.Is(err, identity.ErrIdentityTaken):
		return fail("taken", "the account belongs to another user")
	case errors.Is(err, identity.ErrProviderLinked):
		return fail("already", "another account of that provider is already linked")
	case err != nil:
		slog.ErrorContext(ctx, "account link failed", "event", "auth.link_failed", "error", err.Error())
		return fail("failed", "internal error")
	}
	s.identity.TellDirectory(ctx, profile)
	if _, enabled := s.provider(profile.Provider); !enabled {
		return done("linked=" + string(profile.Provider) + "&sign_in=no")
	}
	return done("linked=" + string(profile.Provider))
}

// UnlinkIdentity removes one of the person's accounts (spec §4: allowed only
// if another valid identity remains). The company account says who works at
// the firm and in which groups, and a GitHub team can put a person on a side
// of an information barrier, so those are an admin's to remove (D-948).
func (s *Server) UnlinkIdentity(ctx context.Context, request UnlinkIdentityRequestObject) (UnlinkIdentityResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return UnlinkIdentity401JSONResponse{unauthenticated}, nil
	}
	provider := identity.Provider(request.Id)
	const needsAdmin = "needs_admin"
	company, err := s.identity.Company(ctx)
	if err != nil {
		return nil, err
	}
	if provider == company {
		return UnlinkIdentity409JSONResponse{Error: needsAdmin, Message: "Your company account shows that you work here, so only an admin can unlink it."}, nil
	}
	if s.barriers != nil {
		if on, err := s.barriers.HasSideFrom(ctx, session.UserID, string(provider)); err != nil {
			return nil, err
		} else if on {
			return UnlinkIdentity409JSONResponse{Error: needsAdmin, Message: "An information barrier counts on the teams of this account, so only an admin can unlink it."}, nil
		}
	}
	if session.Company && time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	switch err := s.identity.Unlink(ctx, session.UserID, provider); {
	case errors.Is(err, identity.ErrNotLinked):
		return UnlinkIdentity404JSONResponse{Error: "not_found", Message: "No account of that provider is linked."}, nil
	case errors.Is(err, identity.ErrLastIdentity):
		return UnlinkIdentity409JSONResponse{Error: "last_identity", Message: "This is the only account you can sign in with. Link another before unlinking it."}, nil
	case err != nil:
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "identity.unlink", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success,
		Details: map[string]any{"provider": string(provider)}})
	// Sessions that signed in with the account have ended, this one included
	// if it was one of them.
	signedOut := session.AuthProvider == provider
	if signedOut {
		setCookie(ctx, sessionCookie, "", -1)
	}
	return UnlinkIdentity200JSONResponse{SignedOut: signedOut}, nil
}

// UnlinkUserIdentity removes an account of somebody else, such as before a
// merge of two people who both have one. The person keeps at least one.
func (s *Server) UnlinkUserIdentity(ctx context.Context, request UnlinkUserIdentityRequestObject) (UnlinkUserIdentityResponseObject, error) {
	me, _ := currentSession(ctx)
	user, provider := request.User.String(), identity.Provider(request.Provider)
	if user == me.UserID {
		r := refusals["conflict"]
		r.body.Message = "You cannot unlink your own account here. Ask another admin."
		return r, nil
	}
	switch err := s.identity.Unlink(ctx, user, provider); {
	case errors.Is(err, identity.ErrNotLinked):
		return UnlinkUserIdentity404JSONResponse{Error: "not_found", Message: "They have no account of that provider."}, nil
	case errors.Is(err, identity.ErrLastIdentity):
		return UnlinkUserIdentity409JSONResponse{Error: "last_identity", Message: "This is the only account they can sign in with."}, nil
	case err != nil:
		if r, ok := refusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "identity.unlink", TargetType: "user", TargetID: user, Outcome: audit.Success,
		Details: map[string]any{"provider": string(provider)}})
	return UnlinkUserIdentity204Response{}, nil
}

// RefreshMyGroups asks the provider now which groups the signed-in person
// holds (spec §4.1: "I just activated a role").
func (s *Server) RefreshMyGroups(ctx context.Context, _ RefreshMyGroupsRequestObject) (RefreshMyGroupsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return RefreshMyGroups401JSONResponse{unauthenticated}, nil
	}
	if s.signInLimited(ctx) {
		return RefreshMyGroups429JSONResponse(tooManySignIns), nil
	}
	// Only the account this session signed in with: it is the one whose
	// groups count here.
	refreshers := map[identity.Provider]identity.Refresher{}
	if r, can := s.providers[session.AuthProvider].(identity.Refresher); can {
		refreshers[session.AuthProvider] = r
	}
	switch err := s.identity.RefreshNow(ctx, refreshers, session.UserID, session.AuthProvider); {
	case errors.Is(err, identity.ErrRevoked):
		// The account was disabled and this session ended with it.
		slog.WarnContext(ctx, "account disabled on a refresh its owner asked for", "event", "identity.account_disabled", "provider", string(session.AuthProvider), "user_id", session.UserID)
		setCookie(ctx, sessionCookie, "", -1)
		return RefreshMyGroups401JSONResponse{unauthenticated}, nil
	case errors.Is(err, identity.ErrNoToken):
		return RefreshMyGroups409JSONResponse{Error: "no_refresh", Message: "Iglu cannot ask your sign-in provider again for this account. Sign out and sign in to refresh your groups."}, nil
	case errors.Is(err, identity.ErrUnavailable):
		return RefreshMyGroups502JSONResponse{Error: "provider_unavailable", Message: "Your sign-in provider did not answer. Nothing changed. Try again in a minute."}, nil
	case err != nil:
		return nil, err
	}
	return RefreshMyGroups204Response{}, nil
}
