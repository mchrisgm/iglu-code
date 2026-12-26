package mock

import (
	"context"
	"fmt"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// HomeLogin is whose every personal access token is in the mock home.
const HomeLogin = "robin-demo"

// GitHubToken stands in for github.Token: GitHub, which takes every personal
// access token but "wrong".
type GitHubToken struct{}

// Profile returns the account that a token is for.
func (GitHubToken) Profile(_ context.Context, token string) (identity.Profile, error) {
	if token == "wrong" {
		return identity.Profile{}, fmt.Errorf("mock: the token is refused: %w", identity.ErrRevoked)
	}
	return identity.Profile{Provider: identity.GitHub, Subject: "4711", Login: HomeLogin, DisplayName: "Robin", RefreshToken: token}, nil
}

// Refresh implements identity.Refresher.
func (g GitHubToken) Refresh(ctx context.Context, token string) (identity.Refreshed, error) {
	p, err := g.Profile(ctx, token)
	if err != nil {
		return identity.Refreshed{}, err
	}
	return identity.Refreshed{Subject: p.Subject, RefreshToken: token, AccessToken: AccessPrefix + p.Login, AccessExpiry: time.Now().Add(time.Hour), GroupsUnknown: true}, nil
}
