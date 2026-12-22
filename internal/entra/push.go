package entra

import (
	"context"
	"errors"
	"fmt"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// AzureDevOpsWriteScope is the delegated scope for pushing to Azure DevOps
// repositories as the person (vso.code_write, which includes reading; the
// same Microsoft page as AzureDevOpsScope).
const AzureDevOpsWriteScope = "499b84ac-1321-427f-aa17-267ca6975798/vso.code_write"

// AzureDevOpsManageScope also creates repositories (vso.code_manage, "Code
// (read, write, and manage)" on the same Microsoft page).
const AzureDevOpsManageScope = "499b84ac-1321-427f-aa17-267ca6975798/vso.code_manage"

// PushApp is the second app registration, used only to push to Azure DevOps
// (D-169, 5c). Microsoft puts every scope a person consented to on a
// resource into each token for it, so write consent on the sign-in app would
// reach every reader's token; only people who may push link this app.
// manage differs only in the scope its consent asks for.
type PushApp struct{ p, manage *Provider }

// NewPushApp returns the push app. cfg.AzureDevOps and cfg.GraphURL are not
// used.
func NewPushApp(cfg Config) *PushApp {
	p := New(cfg)
	p.oauth.Scopes = []string{oidc.ScopeOpenID, oidc.ScopeOfflineAccess, AzureDevOpsWriteScope}
	m := New(cfg)
	m.oauth.Scopes = []string{oidc.ScopeOpenID, oidc.ScopeOfflineAccess, AzureDevOpsManageScope}
	return &PushApp{p: p, manage: m}
}

// AuthURL is where the person consents, with PKCE and a nonce as at sign-in.
// manage asks for vso.code_manage in place of vso.code_write.
func (a *PushApp) AuthURL(state, secret string, manage bool) string {
	if manage {
		return a.manage.AuthURL(state, secret)
	}
	return a.p.AuthURL(state, secret)
}

// Exchange redeems the code. It returns the account's oid, which the caller
// must match to the person's own Microsoft account, and the refresh token.
func (a *PushApp) Exchange(ctx context.Context, code, secret string) (subject, refreshToken string, err error) {
	ctx = oidc.ClientContext(ctx, a.p.client)
	verifier, err := a.p.idTokenVerifier(ctx) // checks the audience is this app
	if err != nil {
		return "", "", err
	}
	token, err := a.p.oauth.Exchange(ctx, code, oauth2.VerifierOption(secret))
	if err != nil {
		return "", "", fmt.Errorf("entra: redeem code: %w", err)
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok {
		return "", "", errors.New("entra: the token response has no id_token")
	}
	idToken, err := verifier.Verify(ctx, raw)
	if err != nil {
		return "", "", fmt.Errorf("entra: id token: %w", err)
	}
	var claims struct {
		TenantID string `json:"tid"`
		ObjectID string `json:"oid"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return "", "", fmt.Errorf("entra: id token claims: %w", err)
	}
	switch {
	case idToken.Nonce == "" || idToken.Nonce != nonce(secret):
		return "", "", errors.New("entra: the id token belongs to another sign-in (nonce)")
	case claims.TenantID != a.p.tenant:
		return "", "", errors.New("entra: the id token is from another tenant")
	case claims.ObjectID == "" || token.RefreshToken == "":
		return "", "", errors.New("entra: the answer has no oid or no refresh token")
	}
	return claims.ObjectID, token.RefreshToken, nil
}

// Token redeems the refresh token for a token that can push. A new refresh
// token, when Microsoft sends one, replaces the old. identity.ErrRevoked
// means the person must link the app again.
func (a *PushApp) Token(ctx context.Context, refreshToken string) (identity.Refreshed, error) {
	return a.p.ResourceToken(ctx, refreshToken, AzureDevOpsWriteScope)
}
