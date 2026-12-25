// Package entra signs people in with Microsoft Entra ID: OpenID Connect,
// authorisation code flow with PKCE, for one tenant (spec §4).
package entra

import (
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
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// DefaultAuthority is Microsoft's public cloud sign-in host.
const DefaultAuthority = "https://login.microsoftonline.com"

// DefaultGraphURL is Microsoft Graph in the public cloud.
const DefaultGraphURL = "https://graph.microsoft.com"

// Config is the app registration Iglu signs in through.
type Config struct {
	// Authority is the sign-in host; empty means DefaultAuthority.
	Authority    string
	TenantID     string
	ClientID     string
	ClientSecret string
	// RedirectURL is Iglu's callback, registered on the app registration.
	RedirectURL string
	// GraphURL is Microsoft Graph; empty means DefaultGraphURL.
	GraphURL string
	// AzureDevOps asks for read access to Azure DevOps code as the person
	// (spec §10), for listing and cloning their repositories.
	AzureDevOps bool
}

// AzureDevOpsScope is the delegated scope for reading Azure DevOps code:
// the Azure DevOps resource id with vso.code. Microsoft Entra apps use the
// same scopes as Azure DevOps OAuth (checked in Microsoft's Azure DevOps
// docs, "Authorize access to REST APIs with OAuth 2.0").
const AzureDevOpsScope = "499b84ac-1321-427f-aa17-267ca6975798/vso.code"

// Provider is the Microsoft sign-in provider. It implements
// identity.Authenticator.
type Provider struct {
	tenant string
	issuer string
	graph  string
	oauth  oauth2.Config
	client *http.Client
	// azureDevOps: also ask for, and refresh, an Azure DevOps token.
	azureDevOps bool

	noManager sync.Once // says only once that Graph refuses to name managers

	mu       sync.Mutex
	verifier *oidc.IDTokenVerifier // set once discovery has succeeded
	jwksURL  string                // the signing keys' address, from discovery
}

// New returns a provider. It does not contact Microsoft until the first
// sign-in, so Iglu can start while Microsoft is unreachable.
func New(cfg Config) *Provider {
	authority := cfg.Authority
	if authority == "" {
		authority = DefaultAuthority
	}
	base := authority + "/" + cfg.TenantID
	graph := cfg.GraphURL
	if graph == "" {
		graph = DefaultGraphURL
	}
	// User.ReadBasic.All lets an admin look up people they invite (spec
	// §4.2); it needs no admin consent.
	scopes := []string{oidc.ScopeOpenID, oidc.ScopeProfile, oidc.ScopeEmail, oidc.ScopeOfflineAccess, "User.Read", "User.ReadBasic.All"}
	if cfg.AzureDevOps {
		// Consent for both resources at once; Graph stays first so the
		// code and plain refreshes are redeemed for Graph.
		scopes = append(scopes, AzureDevOpsScope)
	}
	return &Provider{
		azureDevOps: cfg.AzureDevOps,
		graph:       graph,
		tenant:      cfg.TenantID,
		issuer:      base + "/v2.0",
		oauth: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			// The endpoints as Microsoft documents them for a single tenant.
			Endpoint: oauth2.Endpoint{
				AuthURL:   base + "/oauth2/v2.0/authorize",
				TokenURL:  base + "/oauth2/v2.0/token",
				AuthStyle: oauth2.AuthStyleInParams,
			},
			// offline_access brings the refresh token Iglu keeps (sealed) to
			// check the account later; User.Read is for the Graph profile.
			Scopes: scopes,
		},
		client: &http.Client{Timeout: 10 * time.Second, Transport: metrics.Transport{System: func(r *http.Request) string {
			if strings.HasPrefix(graph, r.URL.Scheme+"://"+r.URL.Host) {
				return metrics.Graph
			}
			return metrics.Entra
		}}},
	}
}

// nonce is the OpenID Connect nonce for a login secret. It is derived apart
// from the PKCE challenge, so neither value reveals the other or the secret.
func nonce(secret string) string {
	sum := sha256.Sum256([]byte("iglu oidc nonce:" + secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// AuthURL implements identity.Authenticator. The login secret is the PKCE
// verifier; only its SHA-256 challenge goes into the address.
func (p *Provider) AuthURL(state, secret string) string {
	return p.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(secret), oidc.Nonce(nonce(secret)))
}

// FreshAuthURL implements identity.Reauthenticator. prompt=login makes
// Microsoft ask for credentials again, "negating single sign-on". The
// browser could drop the parameter, so what proves a fresh sign-in is the
// auth_time claim that Exchange reads, never this request.
func (p *Provider) FreshAuthURL(state, secret string) string {
	return p.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(secret), oidc.Nonce(nonce(secret)), oauth2.SetAuthURLParam("prompt", "login"))
}

// Exchange implements identity.Authenticator: it redeems the code, then
// accepts the ID token only if its signature, issuer, audience, expiry,
// nonce and tenant all check out.
func (p *Provider) Exchange(ctx context.Context, code, secret string) (identity.Profile, error) {
	ctx = oidc.ClientContext(ctx, p.client) // also the oauth2 HTTP client key
	verifier, err := p.idTokenVerifier(ctx)
	if err != nil {
		return identity.Profile{}, err
	}
	token, err := p.oauth.Exchange(ctx, code, oauth2.VerifierOption(secret))
	if err != nil {
		return identity.Profile{}, fmt.Errorf("entra: redeem code: %w", err)
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return identity.Profile{}, errors.New("entra: the token response has no id_token")
	}
	idToken, err := verifier.Verify(ctx, raw)
	if err != nil {
		return identity.Profile{}, fmt.Errorf("entra: id token: %w", err)
	}
	var claims struct {
		TenantID string `json:"tid"`
		ObjectID string `json:"oid"`
		Name     string `json:"name"`
		Username string `json:"preferred_username"`
		Email    string `json:"email"`
		// AuthTime is an optional claim the app registration must turn on.
		AuthTime int64 `json:"auth_time"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return identity.Profile{}, fmt.Errorf("entra: id token claims: %w", err)
	}
	switch {
	case idToken.Nonce == "" || idToken.Nonce != nonce(secret):
		return identity.Profile{}, errors.New("entra: the id token belongs to another sign-in (nonce)")
	case claims.TenantID != p.tenant:
		return identity.Profile{}, errors.New("entra: the id token is from another tenant")
	case claims.ObjectID == "":
		return identity.Profile{}, errors.New("entra: the id token has no oid")
	}
	groups, err := p.groups(ctx, token.AccessToken)
	if err != nil {
		return identity.Profile{}, err
	}
	directory, err := p.directory(ctx, token.AccessToken)
	if err != nil {
		return identity.Profile{}, err
	}
	profile := identity.Profile{
		Groups:    groups,
		Directory: directory,
		Provider:  identity.Microsoft,
		// oid is the immutable account ID. Names and addresses change and
		// must never identify anyone (spec §4).
		Subject:      claims.ObjectID,
		Login:        claims.Username,
		DisplayName:  claims.Name,
		Email:        claims.Email,
		RefreshToken: token.RefreshToken,
	}
	if claims.AuthTime > 0 {
		profile.AuthenticatedAt = time.Unix(claims.AuthTime, 0)
	}
	return profile, nil
}

// stsCode is Microsoft's own error number at the start of an error description.
var stsCode = regexp.MustCompile(`^AADSTS\d+`)

// Refresh implements identity.Refresher. Microsoft answers invalid_grant
// when the account is disabled or removed or its sign-ins were revoked
// (spec §4); only that is identity.ErrRevoked.
func (p *Provider) Refresh(ctx context.Context, refreshToken string) (identity.Refreshed, error) {
	ctx = oidc.ClientContext(ctx, p.client)
	token, err := p.oauth.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken}).Token()
	var refused *oauth2.RetrieveError
	switch {
	case errors.As(err, &refused) && refused.ErrorCode == "invalid_grant":
		// Only the error number is kept: the rest of the text is Microsoft's.
		return identity.Refreshed{}, fmt.Errorf("entra: refresh refused (invalid_grant %s): %w", stsCode.FindString(refused.ErrorDescription), identity.ErrRevoked)
	case errors.As(err, &refused):
		return identity.Refreshed{}, fmt.Errorf("entra: refresh: status %d, error %q", refused.Response.StatusCode, refused.ErrorCode)
	case err != nil:
		return identity.Refreshed{}, fmt.Errorf("entra: refresh: %w", err)
	}
	// With no new refresh token in the answer, the old one stays valid.
	now := identity.Refreshed{RefreshToken: token.RefreshToken}
	if now.Groups, err = p.groups(ctx, token.AccessToken); err != nil {
		return now, err
	}
	if now.Directory, err = p.directory(ctx, token.AccessToken); err != nil {
		return now, err
	}
	if p.azureDevOps {
		p.addAzureDevOps(ctx, &now, refreshToken)
	}
	return now, nil
}

// addAzureDevOps redeems the refresh token again for an Azure DevOps token:
// one refresh token serves every resource the person consented to, and the
// scope picks the resource. A refusal (say, no consent yet) is logged and
// leaves no token, so the person is asked to sign in again when listing
// repositories; it never counts against the account.
func (p *Provider) addAzureDevOps(ctx context.Context, now *identity.Refreshed, old string) {
	rt := now.RefreshToken
	if rt == "" {
		rt = old
	}
	got, err := p.ResourceToken(ctx, rt, AzureDevOpsScope)
	if err != nil {
		slog.Warn("entra: no Azure DevOps token", "event", "entra.ado_token_failed", "error", err.Error())
		return
	}
	now.AccessToken, now.AccessExpiry = got.AccessToken, got.AccessExpiry
	if got.RefreshToken != "" {
		now.RefreshToken = got.RefreshToken
	}
}

// ResourceToken redeems the refresh token for an access token to another
// resource the person consented to, such as Azure DevOps or Azure SQL for a
// data source (spec §8.2 entra_token, §10). The answer's RefreshToken, when
// not empty, replaces the one held. Microsoft's invalid_grant is
// identity.ErrRevoked; only its error number is kept, as the rest of the
// text is Microsoft's.
func (p *Provider) ResourceToken(ctx context.Context, refreshToken, scope string) (identity.Refreshed, error) {
	form := url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}, "scope": {scope + " " + oidc.ScopeOfflineAccess},
		"client_id": {p.oauth.ClientID}, "client_secret": {p.oauth.ClientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.oauth.Endpoint.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return identity.Refreshed{}, fmt.Errorf("entra: token for %s: %w", scope, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := p.client.Do(req)
	if err != nil {
		return identity.Refreshed{}, fmt.Errorf("entra: token for %s: %w", scope, err)
	}
	defer func() { _ = res.Body.Close() }()
	var got struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
		Error        string `json:"error"`
		Description  string `json:"error_description"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&got)
	switch {
	case got.Error == "invalid_grant":
		return identity.Refreshed{}, fmt.Errorf("entra: token for %s refused (invalid_grant %s): %w", scope, stsCode.FindString(got.Description), identity.ErrRevoked)
	case err != nil || res.StatusCode != http.StatusOK || got.AccessToken == "":
		return identity.Refreshed{}, fmt.Errorf("entra: no token for %s: status %d, error %q %s", scope, res.StatusCode, got.Error, stsCode.FindString(got.Description))
	}
	return identity.Refreshed{AccessToken: got.AccessToken, AccessExpiry: time.Now().Add(time.Duration(got.ExpiresIn) * time.Second), RefreshToken: got.RefreshToken}, nil
}

// directory asks Microsoft Graph, as the person, what the firm's directory
// says about them: department, job title, cost centre and manager (spec §4).
func (p *Provider) directory(ctx context.Context, accessToken string) (*identity.Directory, error) {
	var me struct {
		Department    string `json:"department"`
		JobTitle      string `json:"jobTitle"`
		UserType      string `json:"userType"`
		PrincipalName string `json:"userPrincipalName"`
		Mail          string `json:"mail"`
		OrgData       *struct {
			CostCenter string `json:"costCenter"`
		} `json:"employeeOrgData"`
	}
	// Graph returns these only when they are selected by name. The last
	// three decide whether a sign-in may claim an invitation (spec §4.2).
	status, err := p.graphGet(ctx, accessToken, "/v1.0/me?$select=department,jobTitle,employeeOrgData,userType,userPrincipalName,mail", &me)
	if err != nil {
		return nil, fmt.Errorf("entra: profile: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("entra: profile: status %d", status)
	}
	d := &identity.Directory{Department: me.Department, JobTitle: me.JobTitle, UserType: me.UserType, PrincipalName: me.PrincipalName, Mail: me.Mail}
	if me.OrgData != nil {
		d.CostCentre = me.OrgData.CostCenter
	}
	var manager struct {
		ID string `json:"id"`
	}
	status, err = p.graphGet(ctx, accessToken, "/v1.0/me/manager?$select=id", &manager)
	switch {
	case err != nil:
		return nil, fmt.Errorf("entra: manager: %w", err)
	case status == http.StatusOK:
		d.ManagerSubject = manager.ID
	case status == http.StatusNotFound:
		// Nobody is assigned as this person's manager.
	case status == http.StatusForbidden:
		// Graph documents User.Read.All as the least permission for this
		// call, and Iglu asks for User.Read as the spec says. A token carries
		// every permission granted for Graph, so an admin who grants the app
		// User.Read.All has managers named (docs/admin/sign-in-microsoft.md).
		p.noManager.Do(func() {
			slog.Warn("Microsoft Graph refuses to say who people's managers are; grant the app User.Read.All", "event", "entra.manager_refused")
		})
	default:
		return nil, fmt.Errorf("entra: manager: status %d", status)
	}
	return d, nil
}

// DirectoryUser is a member account found in the directory.
type DirectoryUser struct{ ObjectID, Name, Department string }

// FindUser looks a member account up by email as whoever accessToken is
// for (spec §4.2): by user principal name, primary mail or a proxy
// address. Guests are never found, and neither is an email two accounts
// share. With User.ReadBasic.All the proxy addresses may not be
// searchable; Graph then refuses the filter, and Iglu asks again without
// them.
func (p *Provider) FindUser(ctx context.Context, accessToken, email string) (DirectoryUser, bool, error) {
	quoted := strings.ReplaceAll(email, "'", "''") // OData string literal
	clauses := []string{"userPrincipalName eq '" + quoted + "'", "mail eq '" + quoted + "'"}
	var found struct {
		Value []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
			Department  string `json:"department"`
			UserType    string `json:"userType"`
		} `json:"value"`
	}
	for _, proxy := range []bool{true, false} {
		filter := clauses
		if proxy {
			filter = append(filter, "proxyAddresses/any(x:x eq 'smtp:"+quoted+"')")
		}
		query := url.Values{"$filter": {strings.Join(filter, " or ")}, "$select": {"id,displayName,department,userType"}, "$top": {"2"}}
		status, err := p.graphGet(ctx, accessToken, "/v1.0/users?"+query.Encode(), &found)
		switch {
		case err != nil:
			return DirectoryUser{}, false, fmt.Errorf("entra: find user: %w", err)
		case status == http.StatusOK:
		case proxy && (status == http.StatusBadRequest || status == http.StatusForbidden):
			continue
		default:
			return DirectoryUser{}, false, fmt.Errorf("entra: find user: status %d", status)
		}
		if len(found.Value) != 1 || found.Value[0].ID == "" || strings.EqualFold(found.Value[0].UserType, "Guest") {
			return DirectoryUser{}, false, nil
		}
		u := found.Value[0]
		return DirectoryUser{ObjectID: u.ID, Name: u.DisplayName, Department: u.Department}, true, nil
	}
	return DirectoryUser{}, false, nil // unreachable: the second pass always returns
}

// AppToken is a Graph token for Iglu itself (client credentials), for a
// tenant that granted the app User.Read.All to look people up without an
// admin's sign-in (spec §4.2).
func (p *Provider) AppToken(ctx context.Context) (string, error) {
	cfg := clientcredentials.Config{ClientID: p.oauth.ClientID, ClientSecret: p.oauth.ClientSecret, TokenURL: p.oauth.Endpoint.TokenURL,
		Scopes: []string{p.graph + "/.default"}, AuthStyle: oauth2.AuthStyleInParams}
	tok, err := cfg.Token(oidc.ClientContext(ctx, p.client))
	if err != nil {
		return "", fmt.Errorf("entra: app token: %w", err)
	}
	return tok.AccessToken, nil
}

// graphGet reads one small JSON answer from Graph into v, which is filled
// only on 200.
func (p *Provider) graphGet(ctx context.Context, accessToken, path string, v any) (status int, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.graph+path, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	res, err := p.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return res.StatusCode, nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(v); err != nil {
		return res.StatusCode, fmt.Errorf("reading the answer: %w", err)
	}
	return res.StatusCode, nil
}

// groups asks Microsoft Graph, as the person, for every security group they
// are in, nested ones included. Asking Graph and not the ID token avoids the
// limit on groups a token can carry (spec §4). The access token is for Graph
// because User.Read is the only resource scope Iglu asks for.
func (p *Provider) groups(ctx context.Context, accessToken string) ([]identity.ExternalGroup, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.graph+"/v1.0/me/getMemberObjects", strings.NewReader(`{"securityEnabledOnly":true}`))
	if err != nil {
		return nil, fmt.Errorf("entra: groups: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Content-Type", "application/json")
	res, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("entra: groups: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("entra: groups: status %d", res.StatusCode)
	}
	var answer struct {
		Value []string `json:"value"`
	}
	// An id is 36 characters, so 4 MiB holds about a hundred thousand.
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&answer); err != nil {
		return nil, fmt.Errorf("entra: groups: reading the answer: %w", err)
	}
	groups := make([]identity.ExternalGroup, 0, len(answer.Value))
	seen := map[string]bool{}
	for _, id := range answer.Value {
		if id != "" && !seen[id] {
			seen[id] = true
			groups = append(groups, identity.ExternalGroup{ID: id})
		}
	}
	return groups, nil
}

// idTokenVerifier reads the tenant's discovery document on first use, which
// gives the signing keys' address. The keys are cached and fetched again
// when a token names one that is not known. A failure is not cached.
func (p *Provider) idTokenVerifier(ctx context.Context) (*oidc.IDTokenVerifier, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.verifier != nil {
		return p.verifier, nil
	}
	// The key set outlives this request, so it must not hold its context.
	discovered, err := oidc.NewProvider(oidc.ClientContext(context.WithoutCancel(ctx), p.client), p.issuer)
	if err != nil {
		return nil, fmt.Errorf("entra: discovery: %w", err)
	}
	var claims struct {
		JWKS string `json:"jwks_uri"`
	}
	if err := discovered.Claims(&claims); err != nil {
		return nil, fmt.Errorf("entra: discovery: %w", err)
	}
	p.verifier, p.jwksURL = discovered.Verifier(&oidc.Config{ClientID: p.oauth.ClientID}), claims.JWKS
	return p.verifier, nil
}

// Ready checks that the tenant's signing keys can be fetched, so sign-in
// works (spec §19.1, "Entra JWKS cached"). Call it through a cache.
func (p *Provider) Ready(ctx context.Context) error {
	if _, err := p.idTokenVerifier(ctx); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.jwksURL, nil)
	if err != nil {
		return fmt.Errorf("entra: keys: %w", err)
	}
	res, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("entra: keys: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&set) != nil || len(set.Keys) == 0 {
		return fmt.Errorf("entra: keys: no signing keys (HTTP %d)", res.StatusCode)
	}
	return nil
}

var (
	// policyCodes are the Entra errors that mean a conditional access policy
	// stopped the sign-in: MFA required or not registered, an unmet external
	// challenge, and the device and location rules (AADSTS530xx).
	policyCodes   = regexp.MustCompile(`\bAADSTS(50076|50079|50158|530\d\d)\b`)
	correlationID = regexp.MustCompile(`Correlation ID: ([0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12})\b`)
)

// PolicyError reports whether the error_description Microsoft sent to the
// callback means the firm's conditional access policy refused the sign-in.
// ref is Microsoft's correlation ID for IT to look up, or empty; it is
// returned only if it has the shape of one, because the text is untrusted.
func PolicyError(description string) (ref string, policy bool) {
	if !policyCodes.MatchString(description) {
		return "", false
	}
	if m := correlationID.FindStringSubmatch(description); m != nil {
		ref = m[1]
	}
	return ref, true
}
