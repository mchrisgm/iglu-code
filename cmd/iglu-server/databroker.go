package main

import (
	"context"
	"errors"
	"time"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/identity"
)

// entraTokens gives the data broker Microsoft tokens that act as a person
// (spec §8.2 entra_token).
type entraTokens struct {
	sessions   *identity.Service
	refreshers map[identity.Provider]identity.Refresher
}

func (t entraTokens) ResourceToken(ctx context.Context, userID, scope string) (string, time.Time, error) {
	token, expires, err := t.sessions.ResourceToken(ctx, t.refreshers, userID, scope)
	if errors.Is(err, identity.ErrNoToken) {
		return "", time.Time{}, datasources.ErrNoEntra
	}
	return token, expires, err
}

// mockAWS is mock mode's own AWS key: mockRoles never checks it.
//
//nolint:gosec // G101: mock mode's published fake value
var mockAWS = datasources.AWSKeys{AccessKeyID: "AKIAMOCKIGLU", SecretAccessKey: "mock-aws-secret"}

// mockRoles is mock mode's STS (spec §30): temporary credentials named
// after the session, valid for an hour.
type mockRoles struct{}

func (mockRoles) AssumeRole(_ context.Context, _ datasources.Source, _ datasources.AWSKeys, session, _ string) (datasources.Temporary, error) {
	return datasources.Temporary{AccessKeyID: "ASIAMOCK", SecretAccessKey: "mock-role-secret", SessionToken: "mock-session-" + datasources.SessionName(session),
		Expires: time.Now().Add(time.Hour)}, nil
}
