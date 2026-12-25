package clitoken

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// What holds a token.
const (
	Command = "command" // the iglu command
	App     = "app"     // an assistant that its person connected in the browser
	Key     = "key"     // a key that a person made for an assistant by hand
)

const (
	assistantPrefix = "iglu_ma_"
	keyPrefix       = "iglu_mk_"
	// connectCodeLife is how long the browser may take to bring a code to the
	// assistant, which does it by itself.
	connectCodeLife = time.Minute
	againInIglu     = "Connect the assistant to Iglu again."
)

// Confirmed is how somebody showed who they are, and when: what their browser
// session was signed in with as they allowed an assistant.
type Confirmed struct {
	Provider string
	At       time.Time // zero when the provider did not say
}

// Approval is what a person lets an assistant do.
type Approval struct {
	UserID    string
	Scopes    []string
	Name      string
	Confirmed Confirmed
}

// Connection is an Approval for an assistant that waits for it in the browser.
type Connection struct {
	Approval
	// ClientID is the assistant's registration, and RedirectURI where the
	// browser takes the code. Challenge is its PKCE challenge, by S256.
	ClientID, RedirectURI, Challenge string
}

// Connect returns the authorization code for an assistant its person agreed to.
func (s *Service) Connect(ctx context.Context, c Connection) (string, error) {
	var user pgtype.UUID
	if err := user.Scan(c.UserID); err != nil {
		return "", fmt.Errorf("clitoken: connect: %w", err)
	}
	code := secret("iglu_mc_")
	if err := store.New(s.pool).InsertAssistantCode(ctx, store.InsertAssistantCodeParams{
		CodeHash: hash(code), UserID: user, Scopes: c.Scopes, ClientHash: hash(c.ClientID), Name: shown(c.Name), RedirectUri: c.RedirectURI,
		Challenge: c.Challenge, AuthProvider: c.Confirmed.Provider, AuthenticatedAt: maybe(c.Confirmed.At), ExpiresAt: at(s.now().Add(connectCodeLife)),
	}); err != nil {
		return "", fmt.Errorf("clitoken: connect: %w", err)
	}
	return code, nil
}

// RedeemConnection trades an authorization code for tokens (RFC 6749 §4.1.3).
// Everything must be as the code was asked with, and verifier must be the
// secret behind its challenge. A code works once, also when this refuses it.
func (s *Service) RedeemConnection(ctx context.Context, code, clientID, redirectURI, verifier string, ip netip.Addr) (Tokens, error) {
	q, now := store.New(s.pool), s.now()
	c, err := q.TakeAssistantCode(ctx, hash(code))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Tokens{}, fmt.Errorf("clitoken: redeem: %w", err)
	}
	sum := sha256.Sum256([]byte(verifier))
	if err != nil || !now.Before(c.ExpiresAt.Time) || c.UserStatus != "active" || c.RedirectUri != redirectURI ||
		subtle.ConstantTimeCompare(c.ClientHash, hash(clientID)) != 1 ||
		subtle.ConstantTimeCompare([]byte(c.Challenge), []byte(base64.RawURLEncoding.EncodeToString(sum[:]))) != 1 {
		return Tokens{}, &OAuthError{Code: "invalid_grant", Description: "This code is not known, was used, is too old, or belongs to another request. " + againInIglu}
	}
	out := Tokens{UserID: c.UserID.String(), DisplayName: c.DisplayName, Access: secret(assistantPrefix), Refresh: secret("iglu_rt_"), Scopes: c.Scopes, ExpiresIn: accessLife}
	id, err := q.InsertAssistantToken(ctx, store.InsertAssistantTokenParams{
		UserID: c.UserID, Kind: App, Scopes: c.Scopes, TokenHash: hash(out.Access), TokenExpiresAt: at(now.Add(accessLife)), RefreshHash: hash(out.Refresh),
		ClientHash: c.ClientHash, Name: c.Name, Ip: addr(ip), AuthProvider: c.AuthProvider, AuthenticatedAt: c.AuthenticatedAt, Now: at(now), ExpiresAt: at(now.Add(refreshLife)),
	})
	if err != nil {
		return Tokens{}, fmt.Errorf("clitoken: redeem: %w", err)
	}
	out.ID = id.String()
	return out, nil
}

// RefreshConnection is Refresh for the assistant registered as clientID.
func (s *Service) RefreshConnection(ctx context.Context, refresh, clientID string) (Tokens, error) {
	return s.refresh(ctx, refresh, hash(clientID), assistantPrefix, againInIglu)
}

// MakeKey makes a key for an assistant that cannot sign in with the browser.
// It holds for life, and nothing renews it.
func (s *Service) MakeKey(ctx context.Context, a Approval, life time.Duration) (Tokens, error) {
	var user pgtype.UUID
	if err := user.Scan(a.UserID); err != nil {
		return Tokens{}, fmt.Errorf("clitoken: key: %w", err)
	}
	now := s.now()
	out := Tokens{UserID: a.UserID, Access: secret(keyPrefix), Scopes: a.Scopes, ExpiresIn: life}
	id, err := store.New(s.pool).InsertAssistantToken(ctx, store.InsertAssistantTokenParams{
		UserID: user, Kind: Key, Scopes: a.Scopes, TokenHash: hash(out.Access), TokenExpiresAt: at(now.Add(life)), Name: shown(a.Name),
		AuthProvider: a.Confirmed.Provider, AuthenticatedAt: maybe(a.Confirmed.At), Now: at(now), ExpiresAt: at(now.Add(life)),
	})
	if err != nil {
		return Tokens{}, fmt.Errorf("clitoken: key: %w", err)
	}
	out.ID = id.String()
	return out, nil
}

// CheckAssistant is Check for an assistant's access token or key.
func (s *Service) CheckAssistant(ctx context.Context, access string) (Token, error) {
	return s.check(ctx, access, true)
}

// Confirm notes that the person of an assistant has shown again who they are,
// and says whether they have such an assistant.
func (s *Service) Confirm(ctx context.Context, userID, tokenID string, c Confirmed) (bool, error) {
	var user, id pgtype.UUID
	if user.Scan(userID) != nil || id.Scan(tokenID) != nil {
		return false, nil
	}
	n, err := store.New(s.pool).ConfirmAssistant(ctx, store.ConfirmAssistantParams{AuthProvider: c.Provider, AuthenticatedAt: maybe(c.At), ID: id, UserID: user, Now: at(s.now())})
	if err != nil {
		return false, fmt.Errorf("clitoken: confirm: %w", err)
	}
	return n > 0, nil
}

// maybe is at for a time that can be unknown.
func maybe(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: !t.IsZero()} }
