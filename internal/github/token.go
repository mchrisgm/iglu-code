package github

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// Token acts as a person with a personal access token that they made
// themselves, in place of a sign-in through a GitHub App (home spec §46.3).
// It implements identity.Refresher: the token is what is kept as the refresh
// token, and what is used as the access token.
type Token struct{ p *Provider }

// NewToken returns a Token for GitHub's API at apiURL; empty means github.com.
func NewToken(apiURL string) Token { return Token{New(Config{APIURL: apiURL})} }

// tokenRecheck is how long a token is used before GitHub is asked again
// whether it still holds.
const tokenRecheck = time.Hour

// Profile returns the account that token belongs to. The error wraps
// identity.ErrRevoked when GitHub does not take the token.
func (t Token) Profile(ctx context.Context, token string) (identity.Profile, error) {
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	switch status, err := t.p.get(ctx, token, "/user", &user); {
	case err != nil:
		return identity.Profile{}, err
	case status == http.StatusUnauthorized:
		return identity.Profile{}, fmt.Errorf("github: the token is refused: %w", identity.ErrRevoked)
	case status != http.StatusOK || user.ID <= 0 || user.Login == "":
		return identity.Profile{}, fmt.Errorf("github: reading the user: status %d or an incomplete answer", status)
	}
	if user.Name == "" {
		user.Name = user.Login
	}
	return identity.Profile{Provider: identity.GitHub, Subject: strconv.FormatInt(user.ID, 10), Login: user.Login, DisplayName: user.Name, RefreshToken: token}, nil
}

// Refresh implements identity.Refresher.
func (t Token) Refresh(ctx context.Context, token string) (identity.Refreshed, error) {
	p, err := t.Profile(ctx, token)
	if err != nil {
		return identity.Refreshed{}, err
	}
	return identity.Refreshed{Subject: p.Subject, RefreshToken: token, AccessToken: token, AccessExpiry: time.Now().Add(tokenRecheck), GroupsUnknown: true}, nil
}
