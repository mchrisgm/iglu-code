package main

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/entra"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// graphScope is the delegated Graph permission a directory lookup needs
// (spec §4.2); the person's refresh token is redeemed for it.
const graphScope = "https://graph.microsoft.com/User.ReadBasic.All"

// graphDirectory looks invited people up in Entra: as the inviting admin,
// or as Iglu itself when identity.directory_app_lookup is on.
type graphDirectory struct {
	microsoft *entra.Provider
	tokens    entraTokens
	settings  *settings.Service
}

func (d graphDirectory) Find(ctx context.Context, inviter, email string) (pending.Found, bool, error) {
	var app bool
	if err := d.settings.Decode("identity.directory_app_lookup", &app); err != nil {
		return pending.Found{}, false, err
	}
	var token string
	var err error
	if app {
		token, err = d.microsoft.AppToken(ctx)
	} else {
		token, _, err = d.tokens.sessions.ResourceToken(ctx, d.tokens.refreshers, inviter, graphScope)
	}
	if err != nil {
		return pending.Found{}, false, err
	}
	u, ok, err := d.microsoft.FindUser(ctx, token, email)
	return pending.Found{OID: u.ObjectID, Name: u.Name, Department: u.Department}, ok, err
}

// inviteDirectory is where invited people are looked up: the mock firm, or
// Entra when Microsoft sign-in is on. Nil otherwise: every lookup then
// reports failed, and nobody is matched by oid.
func inviteDirectory(mockMode bool, microsoft *entra.Provider, tokens entraTokens, config *settings.Service) pending.Directory {
	switch {
	case mockMode:
		return mock.Directory{}
	case microsoft != nil:
		return graphDirectory{microsoft: microsoft, tokens: tokens, settings: config}
	}
	return nil
}
