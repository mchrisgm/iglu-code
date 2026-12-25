package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/cliapi"
	"github.com/mchrisgm/iglu-code/internal/clitoken"
	"github.com/mchrisgm/iglu-code/internal/identity"
)

// cliProvider marks a session that came with a CLI token, or with that of an
// assistant without mcp:admin. It is no sign-in provider, so the session never
// holds a role (identity.Session.Admin).
const cliProvider identity.Provider = "cli"

// cliOperations are the only operations a CLI token opens, and the scope
// each needs (spec §24.7).
var cliOperations = map[string]string{
	"ListCliIgloos": cliapi.ScopeIgloosRead,
	"StartIgloo":    cliapi.ScopeTunnel,
	"OpenTunnel":    cliapi.ScopeTunnel,
	"GetMcpTools":   cliapi.ScopeMCP,
	"CallMcpTool":   cliapi.ScopeMCP,
}

// cliBearer is the CLI token a request carries, or "". Another kind of
// Authorization header, such as the metrics token's or one a proxy added,
// is not one.
func cliBearer(r *http.Request) string {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(token, clitoken.AccessPrefix) {
		return ""
	}
	return token
}

// cliSession checks a CLI token for an operation, and puts its session in the
// context. When it answers false it has refused the request.
func (s *Server) cliSession(ctx context.Context, w http.ResponseWriter, operation, token string) (context.Context, bool) {
	if s.cliTokens == nil {
		WriteError(w, http.StatusUnauthorized, "unauthenticated", "This server does not take CLI tokens.", nil)
		return ctx, false
	}
	t, err := s.cliTokens.Check(ctx, token)
	if errors.Is(err, clitoken.ErrNoToken) {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`) // RFC 6750 §3
		WriteError(w, http.StatusUnauthorized, "unauthenticated", "This sign-in has ended. Run iglu login.", nil)
		return ctx, false
	}
	if err != nil {
		slog.ErrorContext(ctx, "CLI token check failed", "event", "auth.session_check_failed", "error", err.Error())
		WriteError(w, http.StatusInternalServerError, "internal", "Something went wrong on our side.", nil)
		return ctx, false
	}
	if need, ok := cliOperations[operation]; !ok || !slices.Contains(t.Scopes, need) {
		w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope"`)
		why := "A CLI token cannot do this. Use Iglu in the browser."
		if need == cliapi.ScopeMCP {
			why = "This computer's sign-in does not cover AI assistants. Run iglu login --mcp."
		}
		WriteError(w, http.StatusForbidden, "insufficient_scope", why, nil)
		return ctx, false
	}
	noteLogUser(ctx, t.UserID)
	ctx = context.WithValue(ctx, sessionKey{}, tokenSession(t))
	return audit.WithSource(context.WithValue(ctx, scopesKey{}, t.Scopes), "cli"), true
}

// scopesKey is the context key of the scopes of the token a request came with.
type scopesKey struct{}

// tokenSession is the session of a token, which holds no roles.
func tokenSession(t clitoken.Token) identity.Session {
	return identity.Session{Ref: t.ID, UserID: t.UserID, DisplayName: t.DisplayName, Email: t.Email, AuthProvider: cliProvider, SignedInAt: t.SignedInAt}
}

// oauthRefusal is a refusal of the device flow as its client reads it.
func oauthRefusal(err error) (OAuthErrorJSONResponse, bool) {
	var r *clitoken.OAuthError
	if !errors.As(err, &r) {
		return OAuthErrorJSONResponse{}, false
	}
	return OAuthErrorJSONResponse{Error: r.Code, ErrorDescription: r.Description}, true
}

var tooManyDevices = OAuthErrorJSONResponse{Error: "temporarily_unavailable", ErrorDescription: tooManySignIns.Message}

// StartDeviceLogin gives a machine a code for its person to approve (spec
// §24.7).
func (s *Server) StartDeviceLogin(ctx context.Context, request StartDeviceLoginRequestObject) (StartDeviceLoginResponseObject, error) {
	if s.signInLimited(ctx) {
		return StartDeviceLogin429JSONResponse(tooManyDevices), nil
	}
	b := request.Body
	refuse := func(code, why string) (StartDeviceLoginResponseObject, error) {
		return StartDeviceLogin400JSONResponse{OAuthErrorJSONResponse{Error: code, ErrorDescription: why}}, nil
	}
	if s.cliTokens == nil || b == nil || b.ClientId != cliapi.ClientID {
		return refuse("invalid_client", "Only the iglu command signs in this way.")
	}
	version := deref(b.ClientVersion)
	if old, _ := cliapi.Behind(version, cliapi.MinVersion); old {
		return refuse("invalid_client", "This iglu command is too old for this server, which needs "+cliapi.MinVersion+" or later. Download it from "+cliapi.DownloadURL+".")
	}
	d, err := s.cliTokens.Begin(ctx, clitoken.Machine{Name: deref(b.Machine), OS: deref(b.Os), Version: version, IP: ClientIP(ctx)}, strings.Fields(deref(b.Scope)))
	if refusal, ok := oauthRefusal(err); ok {
		return StartDeviceLogin400JSONResponse{refusal}, nil
	}
	if err != nil {
		return nil, err
	}
	page := s.addressOf(ctx) + "/device"
	return StartDeviceLogin200JSONResponse{
		DeviceCode: d.DeviceCode, UserCode: d.UserCode, VerificationUri: page,
		VerificationUriComplete: page + "?" + url.Values{"code": {d.UserCode}}.Encode(),
		ExpiresIn:               int(d.ExpiresIn.Seconds()), Interval: int(d.Interval.Seconds()),
	}, nil
}

// GetDeviceToken trades a device code or a refresh token for tokens. Only
// the general limit per client holds it: both are too long to guess, and a
// waiting command asks every few seconds.
func (s *Server) GetDeviceToken(ctx context.Context, request GetDeviceTokenRequestObject) (GetDeviceTokenResponseObject, error) {
	var tokens clitoken.Tokens
	err := error(&clitoken.OAuthError{Code: "unsupported_grant_type", Description: "Send a device code or a refresh token."})
	if b := request.Body; b != nil && s.cliTokens != nil {
		switch b.GrantType {
		case cliapi.DeviceGrant:
			if tokens, err = s.cliTokens.Redeem(ctx, deref(b.DeviceCode)); err == nil {
				s.record(ctx, audit.Event{Actor: s.cliActor(ctx, tokens.UserID, tokens.DisplayName, tokens.ID),
					Action: "cli_token.issue", TargetType: "cli_token", TargetID: tokens.ID, Outcome: audit.Success, Details: map[string]any{"scopes": tokens.Scopes}})
			}
		case cliapi.RefreshGrant:
			tokens, err = s.cliTokens.Refresh(ctx, deref(b.RefreshToken))
			if r := (*clitoken.OAuthError)(nil); errors.As(err, &r) && r.Reused != nil {
				s.recordRevoked(ctx, *r.Reused, "refresh_token_reused")
			}
		}
	}
	if refusal, ok := oauthRefusal(err); ok {
		return GetDeviceToken400JSONResponse{refusal}, nil
	}
	if err != nil {
		return nil, err
	}
	return GetDeviceToken200JSONResponse{
		AccessToken: tokens.Access, TokenType: "Bearer", ExpiresIn: int(tokens.ExpiresIn.Seconds()), RefreshToken: tokens.Refresh,
		Scope: strings.Join(tokens.Scopes, " "), ServerVersion: releaseVersion(), MinimumVersion: cliapi.MinVersion, DownloadUrl: cliapi.DownloadURL,
	}, nil
}

// releaseVersion is the server's version when it is a release's, for the iglu
// command to compare its own with, and "" for a development build.
func releaseVersion() string {
	if v := Version(); strings.HasPrefix(v, "v") {
		return v
	}
	return ""
}

// cliActor is the person behind a CLI token, for a request that shows the
// token in its body rather than as a session.
func (s *Server) cliActor(ctx context.Context, userID, name, tokenID string) audit.Actor {
	return s.auditActor(ctx, identity.Session{UserID: userID, DisplayName: name, Ref: tokenID, AuthProvider: cliProvider})
}

// recordRevoked writes that a CLI sign-in ended other than by its person's
// hand on Profile.
func (s *Server) recordRevoked(ctx context.Context, r clitoken.Revoked, why string) {
	s.record(ctx, audit.Event{Actor: s.cliActor(ctx, r.UserID, r.DisplayName, r.ID),
		Action: "cli_token.revoke", TargetType: "cli_token", TargetID: r.ID, Outcome: audit.Success, Details: map[string]any{"reason": why}})
}

// RevokeDeviceToken signs a machine out with its own token.
func (s *Server) RevokeDeviceToken(ctx context.Context, request RevokeDeviceTokenRequestObject) (RevokeDeviceTokenResponseObject, error) {
	limited, err := s.signOutToken(ctx, request.Body.Token)
	if limited {
		return RevokeDeviceToken429JSONResponse{tooManyDevices}, nil
	}
	return RevokeDeviceToken200Response{}, err
}

// signOutToken ends the sign-in that a token belongs to, and says whether the
// client has done that too often.
func (s *Server) signOutToken(ctx context.Context, token string) (limited bool, err error) {
	if s.signInLimited(ctx) {
		return true, nil
	}
	if s.cliTokens == nil {
		return false, nil
	}
	r, err := s.cliTokens.SignOut(ctx, token)
	if errors.Is(err, clitoken.ErrNoToken) {
		return false, nil
	}
	if err == nil {
		s.recordRevoked(ctx, r, "logout")
	}
	return false, err
}

var noDeviceRequest = ErrorJSONResponse{Error: "not_found", Message: "No sign-in waits under this code. Check it, or run iglu login again: a code works once, for 10 minutes."}

// GetDeviceRequest shows a signed-in person which machine waits under a
// code.
func (s *Server) GetDeviceRequest(ctx context.Context, request GetDeviceRequestRequestObject) (GetDeviceRequestResponseObject, error) {
	if _, ok := currentSession(ctx); !ok || s.cliTokens == nil {
		return GetDeviceRequest401JSONResponse{unauthenticated}, nil
	}
	if s.signInLimited(ctx) {
		return GetDeviceRequest429JSONResponse(tooManySignIns), nil
	}
	r, err := s.cliTokens.Pending(ctx, request.UserCode)
	if errors.Is(err, clitoken.ErrNoRequest) {
		return GetDeviceRequest404JSONResponse(noDeviceRequest), nil
	}
	if err != nil {
		return nil, err
	}
	out := DeviceRequest{UserCode: clitoken.NormalCode(request.UserCode), Machine: r.Name, Os: r.OS, Version: r.Version, Scopes: r.Scopes, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt}
	if r.IP.IsValid() {
		out.Ip = new(r.IP.String())
	}
	return GetDeviceRequest200JSONResponse(out), nil
}

// ApproveDeviceRequest signs the waiting machine in as the caller.
func (s *Server) ApproveDeviceRequest(ctx context.Context, request ApproveDeviceRequestRequestObject) (ApproveDeviceRequestResponseObject, error) {
	if refused, err := s.decideDevice(ctx, request.UserCode, true); refused != nil || err != nil {
		return refused, err
	}
	return ApproveDeviceRequest204Response{}, nil
}

// DenyDeviceRequest turns the waiting machine away.
func (s *Server) DenyDeviceRequest(ctx context.Context, request DenyDeviceRequestRequestObject) (DenyDeviceRequestResponseObject, error) {
	if refused, err := s.decideDevice(ctx, request.UserCode, false); refused != nil || err != nil {
		return refused, err
	}
	return DenyDeviceRequest204Response{}, nil
}

func (r refused) VisitApproveDeviceRequestResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDenyDeviceRequestResponse(w http.ResponseWriter) error    { return r.write(w) }

func (s *Server) decideDevice(ctx context.Context, code string, approve bool) (*refused, error) {
	session, ok := currentSession(ctx)
	if !ok || s.cliTokens == nil {
		return &refused{status: http.StatusUnauthorized, body: Error(unauthenticated)}, nil
	}
	if s.signInLimited(ctx) {
		return &refused{status: http.StatusTooManyRequests, body: Error(tooManySignIns)}, nil
	}
	if approve && session.AuthProvider == identity.BreakGlass {
		return &refused{status: http.StatusForbidden, body: Error{Error: "break_glass", Message: "The break-glass account works in the browser only."}}, nil
	}
	r, err := s.cliTokens.Decide(ctx, code, session.UserID, approve)
	if errors.Is(err, clitoken.ErrNoRequest) {
		return &refused{status: http.StatusNotFound, body: Error(noDeviceRequest)}, nil
	}
	if err != nil {
		return nil, err
	}
	action := "cli_login.deny"
	if approve {
		action = "cli_login.approve"
	}
	s.record(ctx, audit.Event{Action: action, TargetType: "user", TargetID: session.UserID, Outcome: audit.Success,
		Details: map[string]any{"scopes": r.Scopes, "os": r.OS, "version": r.Version}})
	return nil, nil
}

// ListMyCliTokens lists the machines signed in as the caller.
func (s *Server) ListMyCliTokens(ctx context.Context, _ ListMyCliTokensRequestObject) (ListMyCliTokensResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyCliTokens401JSONResponse{unauthenticated}, nil
	}
	out := ListMyCliTokens200JSONResponse{Tokens: []CliToken{}}
	if s.cliTokens == nil {
		return out, nil
	}
	list, err := s.cliTokens.Of(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, t := range list {
		row := CliToken{Kind: CliTokenKind(t.Kind), Machine: t.Name, Os: t.OS, Version: t.Version, Scopes: t.Scopes, CreatedAt: t.CreatedAt, LastUsedAt: t.LastUsedAt, ExpiresAt: t.ExpiresAt}
		if err := row.Id.UnmarshalText([]byte(t.ID)); err != nil {
			return nil, err
		}
		if t.IP.IsValid() {
			row.Ip = new(t.IP.String())
		}
		if slices.Contains(t.Scopes, cliapi.ScopeMCPAdmin) {
			until, err := s.identity.AdminUntil(ctx, session.UserID, identity.Provider(t.Confirmed.Provider), t.Confirmed.At)
			if err != nil {
				return nil, err
			}
			if time.Now().Before(until) {
				row.AdminUntil = &until
			}
		}
		out.Tokens = append(out.Tokens, row)
	}
	return out, nil
}

// RevokeMyCliToken signs one of the caller's machines out.
func (s *Server) RevokeMyCliToken(ctx context.Context, request RevokeMyCliTokenRequestObject) (RevokeMyCliTokenResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return RevokeMyCliToken401JSONResponse{unauthenticated}, nil
	}
	found := false
	if s.cliTokens != nil {
		var err error
		if found, err = s.cliTokens.Revoke(ctx, session.UserID, request.Id.String()); err != nil {
			return nil, err
		}
	}
	if !found {
		return RevokeMyCliToken404JSONResponse{Error: "not_found", Message: "That machine is signed out already."}, nil
	}
	s.record(ctx, audit.Event{Action: "cli_token.revoke", TargetType: "cli_token", TargetID: request.Id.String(), Outcome: audit.Success,
		Details: map[string]any{"reason": "profile"}})
	return RevokeMyCliToken204Response{}, nil
}

// ListCliIgloos lists the caller's igloos and sites for the iglu command.
func (s *Server) ListCliIgloos(ctx context.Context, _ ListCliIgloosRequestObject) (ListCliIgloosResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListCliIgloos401JSONResponse{unauthenticated}, nil
	}
	out := ListCliIgloos200JSONResponse{Igloos: []CliIgloo{}, LocalPort: 7700}
	if s.settings != nil {
		if err := s.settings.Decode("hosting.cli_local_port", &out.LocalPort); err != nil {
			return nil, err
		}
	}
	if s.igloos == nil || s.hosting == nil {
		return out, nil
	}
	mine, err := s.igloos.Of(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, ig := range mine {
		sites, l, err := s.hosting.Of(ctx, ig.ID)
		if err != nil {
			return nil, err
		}
		row := CliIgloo{Id: ig.ID.Bytes, Name: ig.Name, Status: ig.Status, StatusDetail: ig.StatusDetail, Sites: []CliSite{}}
		row.Forward.Ports, row.Forward.Allowed, row.Forward.Reason = orEmpty(l.Ports), l.ForwardWhy == "", l.ForwardWhy
		for _, site := range sites {
			o := CliSite{Id: site.ID.Bytes, Name: site.Name, Address: site.Address, Type: site.Type, Exposure: site.Effective, State: site.State}
			if site.Port.Valid {
				o.Port = new(int(site.Port.Int32))
			}
			row.Sites = append(row.Sites, o)
		}
		out.Igloos = append(out.Igloos, row)
	}
	return out, nil
}
