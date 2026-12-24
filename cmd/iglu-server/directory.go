package main

import (
	"cmp"
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entra"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/scim"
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

// companyDirectory looks invited people up where the company sign-in has them:
// in Entra, or in what the OpenID Connect provider pushed over SCIM, which has
// nobody while SCIM is off (extension spec §36.6).
type companyDirectory struct {
	company   func(context.Context) (identity.Provider, error)
	microsoft pending.Directory // nil when Microsoft sign-in is not set up
	scim      *scim.Service
}

func (d companyDirectory) Find(ctx context.Context, inviter, email string) (pending.Found, bool, error) {
	company, err := d.company(ctx)
	switch {
	case err != nil:
		return pending.Found{}, false, err
	case company == identity.OIDC:
		return d.scim.Find(ctx, inviter, email)
	case d.microsoft == nil:
		return pending.Found{}, false, errors.New("no Entra to look in: Microsoft sign-in is not set up")
	}
	return d.microsoft.Find(ctx, inviter, email)
}

// inviteDirectory is where invited people are looked up. Without Microsoft
// sign-in every lookup in Entra reports failed, and nobody is matched by oid.
func inviteDirectory(mockMode bool, microsoft *entra.Provider, tokens entraTokens, config *settings.Service, firm *scim.Service) pending.Directory {
	d := companyDirectory{company: tokens.sessions.Company, scim: firm}
	switch {
	case mockMode:
		d.microsoft = mock.Directory{}
	case microsoft != nil:
		d.microsoft = graphDirectory{microsoft: microsoft, tokens: tokens, settings: config}
	}
	return d
}

// newDirectory is the directory that the OpenID Connect provider pushes over
// SCIM (extension spec §36).
func newDirectory(cfg config, pool *pgxpool.Pool, set *settings.Service, log *audit.Log, notices *notify.Service, access *roles.Service) *scim.Service {
	d := scim.New(pool, log, set)
	d.Issuer = func() string {
		issuer := oidcSettings(set).Issuer
		if cfg.mock {
			return cmp.Or(issuer, mock.MockIssuer)
		}
		return issuer
	}
	d.Base, d.ClientIP, d.Notices = cfg.baseURL, api.ClientIP, notices
	d.Admins = func(ctx context.Context) ([]string, error) { return access.Holders(ctx, "settings.manage") }
	d.AdminCount = access.AdminCount
	return d
}
