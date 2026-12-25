package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/cliapi"
	"github.com/mchrisgm/iglu-code/internal/clitoken"
	"github.com/mchrisgm/iglu-code/internal/identity"
)

// mcpPath is Iglu's own MCP address (extension spec §50).
const mcpPath = "/mcp"

// An assistant's registration is the client ID itself, sealed, so these hold
// how long that can get.
const (
	maxRedirects   = 5
	maxRedirectURI = 200
)

// GetProtectedResource tells an assistant where to sign in for mcpPath (RFC
// 9728).
func (s *Server) GetProtectedResource(ctx context.Context, _ GetProtectedResourceRequestObject) (GetProtectedResourceResponseObject, error) {
	if s.cliTokens == nil {
		return GetProtectedResource404JSONResponse{noSignInHere}, nil
	}
	return GetProtectedResource200JSONResponse(s.protectedResource(ctx)), nil
}

// GetMcpProtectedResource is GetProtectedResource at the address that RFC 9728
// makes of mcpPath.
func (s *Server) GetMcpProtectedResource(ctx context.Context, _ GetMcpProtectedResourceRequestObject) (GetMcpProtectedResourceResponseObject, error) {
	if s.cliTokens == nil {
		return GetMcpProtectedResource404JSONResponse{noSignInHere}, nil
	}
	return GetMcpProtectedResource200JSONResponse(s.protectedResource(ctx)), nil
}

var noSignInHere = ErrorJSONResponse{Error: "not_found", Message: "AI assistants cannot sign in to this server."}

func (s *Server) protectedResource(ctx context.Context) ProtectedResource {
	at := s.addressOf(ctx)
	return ProtectedResource{Resource: at + mcpPath, ResourceName: "Iglu", AuthorizationServers: []string{at},
		ScopesSupported: cliapi.AssistantScopes, BearerMethodsSupported: []string{"header"}}
}

// GetAuthorizationServer describes Iglu as the authorization server of
// mcpPath (RFC 8414).
func (s *Server) GetAuthorizationServer(ctx context.Context, _ GetAuthorizationServerRequestObject) (GetAuthorizationServerResponseObject, error) {
	if s.cliTokens == nil {
		return GetAuthorizationServer404JSONResponse{noSignInHere}, nil
	}
	at := s.addressOf(ctx)
	return GetAuthorizationServer200JSONResponse{
		Issuer: at, AuthorizationEndpoint: at + "/connect", TokenEndpoint: at + "/api/oauth/token",
		RegistrationEndpoint: at + "/api/oauth/register", RevocationEndpoint: at + "/api/oauth/revoke",
		ResponseTypesSupported: []string{"code"}, ResponseModesSupported: []string{"query"}, GrantTypesSupported: assistantGrants,
		CodeChallengeMethodsSupported: []string{"S256"}, TokenEndpointAuthMethodsSupported: []string{"none"}, RevocationEndpointAuthMethodsSupported: []string{"none"},
		ScopesSupported: cliapi.AssistantScopes, AuthorizationResponseIssParameterSupported: true,
	}, nil
}

var assistantGrants = []string{"authorization_code", cliapi.RefreshGrant}

// registration is what an assistant said about itself.
type registration struct {
	Name      string   `json:"n"`
	Redirects []string `json:"r"`
}

var registrationContext = []byte("assistant.registration")

// redirectTo parses an address that a code may be sent to: HTTPS, or a program
// on the person's own computer.
func redirectTo(address string) (u *url.URL, local, ok bool) {
	u, err := url.Parse(address)
	if err != nil || len(address) > maxRedirectURI || u.Host == "" || u.User != nil || strings.Contains(address, "#") {
		return nil, false, false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	local = u.Hostname() == "localhost" || err == nil && ip.IsLoopback()
	return u, local, u.Scheme == "https" || u.Scheme == "http" && local
}

// sameRedirect compares an address with a registered one. A program on the
// person's computer takes whatever port is free (RFC 8252 §7.3).
func sameRedirect(registered, asked string) bool {
	if registered == asked {
		return true
	}
	a, aLocal, aOK := redirectTo(registered)
	b, bLocal, bOK := redirectTo(asked)
	if !aOK || !bOK || !aLocal || !bLocal {
		return false
	}
	a.Host, b.Host = a.Hostname(), b.Hostname()
	return a.String() == b.String()
}

// RegisterAssistant gives an assistant a client ID (RFC 7591), which holds the
// registration itself: Iglu keeps nothing, so nobody can fill it.
func (s *Server) RegisterAssistant(ctx context.Context, request RegisterAssistantRequestObject) (RegisterAssistantResponseObject, error) {
	if s.signInLimited(ctx) {
		return RegisterAssistant429JSONResponse(tooManyDevices), nil
	}
	refuse := func(code, why string) (RegisterAssistantResponseObject, error) {
		return RegisterAssistant400JSONResponse{OAuthErrorJSONResponse{Error: code, ErrorDescription: why}}, nil
	}
	b := request.Body
	if s.cliTokens == nil || b == nil {
		return refuse("invalid_client_metadata", noSignInHere.Message)
	}
	if len(b.RedirectUris) == 0 || len(b.RedirectUris) > maxRedirects {
		return refuse("invalid_redirect_uri", "Give one to five redirect addresses.")
	}
	for _, r := range b.RedirectUris {
		if _, _, ok := redirectTo(r); !ok {
			return refuse("invalid_redirect_uri", "A redirect address must be HTTPS or on this computer (http://127.0.0.1 or http://localhost), and at most 200 characters long. An assistant with another kind of address can use a key from Profile in Iglu.")
		}
	}
	reg := registration{Name: clitoken.Shown(deref(b.ClientName)), Redirects: b.RedirectUris}
	raw, err := json.Marshal(reg)
	if err != nil {
		return nil, err
	}
	sealed, err := s.keys.Seal(raw, registrationContext)
	if err != nil {
		return nil, err
	}
	return RegisterAssistant201JSONResponse{ClientId: base64.RawURLEncoding.EncodeToString(sealed), ClientName: reg.Name, RedirectUris: reg.Redirects,
		TokenEndpointAuthMethod: "none", GrantTypes: assistantGrants, ResponseTypes: []string{"code"}}, nil
}

// connectAsk is an OAuth authorization request, as the browser brought it to
// /connect.
type connectAsk struct {
	responseType, clientID, redirectURI, challenge, method, scope, resource string
}

var s256 = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// askedToConnect checks an authorization request. A refusal is for the person
// to read: the request may be made up, so the browser is sent nowhere with it.
func (s *Server) askedToConnect(ctx context.Context, a connectAsk) (reg registration, wanted []AssistantRight, no *refused) {
	refuse := func(why string) (registration, []AssistantRight, *refused) {
		return registration{}, nil, &refused{status: http.StatusBadRequest, body: Error{Error: "bad_connect_request", Message: why}}
	}
	sealed, err := base64.RawURLEncoding.DecodeString(a.clientID)
	if err == nil {
		sealed, err = s.keys.Open(sealed, registrationContext)
	}
	if err == nil {
		err = json.Unmarshal(sealed, &reg)
	}
	if err != nil {
		return refuse("This assistant is not registered with this Iglu. Remove Iglu from the assistant and add it again.")
	}
	if !slices.ContainsFunc(reg.Redirects, func(r string) bool { return sameRedirect(r, a.redirectURI) }) {
		return refuse("The answer would go to an address that this assistant did not register, so Iglu gives none.")
	}
	if a.responseType != "code" || a.method != "S256" || !s256.MatchString(a.challenge) {
		return refuse("This assistant signs in in a way that Iglu does not support. It has to use an authorization code with PKCE (S256).")
	}
	if at := s.addressOf(ctx) + mcpPath; a.resource != "" && strings.TrimSuffix(a.resource, "/") != at {
		return refuse("This assistant asks for another address than this Iglu's, which is " + at + ".")
	}
	asked := strings.Fields(a.scope)
	for _, scope := range cliapi.AssistantScopes {
		if scope == cliapi.ScopeMCP || len(asked) == 0 || slices.Contains(asked, scope) {
			wanted = append(wanted, AssistantRight(scope))
		}
	}
	return reg, wanted, nil
}

// assistantRights are what a person can give an assistant now, in the session
// they have, and the level of their policies behind it.
func (s *Server) assistantRights(ctx context.Context, session identity.Session) (McpLevel, []AssistantRight, error) {
	level, _, err := s.mcpAllowed(ctx, session.UserID)
	if err != nil || level == McpLevelOff || session.AuthProvider == identity.BreakGlass {
		return level, []AssistantRight{}, err
	}
	rights := []AssistantRight{Mcp}
	if level != McpLevelFull {
		return level, rights, nil
	}
	rights = append(rights, McpWork)
	admin, err := s.owns(ctx, session, "ListGroups", "")
	if err != nil {
		return level, nil, err
	}
	if s.roles != nil && session.Admin() && !admin {
		held, err := s.roles.Effective(ctx, session.UserID, true)
		if err != nil {
			return level, nil, err
		}
		eligible, err := s.roles.Eligible(ctx, session.UserID, true)
		if err != nil {
			return level, nil, err
		}
		admin = len(held.Names()) > 0 || len(eligible) > 0
	}
	if admin {
		rights = append(rights, McpAdmin)
	}
	return level, rights, nil
}

// both are the rights of a that are also in b.
func both(a, b []AssistantRight) []AssistantRight {
	return slices.DeleteFunc(slices.Clone(a), func(r AssistantRight) bool { return !slices.Contains(b, r) })
}

func (r refused) VisitGetConnectRequestResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitDecideConnectRequestResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitCreateAssistantKeyResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitConfirmMyAssistantResponse(w http.ResponseWriter) error   { return r.write(w) }

var noBreakGlassAssistant = refused{status: http.StatusForbidden, body: Error{Error: "break_glass", Message: "The break-glass account works in the browser only."}}

// GetConnectRequest says what an assistant asks for, for /connect to show.
func (s *Server) GetConnectRequest(ctx context.Context, request GetConnectRequestRequestObject) (GetConnectRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok || s.cliTokens == nil {
		return GetConnectRequest401JSONResponse(unauthenticated), nil
	}
	if session.AuthProvider == identity.BreakGlass {
		return noBreakGlassAssistant, nil
	}
	p := request.Params
	reg, wanted, no := s.askedToConnect(ctx, connectAsk{deref(p.ResponseType), deref(p.ClientId), deref(p.RedirectUri), deref(p.CodeChallenge), deref(p.CodeChallengeMethod), deref(p.Scope), deref(p.Resource)})
	if no != nil {
		return *no, nil
	}
	level, rights, err := s.assistantRights(ctx, session)
	if err != nil {
		return nil, err
	}
	_, local, _ := redirectTo(*p.RedirectUri)
	return GetConnectRequest200JSONResponse{Name: reg.Name, RedirectUri: *p.RedirectUri, OnThisComputer: local, Mcp: level, Rights: both(wanted, rights)}, nil
}

// DecideConnectRequest connects the assistant or turns it away, and says where
// the browser takes the answer.
func (s *Server) DecideConnectRequest(ctx context.Context, request DecideConnectRequestRequestObject) (DecideConnectRequestResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok || s.cliTokens == nil {
		return DecideConnectRequest401JSONResponse(unauthenticated), nil
	}
	if session.AuthProvider == identity.BreakGlass {
		return noBreakGlassAssistant, nil
	}
	if s.signInLimited(ctx) {
		return refused{status: http.StatusTooManyRequests, body: Error(tooManySignIns)}, nil
	}
	b := request.Body
	reg, wanted, no := s.askedToConnect(ctx, connectAsk{b.ResponseType, b.ClientId, b.RedirectUri, b.CodeChallenge, b.CodeChallengeMethod, deref(b.Scope), deref(b.Resource)})
	if no != nil {
		return *no, nil
	}
	back, _, _ := redirectTo(b.RedirectUri) // askedToConnect knows it
	answer := back.Query()
	answer.Set("iss", s.addressOf(ctx)) // RFC 9207
	if b.State != nil {
		answer.Set("state", *b.State)
	}
	e := audit.Event{Action: "assistant.refuse", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success, Details: map[string]any{"name": reg.Name, "redirect_host": back.Host}}
	if b.Approve {
		approval, no, err := s.approval(ctx, session, reg.Name, both(b.Rights, wanted))
		if no != nil || err != nil {
			return no, err
		}
		code, err := s.cliTokens.Connect(ctx, clitoken.Connection{Approval: approval, ClientID: b.ClientId, RedirectURI: b.RedirectUri, Challenge: b.CodeChallenge})
		if err != nil {
			return nil, err
		}
		answer.Set("code", code)
		e.Action, e.Details["rights"] = "assistant.connect", approval.Scopes
	} else {
		answer.Set("error", "access_denied")
	}
	s.record(ctx, e)
	back.RawQuery = answer.Encode()
	return DecideConnectRequest200JSONResponse{Location: back.String()}, nil
}

// approval is what the person of session gives an assistant: these rights, all
// of which their policies must allow.
func (s *Server) approval(ctx context.Context, session identity.Session, name string, rights []AssistantRight) (clitoken.Approval, *refused, error) {
	level, may, err := s.assistantRights(ctx, session)
	if err != nil {
		return clitoken.Approval{}, nil, err
	}
	if level == McpLevelOff {
		return clitoken.Approval{}, &mcpOff, nil
	}
	if len(both(rights, may)) < len(rights) || !slices.Contains(rights, Mcp) {
		return clitoken.Approval{}, &refused{status: http.StatusForbidden, body: Error{Error: "not_entitled", Message: "You cannot give an assistant all of these rights. Load the page again to see which."}}, nil
	}
	a := clitoken.Approval{UserID: session.UserID, Name: name, Confirmed: signInOf(session)}
	for _, scope := range cliapi.AssistantScopes {
		if slices.Contains(rights, AssistantRight(scope)) {
			a.Scopes = append(a.Scopes, scope)
		}
	}
	return a, nil, nil
}

func signInOf(session identity.Session) clitoken.Confirmed {
	return clitoken.Confirmed{Provider: string(session.AuthProvider), At: session.AuthenticatedAt}
}

// GetAssistantToken trades a code or a refresh token for tokens. As for
// GetDeviceToken, only the general limit per client holds it.
func (s *Server) GetAssistantToken(ctx context.Context, request GetAssistantTokenRequestObject) (GetAssistantTokenResponseObject, error) {
	var tokens clitoken.Tokens
	err := error(&clitoken.OAuthError{Code: "unsupported_grant_type", Description: "Send an authorization code or a refresh token."})
	if b := request.Body; b != nil && s.cliTokens != nil {
		switch {
		case b.Resource != nil && strings.TrimSuffix(*b.Resource, "/") != s.addressOf(ctx)+mcpPath:
			err = &clitoken.OAuthError{Code: "invalid_target", Description: "This server gives tokens for " + s.addressOf(ctx) + mcpPath + " only."}
		case b.GrantType == "authorization_code":
			tokens, err = s.cliTokens.RedeemConnection(ctx, deref(b.Code), deref(b.ClientId), deref(b.RedirectUri), deref(b.CodeVerifier), ClientIP(ctx))
			if err == nil {
				s.record(ctx, audit.Event{Actor: s.cliActor(ctx, tokens.UserID, tokens.DisplayName, tokens.ID),
					Action: "cli_token.issue", TargetType: "cli_token", TargetID: tokens.ID, Outcome: audit.Success, Details: map[string]any{"kind": clitoken.App, "scopes": tokens.Scopes}})
			}
		case b.GrantType == cliapi.RefreshGrant:
			tokens, err = s.cliTokens.RefreshConnection(ctx, deref(b.RefreshToken), deref(b.ClientId))
			if r := (*clitoken.OAuthError)(nil); errors.As(err, &r) && r.Reused != nil {
				s.recordRevoked(ctx, *r.Reused, "refresh_token_reused")
			}
		}
	}
	if refusal, ok := oauthRefusal(err); ok {
		return GetAssistantToken400JSONResponse{refusal}, nil
	}
	if err != nil {
		return nil, err
	}
	return GetAssistantToken200JSONResponse{AccessToken: tokens.Access, TokenType: "Bearer", ExpiresIn: int(tokens.ExpiresIn.Seconds()),
		RefreshToken: tokens.Refresh, Scope: strings.Join(tokens.Scopes, " ")}, nil
}

// RevokeAssistantToken disconnects an assistant with its own token.
func (s *Server) RevokeAssistantToken(ctx context.Context, request RevokeAssistantTokenRequestObject) (RevokeAssistantTokenResponseObject, error) {
	limited, err := s.signOutToken(ctx, request.Body.Token)
	if limited {
		return RevokeAssistantToken429JSONResponse{tooManyDevices}, nil
	}
	return RevokeAssistantToken200Response{}, err
}

// CreateAssistantKey makes a key for an assistant by hand (extension spec
// §51.2). Like an SSH key it lasts long, so it needs a recent sign-in.
func (s *Server) CreateAssistantKey(ctx context.Context, request CreateAssistantKeyRequestObject) (CreateAssistantKeyResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok || s.cliTokens == nil {
		return CreateAssistantKey401JSONResponse{unauthenticated}, nil
	}
	if session.AuthProvider == identity.BreakGlass {
		return noBreakGlassAssistant, nil
	}
	b := request.Body
	name := clitoken.Shown(b.Name)
	if name == "" || b.Days < 1 || b.Days > 365 {
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "Give the key a name, and 1 to 365 days."}}, nil
	}
	approval, no, err := s.approval(ctx, session, name, b.Rights)
	if no != nil || err != nil {
		return no, err
	}
	if session.Company && time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	key, err := s.cliTokens.MakeKey(ctx, approval, time.Duration(b.Days)*24*time.Hour)
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "cli_token.issue", TargetType: "cli_token", TargetID: key.ID, Outcome: audit.Success,
		Details: map[string]any{"kind": clitoken.Key, "scopes": approval.Scopes, "name": name, "days": b.Days}})
	return CreateAssistantKey201JSONResponse{Key: key.Access, ExpiresAt: time.Now().Add(key.ExpiresIn).UTC()}, nil
}

// ConfirmMyAssistant gives an assistant the sign-in of this session for the
// person's admin rights (extension spec §52).
func (s *Server) ConfirmMyAssistant(ctx context.Context, request ConfirmMyAssistantRequestObject) (ConfirmMyAssistantResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok || s.cliTokens == nil {
		return ConfirmMyAssistant401JSONResponse{unauthenticated}, nil
	}
	if !session.Admin() || session.AuthProvider == identity.BreakGlass {
		return refused{status: http.StatusForbidden, body: Error{Error: "forbidden", Message: "Admin rights count only with the company sign-in. Sign in with it to confirm."}}, nil
	}
	if time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	found, err := s.cliTokens.Confirm(ctx, session.UserID, request.Id.String(), signInOf(session))
	if err != nil {
		return nil, err
	}
	if !found {
		return ConfirmMyAssistant404JSONResponse{Error: "not_found", Message: "That assistant is disconnected already."}, nil
	}
	s.record(ctx, audit.Event{Action: "assistant.confirm_admin", TargetType: "cli_token", TargetID: request.Id.String(), Outcome: audit.Success})
	return ConfirmMyAssistant204Response{}, nil
}
