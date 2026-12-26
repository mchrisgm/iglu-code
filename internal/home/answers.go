package home

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// WrongError is an answer that cannot work. Page is the page of the first
// start that asked for it, and Message says what to do.
type WrongError struct{ Page, Message string }

func (e *WrongError) Error() string { return "home: " + e.Page + ": " + e.Message }

// Answers are what the first start asks for (§45.3).
type Answers struct {
	Home bool
	// Address is where people open Iglu. At home it is the one the browser used.
	Address  string
	TimeZone string

	// These are for a home.
	Name, Passcode string
	FeaturesOff    []string

	// Company is for a company.
	Company Company

	// Proxmox is nil when it can wait.
	Proxmox *Server
	// GitHubToken is a personal access token of the owner's, if they gave one,
	// and GitHub the account it is for, which SetUp connects.
	GitHubToken string
	GitHub      *identity.Profile
}

// Company is how a company's people sign in and where their workspaces are.
type Company struct {
	WorkspaceDomain string
	Provider        identity.Provider // Microsoft or OIDC
	Tenant          string            // Microsoft's
	ProviderName    string            // what the sign-in button of an OpenID Connect provider says
	Issuer          string
	ClientID        string
	ClientSecret    string
	// Admin is the first admin's sign-in name at Microsoft, or the group of
	// admins at an OpenID Connect provider.
	Admin string
}

// Server is the Proxmox server that igloos run on.
type Server struct {
	Address, TokenID, Secret, Storage string
	// CA is the certificate that the person trusted, in PEM.
	CA string
}

const nameMax = 80 // runes

// answer is one that has to be given, on its page.
type answer struct{ page, value, message string }

func given(all ...answer) error {
	for _, a := range all {
		if strings.TrimSpace(a.value) == "" {
			return &WrongError{a.page, a.message}
		}
	}
	return nil
}

// Check says what is missing or cannot be, as a WrongError. Whether the values
// work is for who uses them to say.
func (a Answers) Check() error {
	if a.Home {
		if err := given(answer{"you", a.Name, "Enter a name."}); err != nil {
			return err
		}
		if utf8.RuneCountInString(a.Name) > nameMax {
			return &WrongError{"you", fmt.Sprintf("Use a name of at most %d characters.", nameMax)}
		}
		if err := CheckPasscode(a.Passcode); err != nil {
			return &WrongError{"you", err.Error()}
		}
		if err := CheckFeatures(a.FeaturesOff); err != nil {
			return &WrongError{"features", "There is no such feature. Reload the page and try again."}
		}
	} else if err := a.Company.check(a.Address); err != nil {
		return err
	}
	if _, err := time.LoadLocation(a.TimeZone); err != nil || a.TimeZone == "" || a.TimeZone == "Local" {
		return &WrongError{"you", "Choose a time zone from the list."}
	}
	if p := a.Proxmox; p != nil {
		return given(answer{"server", p.Address, "Enter the address of your Proxmox server."}, answer{"server", p.TokenID, "Enter the ID of the API token."},
			answer{"server", p.Secret, "Enter the secret of the API token."}, answer{"server", p.Storage, "Choose a storage for your igloos."})
	}
	return nil
}

func (c Company) check(address string) error {
	err := given(answer{"address", address, "Enter the address that people open Iglu at."}, answer{"address", c.WorkspaceDomain, "Enter the domain for workspaces."},
		answer{"signin", c.ClientID, "Enter the client ID."}, answer{"signin", c.ClientSecret, "Enter the client secret."}, answer{"signin", c.Admin, "Say who the first admin is."})
	if err != nil {
		return err
	}
	switch c.Provider {
	case identity.Microsoft:
		return given(answer{"signin", c.Tenant, "Enter the tenant ID."})
	case identity.OIDC:
		return given(answer{"signin", c.Issuer, "Enter the address of your sign-in provider."})
	}
	return &WrongError{"signin", "Choose how people sign in."}
}

// Values are the answers as the variables that a company would set, so that
// both are read and checked by the same code (§45.1).
func (a Answers) Values() map[string]string {
	v := map[string]string{"IGLU_BASE_URL": a.Address, "IGLU_DISPLAY_TZ": a.TimeZone}
	if a.Home {
		maps.Copy(v, map[string]string{"COMPANY_PROVIDER": string(identity.Home), "LOGIN_PROVIDERS": string(identity.Home),
			// Rules that need a second person (§44.1), and what a firm wants of
			// production data.
			"MIN_ADMINS": "1", "REQUIRE_FOUR_EYES": "false",
			"DATA_PROD_REQUIRES_APPROVAL": "false", "DATA_PROD_DENY_OPEN_NETWORK": "false", "DATA_RW_ON_PROD_ALLOWED": "true"})
	} else {
		c := a.Company
		maps.Copy(v, map[string]string{"IGLU_WORKSPACE_DOMAIN": c.WorkspaceDomain, "COMPANY_PROVIDER": string(c.Provider), "LOGIN_PROVIDERS": string(c.Provider)})
		if c.Provider == identity.OIDC {
			maps.Copy(v, map[string]string{"OIDC_NAME": c.ProviderName, "OIDC_ISSUER": c.Issuer, "OIDC_CLIENT_ID": c.ClientID, "IGLU_OIDC_CLIENT_SECRET": c.ClientSecret,
				"ROLE_MAP": "admin=oidc:" + c.Admin})
		} else {
			maps.Copy(v, map[string]string{"ENTRA_TENANT_ID": c.Tenant, "ENTRA_CLIENT_ID": c.ClientID, "IGLU_ENTRA_CLIENT_SECRET": c.ClientSecret,
				"IGLU_BOOTSTRAP_ADMIN_UPNS": c.Admin})
		}
	}
	if p := a.Proxmox; p != nil {
		maps.Copy(v, p.Values())
	}
	maps.DeleteFunc(v, func(_, value string) bool { return value == "" })
	return v
}

// Values are the variables of a Proxmox server.
func (p Server) Values() map[string]string {
	return map[string]string{"PVE_URL": p.Address, "PVE_TOKEN_ID": p.TokenID, "PVE_STORAGE": p.Storage, "IGLU_PVE_TOKEN_SECRET": p.Secret, "IGLU_PVE_CA": p.CA}
}

// sealed are the values that have no setting, which the installation keeps.
func sealed(values map[string]string) map[string]string {
	out := maps.Clone(values)
	for _, def := range registry.All() {
		delete(out, def.EnvSeed)
	}
	return out
}

// SetUp saves a new Iglu in the transaction of ctx, once the settings have the
// values that have one (settings.Service.Seed). At home it returns the owner.
func (s *Service) SetUp(ctx context.Context, a Answers) (owner string, err error) {
	setup := Setup{Home: a.Home, Values: sealed(a.Values()), Passcode: a.Passcode, FeaturesOff: a.FeaturesOff}
	if !a.Home {
		return "", s.Save(ctx, setup)
	}
	people := identity.New(s.pool, s.keys, func() (time.Duration, time.Duration) { return time.Hour, time.Hour })
	token, err := people.SignIn(ctx, OwnerProfile(strings.TrimSpace(a.Name)), identity.Client{})
	if err != nil {
		return "", err
	}
	session, err := people.Session(ctx, token)
	if err != nil {
		return "", err
	}
	if err := people.SignOut(ctx, token); err != nil { // the browser gets a session of its own
		return "", err
	}
	setup.OwnerID = session.UserID
	if err := s.Save(ctx, setup); err != nil {
		return "", err
	}
	if err := s.GiveRights(ctx, setup.OwnerID); err != nil {
		return "", err
	}
	if err := settings.New(s.pool).Set(ctx, "identity.link_only_providers", json.RawMessage(`["github"]`)); err != nil {
		return "", err
	}
	if a.GitHub != nil {
		return setup.OwnerID, s.ConnectGitHub(ctx, people, *a.GitHub)
	}
	_, err = s.SyncPolicy(ctx)
	return setup.OwnerID, err
}
