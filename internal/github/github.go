// Package github signs people in with GitHub through the firm's GitHub App
// (its user authorisation flow), and lets in only active members of the
// firm's organisations (spec §4).
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/metrics"
)

const (
	// DefaultWebURL is where github.com signs people in.
	DefaultWebURL = "https://github.com"
	// DefaultAPIURL is github.com's REST API.
	DefaultAPIURL = "https://api.github.com"

	// apiVersion is the REST API version these calls were checked against.
	apiVersion = "2026-03-10"
)

// Config is the GitHub App Iglu signs in through.
type Config struct {
	// WebURL and APIURL are GitHub's addresses; empty means github.com.
	WebURL, APIURL string
	ClientID       string
	ClientSecret   string
	// RedirectURL is Iglu's callback, registered on the GitHub App.
	RedirectURL string
	// Orgs are the firm's organisations. Only an active member of at least
	// one may sign in; with none set, nobody can.
	Orgs []string
}

// Provider is the GitHub sign-in provider. It implements
// identity.Authenticator.
type Provider struct {
	api    string
	orgs   []string
	oauth  oauth2.Config
	client *http.Client
}

// New returns a provider. It does not contact GitHub until a sign-in.
func New(cfg Config) *Provider {
	web, api := cfg.WebURL, cfg.APIURL
	if web == "" {
		web = DefaultWebURL
	}
	if api == "" {
		api = DefaultAPIURL
	}
	return &Provider{
		api:  api,
		orgs: cfg.Orgs,
		oauth: oauth2.Config{
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURL:  cfg.RedirectURL,
			Endpoint: oauth2.Endpoint{
				AuthURL:   web + "/login/oauth/authorize",
				TokenURL:  web + "/login/oauth/access_token",
				AuthStyle: oauth2.AuthStyleInParams,
			},
		},
		client: &http.Client{Timeout: 10 * time.Second, Transport: metrics.Transport{System: metrics.To(metrics.GitHub)}},
	}
}

// AuthURL implements identity.Authenticator. The login secret is the PKCE
// verifier; only its SHA-256 challenge goes into the address. A GitHub App
// takes no scopes, its permissions are set on the app itself; offline_access
// is the one exception GitHub documents, and makes the tokens expire and come
// with a refresh token even if the app is set up otherwise.
func (p *Provider) AuthURL(state, secret string) string {
	return p.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(secret),
		// Iglu is for people the firm already added to its organisation.
		oauth2.SetAuthURLParam("allow_signup", "false"),
		oauth2.SetAuthURLParam("scope", "offline_access"))
}

// Exchange implements identity.Authenticator: it redeems the code, reads who
// the person is, and checks that they are an active member of one of the
// firm's organisations. A person who is not gets identity.ErrDenied; any
// other error means GitHub could not be asked, which is not a refusal.
func (p *Provider) Exchange(ctx context.Context, code, secret string) (identity.Profile, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, p.client)
	token, err := p.oauth.Exchange(ctx, code, oauth2.VerifierOption(secret))
	if err != nil {
		return identity.Profile{}, fmt.Errorf("github: redeem code: %w", err)
	}

	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if status, err := p.get(ctx, token.AccessToken, "/user", &user); err != nil {
		return identity.Profile{}, err
	} else if status != http.StatusOK || user.ID <= 0 || user.Login == "" {
		return identity.Profile{}, fmt.Errorf("github: reading the user: status %d or an incomplete answer", status)
	}

	member, err := p.activeMember(ctx, token.AccessToken)
	if err != nil {
		return identity.Profile{}, err
	}
	if !member {
		return identity.Profile{}, fmt.Errorf("github: %s (id %d) is not an active member of an allowed organisation: %w", user.Login, user.ID, identity.ErrDenied)
	}

	teams, err := p.teams(ctx, token.AccessToken)
	if err != nil {
		return identity.Profile{}, err
	}

	name := user.Name
	if name == "" {
		name = user.Login
	}
	return identity.Profile{
		VerifiedEmails: p.verifiedEmails(ctx, token.AccessToken),
		Groups:         teams,
		Provider:       identity.GitHub,
		// The numeric ID never changes. The login can be renamed, and then
		// taken by someone else, so it must never identify anyone (spec §4).
		Subject:      strconv.FormatInt(user.ID, 10),
		Login:        user.Login,
		DisplayName:  name,
		Email:        user.Email,
		RefreshToken: token.RefreshToken,
	}, nil
}

// Refresh implements identity.Refresher: it trades the refresh token for new
// tokens, then checks organisation membership again (spec §4: "checked on
// every login and token refresh"). GitHub retires the old refresh token as
// soon as it is used, so the new one is returned even beside an error.
func (p *Provider) Refresh(ctx context.Context, refreshToken string) (identity.Refreshed, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, p.client)
	token, err := p.oauth.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken}).Token()
	var refused *oauth2.RetrieveError
	switch {
	case errors.As(err, &refused) && refused.Response.StatusCode == http.StatusOK &&
		refused.ErrorCode != "" && refused.ErrorCode != "incorrect_client_credentials":
		// shortcut: GitHub does not document its answer for a refresh token
		// that is expired or withdrawn, so every refusal except the
		// documented "wrong client secret" counts as one. Narrow this to the
		// exact code once it has been seen against github.com.
		return identity.Refreshed{}, fmt.Errorf("github: refresh refused (%q): %w", refused.ErrorCode, identity.ErrRevoked)
	case errors.As(err, &refused):
		return identity.Refreshed{}, fmt.Errorf("github: refresh: status %d, error %q", refused.Response.StatusCode, refused.ErrorCode)
	case err != nil:
		return identity.Refreshed{}, fmt.Errorf("github: refresh: %w", err)
	}
	now := identity.Refreshed{RefreshToken: token.RefreshToken, AccessToken: token.AccessToken, AccessExpiry: token.Expiry}
	member, err := p.activeMember(ctx, token.AccessToken)
	switch {
	case err != nil:
		return now, err
	case !member:
		return now, fmt.Errorf("github: no longer an active member of an allowed organisation: %w", identity.ErrRevoked)
	}
	now.Groups, err = p.teams(ctx, token.AccessToken)
	return now, err
}

// teamPages bounds how many pages of 100 teams are read.
// shortcut: a person in more than 2,000 teams fails to sign in instead of
// getting a partial list; raise this if a firm ever hits it.
const teamPages = 20

// teams lists the person's teams in the allowed organisations, as external
// groups (spec §4). Teams elsewhere are nobody's business here.
func (p *Provider) teams(ctx context.Context, token string) ([]identity.ExternalGroup, error) {
	groups := []identity.ExternalGroup{}
	seen := map[int64]bool{}
	for page := 1; page <= teamPages; page++ {
		var teams []struct {
			ID           int64  `json:"id"`
			Slug         string `json:"slug"`
			Organization struct {
				Login string `json:"login"`
			} `json:"organization"`
		}
		status, err := p.get(ctx, token, "/user/teams?per_page=100&page="+strconv.Itoa(page), &teams)
		if err != nil {
			return nil, err
		}
		if status != http.StatusOK {
			return nil, fmt.Errorf("github: teams: status %d", status)
		}
		for _, team := range teams {
			if team.ID <= 0 || seen[team.ID] || !p.allowed(team.Organization.Login) {
				continue
			}
			seen[team.ID] = true
			groups = append(groups, identity.ExternalGroup{ID: strconv.FormatInt(team.ID, 10), Name: team.Organization.Login + "/" + team.Slug})
		}
		if len(teams) < 100 {
			return groups, nil
		}
	}
	return nil, fmt.Errorf("github: teams: more than %d pages", teamPages)
}

// allowed reports whether org is one of the firm's organisations. GitHub
// names are not case-sensitive.
func (p *Provider) allowed(org string) bool {
	for _, mine := range p.orgs {
		if strings.EqualFold(mine, org) {
			return true
		}
	}
	return false
}

// activeMember asks GitHub, as the person, about their membership of each
// allowed organisation in turn. 404 means not a member and 403 means the
// organisation blocks the app; both are a "no" for that organisation.
func (p *Provider) activeMember(ctx context.Context, token string) (bool, error) {
	for _, org := range p.orgs {
		var membership struct {
			State string `json:"state"`
		}
		status, err := p.get(ctx, token, "/user/memberships/orgs/"+url.PathEscape(org), &membership)
		switch {
		case err != nil:
			return false, err
		case status == http.StatusOK && membership.State == "active":
			return true, nil
		case status == http.StatusOK, status == http.StatusNotFound, status == http.StatusForbidden:
			// Invited but not joined, not a member, or blocked.
		default:
			return false, fmt.Errorf("github: membership of %q: status %d", org, status)
		}
	}
	return false, nil
}

// get reads one JSON answer from the REST API as the signed-in person. A
// status other than 200 is returned without decoding.
func (p *Provider) get(ctx context.Context, token, path string, into any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.api+path, nil)
	if err != nil {
		return 0, fmt.Errorf("github: %s: %w", path, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	res, err := p.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("github: %s: %w", path, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return res.StatusCode, nil
	}
	// 1 MiB is far more than either answer needs.
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(into); err != nil {
		return 0, fmt.Errorf("github: %s: reading the answer: %w", path, err)
	}
	return http.StatusOK, nil
}

// verifiedEmails lists the addresses the person verified at GitHub (GET
// /user/emails, the app's "Email addresses" read permission). Only
// invitations use them, and only when an admin allows it (spec §4.2), so a
// refusal or failure leaves none and never stops the sign-in.
func (p *Provider) verifiedEmails(ctx context.Context, accessToken string) []string {
	var emails []struct {
		Email    string `json:"email"`
		Verified bool   `json:"verified"`
	}
	if status, err := p.get(ctx, accessToken, "/user/emails", &emails); err != nil || status != http.StatusOK {
		return nil
	}
	var out []string
	for _, e := range emails {
		if e.Verified {
			out = append(out, e.Email)
		}
	}
	return out
}
