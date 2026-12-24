// Package openid signs people in with the firm's own OpenID Connect provider,
// such as Okta, PingOne or authentik: authorisation code flow with PKCE, set
// up from the provider's discovery document (extension spec §34).
package openid

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// Settings is what an admin sets about the provider (identity.oidc_*).
type Settings struct {
	// Issuer names the provider. Every token's iss must equal it exactly.
	Issuer   string
	ClientID string
	Scopes   []string
	// LoginClaim holds the sign-in name.
	LoginClaim string
	// The claims with the groups and the person's place in the firm. Iglu
	// takes nothing from one that is empty.
	GroupsClaim, DepartmentClaim, JobTitleClaim, CostCentreClaim string
}

// Read reads the settings through decode, which is settings.Service.Decode or
// one that answers with values not stored yet.
func Read(decode func(key string, into any) error) (Settings, error) {
	var s Settings
	var groups string
	err := errors.Join(
		decode("identity.oidc_issuer", &s.Issuer), decode("identity.oidc_client_id", &s.ClientID), decode("identity.oidc_scopes", &s.Scopes),
		decode("identity.oidc_login_claim", &s.LoginClaim),
		decode("identity.oidc_groups_source", &groups), decode("identity.oidc_groups_claim", &s.GroupsClaim),
		decode("identity.oidc_department_claim", &s.DepartmentClaim), decode("identity.oidc_job_title_claim", &s.JobTitleClaim),
		decode("identity.oidc_cost_centre_claim", &s.CostCentreClaim),
	)
	if err != nil {
		return Settings{}, fmt.Errorf("openid: %w", err)
	}
	if groups != "claim" {
		s.GroupsClaim = ""
	}
	return s, nil
}

// Hash names these settings, to tell whether a test sign-in ran with them.
func (s Settings) Hash() string {
	raw, _ := json.Marshal(s) // strings only
	sum := sha256.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

const (
	// answerMax bounds what Iglu reads of any answer.
	answerMax = 1 << 20
	// discoveryLasts is how long the discovery document counts: an address
	// in it can move.
	discoveryLasts = 24 * time.Hour
	// discoveryRests is how long a failure to read it counts. People who
	// sign in wait for each other, and one wait can take the client's 10 s.
	discoveryRests = 10 * time.Second
	// subjectMax and groupMax bound a sub (OpenID Connect Core §2) and a
	// group's name (spec §35.3).
	subjectMax, groupMax = 255, 256
	// TryAgain is where AuthURL sends the browser while the provider cannot
	// be reached.
	TryAgain = "/sign-in?error=provider_down"
)

// signedWith are the signatures Iglu takes on an ID token: made with a key
// only the provider has, never with the client secret and never none.
var signedWith = []string{oidc.RS256, oidc.RS384, oidc.RS512, oidc.ES256, oidc.ES384, oidc.ES512, oidc.PS256, oidc.PS384, oidc.PS512, oidc.EdDSA}

// Problem is why the provider could not be used, in Iglu's words. What the
// provider wrote is never in it, but for error codes Iglu knows.
type Problem struct{ Code, Message string }

func (p *Problem) Error() string { return "openid: " + p.Code + ": " + p.Message }

func problem(code, format string, args ...any) error {
	return &Problem{code, fmt.Sprintf(format, args...)}
}

// Provider is the OpenID Connect sign-in provider. It implements
// identity.Authenticator, Reauthenticator and Refresher.
type Provider struct {
	settings         func() Settings
	secret, redirect string
	client           *http.Client

	mu    sync.Mutex
	found *discovered
	// The last failure to read a discovery document.
	failed struct {
		issuer string
		at     time.Time
		err    error
	}
}

// discovered is a provider as its discovery document describes it.
type discovered struct {
	issuer   string
	at       time.Time
	endpoint oauth2.Endpoint
	jwksURL  string
	*oidc.Provider
}

// New returns a provider with the settings that hold at each use, the client
// secret and Iglu's callback address. It contacts nobody until it is used.
func New(settings func() Settings, secret, redirect string) *Provider {
	return &Provider{settings: settings, secret: secret, redirect: redirect, client: &http.Client{
		Timeout:   10 * time.Second,
		Transport: limited{metrics.Transport{System: metrics.To(metrics.OIDC)}},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if r.URL.Scheme != "https" || r.URL.Host != via[0].URL.Host || len(via) > 5 {
				return errors.New("openid: a redirect to another host")
			}
			return nil
		},
	}}
}

// limited cuts every answer at answerMax.
type limited struct{ next http.RoundTripper }

func (l limited) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := l.next.RoundTrip(r)
	if err == nil {
		res.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(res.Body, answerMax), res.Body}
	}
	return res, err
}

// Configured says whether everything is set that a sign-in needs.
func (p *Provider) Configured() bool {
	s := p.settings()
	return s.Issuer != "" && s.ClientID != "" && p.secret != ""
}

// discover reads the discovery document of the issuer that is set now.
func (p *Provider) discover(ctx context.Context, issuer string) (*discovered, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	held := p.found
	if held != nil && held.issuer != issuer {
		held = nil
	}
	if held != nil && time.Since(held.at) < discoveryLasts {
		return held, nil
	}
	err := p.failed.err
	var found *discovered
	if err == nil || p.failed.issuer != issuer || time.Since(p.failed.at) >= discoveryRests {
		found, err = p.fetch(ctx, issuer)
		p.failed.issuer, p.failed.at, p.failed.err = issuer, time.Now(), err
	}
	if err != nil {
		if held != nil {
			return held, nil // the addresses known until now may still work
		}
		return nil, err
	}
	p.found = found
	return found, nil
}

func (p *Provider) fetch(ctx context.Context, issuer string) (*discovered, error) {
	if !https(issuer) {
		return nil, problem("issuer", "The issuer must be an https address.")
	}
	// The answer is for everybody, so one browser that leaves must not spoil
	// it. The key set outlives this request as well.
	ctx = context.WithoutCancel(ctx)
	var doc struct {
		oidc.ProviderConfig
		AuthMethods []string `json:"token_endpoint_auth_methods_supported"`
	}
	if err := p.getJSON(ctx, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", &doc); err != nil {
		return nil, problem("discovery", "The provider's discovery document cannot be read: %v.", err)
	}
	switch {
	case doc.IssuerURL != issuer:
		return nil, problem("issuer", "The provider names itself differently from the issuer that is set. Check its spelling and whether it ends with a slash.")
	case !https(doc.AuthURL) || !https(doc.TokenURL) || !https(doc.JWKSURL) || doc.UserInfoURL != "" && !https(doc.UserInfoURL):
		return nil, problem("discovery", "An address in the provider's discovery document is missing or not https.")
	}
	doc.Algorithms = nil // signedWith decides
	style := oauth2.AuthStyleInHeader
	if len(doc.AuthMethods) > 0 && !slices.Contains(doc.AuthMethods, "client_secret_basic") {
		style = oauth2.AuthStyleInParams
	}
	provider := doc.NewProvider(oidc.ClientContext(ctx, p.client))
	return &discovered{issuer: issuer, at: time.Now(), jwksURL: doc.JWKSURL, Provider: provider,
		endpoint: oauth2.Endpoint{AuthURL: doc.AuthURL, TokenURL: doc.TokenURL, AuthStyle: style}}, nil
}

func https(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// getJSON reads a public document. Its errors hold nothing the server wrote.
func (p *Provider) getJSON(ctx context.Context, address string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return errors.New("its address is not valid")
	}
	res, err := p.client.Do(req)
	if err != nil {
		if wrong, ok := errors.AsType[*url.Error](err); ok {
			err = wrong.Err
		}
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	if json.NewDecoder(res.Body).Decode(into) != nil {
		return errors.New("it is not JSON, or too large")
	}
	return nil
}

// Ready checks that the provider's signing keys can be fetched, so sign-in
// works (spec §38.3). Call it through a cache.
func (p *Provider) Ready(ctx context.Context) error {
	if !p.Configured() {
		return nil
	}
	found, err := p.discover(ctx, p.settings().Issuer)
	if err != nil {
		return err
	}
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := p.getJSON(ctx, found.jwksURL, &set); err != nil {
		return problem("keys", "The provider's signing keys cannot be read: %v.", err)
	}
	if len(set.Keys) == 0 {
		return problem("keys", "The provider publishes no signing keys.")
	}
	return nil
}

func (p *Provider) oauth(s Settings, found *discovered) *oauth2.Config {
	scopes := s.Scopes
	if !slices.Contains(scopes, oidc.ScopeOpenID) {
		scopes = append([]string{oidc.ScopeOpenID}, scopes...)
	}
	return &oauth2.Config{ClientID: s.ClientID, ClientSecret: p.secret, RedirectURL: p.redirect, Endpoint: found.endpoint, Scopes: scopes}
}

// nonce is the OpenID Connect nonce for a login secret. It is derived apart
// from the PKCE challenge, so neither value reveals the other or the secret.
func nonce(secret string) string {
	sum := sha256.Sum256([]byte("iglu oidc nonce:" + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthURL implements identity.Authenticator. The login secret is the PKCE
// verifier; only its SHA-256 challenge goes into the address.
func (p *Provider) AuthURL(state, secret string) string { return p.authURL(state, secret) }

// FreshAuthURL implements identity.Reauthenticator. The browser could drop
// the parameters, so what proves a fresh sign-in is the auth_time that
// Exchange reads. Sending max_age obliges the provider to put it in the token
// (OpenID Connect Core §3.1.2.1).
func (p *Provider) FreshAuthURL(state, secret string) string {
	return p.authURL(state, secret, oauth2.SetAuthURLParam("prompt", "login"), oauth2.SetAuthURLParam("max_age", "0"))
}

func (p *Provider) authURL(state, secret string, more ...oauth2.AuthCodeOption) string {
	s := p.settings()
	found, err := p.discover(context.Background(), s.Issuer) // the client has a time limit
	if err != nil {
		slog.Warn("cannot reach the OpenID Connect provider", "event", "auth.oidc_unreachable", "error", err.Error())
		return TryAgain
	}
	return p.oauth(s, found).AuthCodeURL(state, append(more, oauth2.S256ChallengeOption(secret), oidc.Nonce(nonce(secret)))...)
}

// Exchange implements identity.Authenticator: it redeems the code, then
// accepts the ID token only if its signature, issuer, audience, expiry and
// nonce all check out.
func (p *Provider) Exchange(ctx context.Context, code, secret string) (identity.Profile, error) {
	s := p.settings()
	ctx = oidc.ClientContext(ctx, p.client) // also the oauth2 HTTP client key
	found, err := p.discover(ctx, s.Issuer)
	if err != nil {
		return identity.Profile{}, err
	}
	token, err := p.oauth(s, found).Exchange(ctx, code, oauth2.VerifierOption(secret))
	if err != nil {
		return identity.Profile{}, tokenProblem(err)
	}
	if raw, _ := token.Extra("id_token").(string); raw == "" {
		return identity.Profile{}, problem("id_token", "The provider sent no ID token. Its application must allow the openid scope.")
	}
	idToken, claims, err := p.claims(ctx, s, found, token)
	if err != nil {
		return identity.Profile{}, err
	}
	if idToken.Nonce == "" || idToken.Nonce != nonce(secret) {
		return identity.Profile{}, problem("nonce", "The ID token belongs to another sign-in.")
	}
	login := claims.text(s.LoginClaim)
	if login == "" {
		return identity.Profile{}, problem("login_claim", "The provider sent no %q, the claim that is set as the sign-in name.", s.LoginClaim)
	}
	profile := identity.Profile{
		Provider:     identity.OIDC,
		Subject:      identity.OIDCSubject(s.Issuer, idToken.Subject),
		Login:        login,
		DisplayName:  cmp.Or(claims.text("name"), login),
		RefreshToken: token.RefreshToken,
		RefreshLasts: lasts(token),
		Directory:    claims.directory(s),
	}
	if verified, _ := claims["email_verified"].(bool); verified {
		profile.Email = claims.text("email")
	}
	// Here a missing claim means no groups (spec §34.2).
	profile.Groups, _ = claims.groups(s.GroupsClaim)
	profile.GroupsCut = claims.groupsCut(s.GroupsClaim)
	if at, ok := claims["auth_time"].(float64); ok && at > 0 {
		profile.AuthenticatedAt = time.Unix(int64(at), 0)
	}
	return profile, nil
}

// Refresh implements identity.Refresher. The provider answers invalid_grant
// when the account or its sign-ins are gone (spec §34.3); only that is
// identity.ErrRevoked.
func (p *Provider) Refresh(ctx context.Context, refreshToken string) (identity.Refreshed, error) {
	if !p.Configured() {
		return identity.Refreshed{}, problem("settings", "The provider is not set up.")
	}
	s := p.settings()
	ctx = oidc.ClientContext(ctx, p.client)
	found, err := p.discover(ctx, s.Issuer)
	if err != nil {
		return identity.Refreshed{}, err
	}
	token, err := p.oauth(s, found).TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken}).Token()
	if refused, ok := errors.AsType[*oauth2.RetrieveError](err); ok && refused.ErrorCode == "invalid_grant" {
		return identity.Refreshed{}, fmt.Errorf("openid: refresh refused (invalid_grant): %w", identity.ErrRevoked)
	}
	if err != nil {
		return identity.Refreshed{}, tokenProblem(err)
	}
	// With no new refresh token in the answer, the old one stays valid.
	now := identity.Refreshed{RefreshToken: token.RefreshToken}
	idToken, claims, err := p.claims(ctx, s, found, token)
	if err != nil {
		return now, err
	}
	now.Directory = claims.directory(s)
	var told bool
	if now.Groups, told = claims.groups(s.GroupsClaim); !told {
		now.GroupsUnknown = true
	}
	subject := claims.text("sub") // of the userinfo answer
	if idToken != nil {
		subject = idToken.Subject
	}
	if subject != "" {
		now.Subject = identity.OIDCSubject(s.Issuer, subject)
	}
	return now, nil
}

// claims returns what the provider says about the person: the claims of the
// token answer's ID token, checked, and what only the userinfo address has of
// those that Iglu is set to read. Many providers keep groups and names out of
// the ID token. A refresh may bring no ID token; then the first is nil.
func (p *Provider) claims(ctx context.Context, s Settings, found *discovered, token *oauth2.Token) (*oidc.IDToken, claimSet, error) {
	var idToken *oidc.IDToken
	claims := claimSet{}
	if raw, _ := token.Extra("id_token").(string); raw != "" {
		var err error
		if idToken, err = found.Verifier(&oidc.Config{ClientID: s.ClientID, SupportedSigningAlgs: signedWith}).Verify(ctx, raw); err != nil {
			return nil, nil, idTokenProblem(err)
		}
		if idToken.Claims(&claims) != nil || idToken.Subject == "" || len(idToken.Subject) > subjectMax {
			return nil, nil, problem("id_token", "The ID token does not say whose it is.")
		}
		// A token for several clients names the one it was issued to
		// (OpenID Connect Core §3.1.3.7).
		if len(idToken.Audience) > 1 && claims.text("azp") != s.ClientID {
			return nil, nil, problem("audience", "The ID token was issued to another client.")
		}
	}
	missing := slices.ContainsFunc([]string{s.LoginClaim, "name", "email", s.GroupsClaim, s.DepartmentClaim, s.JobTitleClaim, s.CostCentreClaim},
		func(name string) bool { _, has := claims[name]; return name != "" && !has })
	if !missing || found.UserInfoEndpoint() == "" {
		return idToken, claims, nil
	}
	info, err := found.UserInfo(ctx, oauth2.StaticTokenSource(token))
	if err != nil {
		return nil, nil, problem("userinfo", "The provider's userinfo address gave no answer that Iglu can read.")
	}
	more := claimSet{}
	if info.Claims(&more) != nil || info.Subject == "" || idToken != nil && info.Subject != idToken.Subject {
		// It must be about the same person (OpenID Connect Core §5.3.2).
		return nil, nil, problem("userinfo", "The provider's userinfo address answered about another person.")
	}
	if _, has := claims["email"]; has {
		delete(more, "email_verified") // it is about the other address
	}
	for name, value := range more {
		if _, has := claims[name]; !has {
			claims[name] = value
		}
	}
	return idToken, claims, nil
}

// claimSet is what a provider says about a person, by claim name.
type claimSet map[string]any

func (c claimSet) text(name string) string {
	s, _ := c[name].(string)
	return strings.TrimSpace(s)
}

// directory is the person's place in the firm, or nil when no claim is set
// for it or none was sent.
func (c claimSet) directory(s Settings) *identity.Directory {
	d := identity.Directory{Department: c.text(s.DepartmentClaim), JobTitle: c.text(s.JobTitleClaim), CostCentre: c.text(s.CostCentreClaim)}
	if d == (identity.Directory{}) {
		return nil
	}
	return &d
}

// groups reads the groups claim: names or ids, matched exactly. told is false
// when it is not there.
func (c claimSet) groups(claim string) (groups []identity.ExternalGroup, told bool) {
	if claim == "" {
		return nil, true // set to take none from the token
	}
	value, has := c[claim]
	if !has || value == nil {
		return nil, false
	}
	list, ok := value.([]any)
	if !ok {
		list = []any{value} // some providers send a single group bare
	}
	for _, v := range list {
		if name, _ := v.(string); name != "" && len([]rune(name)) <= groupMax {
			groups = append(groups, identity.ExternalGroup{ID: name, Name: name})
		}
	}
	return groups, true
}

// groupsCut guesses whether the provider left groups out: it says so with a
// distributed claim (OpenID Connect Core §5.6.2), or the list ends at a round
// number, as the limits of providers do.
func (c claimSet) groupsCut(claim string) bool {
	if elsewhere, _ := c["_claim_names"].(map[string]any); elsewhere[claim] != nil {
		return true
	}
	list, _ := c[claim].([]any)
	return len(list) >= 100 && len(list)%50 == 0
}

// lasts is how long the refresh token does, where the provider says so. No
// standard names the field; these two are in use.
func lasts(token *oauth2.Token) time.Duration {
	for _, field := range []string{"refresh_token_expires_in", "refresh_expires_in"} {
		if seconds, ok := token.Extra(field).(float64); ok && seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
	}
	return 0
}

// known are the error codes of OAuth 2.0 (RFC 6749 §4.1.2.1 and §5.2) and of
// OpenID Connect Core §3.1.2.6.
var known = []string{
	"invalid_request", "invalid_client", "invalid_grant", "unauthorized_client", "unsupported_grant_type", "invalid_scope",
	"access_denied", "unsupported_response_type", "server_error", "temporarily_unavailable",
	"interaction_required", "login_required", "account_selection_required", "consent_required",
	"invalid_request_uri", "invalid_request_object", "request_not_supported", "request_uri_not_supported", "registration_not_supported",
}

// KnownCode is an error code from the provider if it is one of the standards'
// own, and "unknown" otherwise: the text comes from outside.
func KnownCode(code string) string {
	if slices.Contains(known, code) {
		return code
	}
	return "unknown"
}

func tokenProblem(err error) error {
	if refused, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		return problem("token", "The provider refused to issue tokens (HTTP %d, error %s).", refused.Response.StatusCode, KnownCode(refused.ErrorCode))
	}
	return problem("token", "The provider's token address gave no answer that Iglu can read.")
}

// idTokenProblem says which check an ID token failed. The library tells them
// apart in its text alone, and that repeats what the token says.
func idTokenProblem(err error) error {
	if _, expired := errors.AsType[*oidc.TokenExpiredError](err); expired {
		return problem("expired", "The ID token has expired. Check the clocks of both servers.")
	}
	for _, check := range [][3]string{
		{"failed to verify signature", "signature", "The ID token's signature does not check out."},
		{"malformed jwt", "signature", "The ID token is not signed in a way that Iglu accepts."},
		{"different provider", "issuer", "The ID token names another issuer."},
		{"expected audience", "audience", "The ID token was issued to another client."},
		{"nbf", "expired", "The ID token is not valid yet. Check the clocks of both servers."},
	} {
		if strings.Contains(err.Error(), check[0]) {
			return &Problem{check[1], check[2]}
		}
	}
	return problem("id_token", "The ID token cannot be read.")
}
