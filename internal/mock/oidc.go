package mock

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// OIDC is the mock OpenID Connect provider (extension spec §41.1). Everybody
// with a Microsoft account has one here too, under another permanent id. The
// picker adds a switch to a person's code to show a provider that falls short.
type OIDC struct {
	// Issuer is the issuer that is set; empty stands for MockIssuer.
	Issuer func() string
}

// MockIssuer is the issuer of the mock provider while none is set.
const MockIssuer = "https://sign-in.firm.example"

// The switches of a mock OIDC sign-in.
const (
	noRefresh  = "no-refresh"
	noAuthTime = "no-auth-time"
	manyGroups = "many-groups"
)

const oidcRefresh = "mock-oidc-refresh-"

// AuthURL implements identity.Authenticator.
func (OIDC) AuthURL(state, secret string) string { return IdP(identity.OIDC).AuthURL(state, secret) }

// FreshAuthURL implements identity.Reauthenticator: the picker always asks.
func (o OIDC) FreshAuthURL(state, secret string) string { return o.AuthURL(state, secret) }

// find reads a code or refresh token: a person's code and the switches.
func (OIDC) find(text string) (person, []string, bool) {
	code, rest, _ := strings.Cut(text, "+")
	i := slices.IndexFunc(directory, func(p person) bool { return p.code == code && p.microsoft != "" })
	if i < 0 {
		return person{}, nil, false
	}
	return directory[i], strings.Split(rest, "+"), true
}

func (o OIDC) subject(p person) string {
	issuer := ""
	if o.Issuer != nil {
		issuer = o.Issuer()
	}
	return identity.OIDCSubject(cmp.Or(issuer, MockIssuer), "mock-sub-"+p.code)
}

// Exchange implements identity.Authenticator.
func (o OIDC) Exchange(_ context.Context, code, _ string) (identity.Profile, error) {
	p, switches, ok := o.find(code)
	if !ok {
		return identity.Profile{}, errors.New("mock: nobody with that code can sign in with OpenID Connect")
	}
	profile := identity.Profile{Provider: identity.OIDC, Subject: o.subject(p), Login: p.microsoft, DisplayName: p.name, Email: p.microsoft,
		RefreshToken: oidcRefresh + code, RefreshLasts: 90 * 24 * time.Hour, AuthenticatedAt: time.Now(), Directory: o.directory(p)}
	profile.Groups, profile.GroupsCut = o.groups(p, switches)
	if slices.Contains(switches, noRefresh) {
		profile.RefreshToken, profile.RefreshLasts = "", 0
	}
	if slices.Contains(switches, noAuthTime) {
		profile.AuthenticatedAt = time.Time{}
	}
	return profile, nil
}

// Refresh implements identity.Refresher. As at the others, nobody leaves.
func (o OIDC) Refresh(_ context.Context, refreshToken string) (identity.Refreshed, error) {
	code, held := strings.CutPrefix(refreshToken, oidcRefresh)
	p, switches, ok := o.find(code)
	if !held || !ok {
		return identity.Refreshed{}, identity.ErrRevoked
	}
	now := identity.Refreshed{RefreshToken: refreshToken, Subject: o.subject(p), Directory: o.directory(p)}
	now.Groups, _ = o.groups(p, switches)
	return now, nil
}

// directory is what the claims say of a person's place in the firm.
func (OIDC) directory(p person) *identity.Directory {
	return &identity.Directory{Department: p.department, JobTitle: p.title, CostCentre: p.costCentre}
}

// groups are names, as most providers send them: everybody's, one for the
// person's role and one for each team.
func (OIDC) groups(p person, switches []string) (groups []identity.ExternalGroup, cut bool) {
	names := []string{"Everyone"}
	if p.role != "" {
		names = append(names, "iglu-"+p.role)
	}
	for _, t := range Teams {
		if slices.Contains(t.Members, p.code) {
			names = append(names, t.Name)
		}
	}
	if cut = slices.Contains(switches, manyGroups); cut {
		for i := len(names); i < 100; i++ {
			names = append(names, fmt.Sprintf("Project %02d", i))
		}
	}
	for _, name := range names {
		groups = append(groups, identity.ExternalGroup{ID: name, Name: name})
	}
	return groups, cut
}
