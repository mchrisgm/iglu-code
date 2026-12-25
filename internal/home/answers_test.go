package home

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func aHome() Answers {
	return Answers{Home: true, Address: "http://192.168.1.20:8787", TimeZone: "Europe/London", Name: "Robin", Passcode: "246810", FeaturesOff: []string{"docker"}}
}

func aCompany() Answers {
	return Answers{Address: "https://iglu.firm.example", TimeZone: "Europe/London", Company: Company{WorkspaceDomain: "ws.iglu.firm.example",
		Provider: identity.Microsoft, Tenant: "8a1c2f7e-0000-4000-8000-000000000001", ClientID: "app", ClientSecret: "s3cret", Admin: "alice@firm.example"}}
}

func TestWhatIsMissingIsSaidOnItsPage(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Answers)
		page   string
	}{
		"no name":           {func(a *Answers) { a.Name = "  " }, "you"},
		"a long name":       {func(a *Answers) { a.Name = string(make([]rune, 81)) }, "you"},
		"an easy passcode":  {func(a *Answers) { a.Passcode = "123456" }, "you"},
		"no such time zone": {func(a *Answers) { a.TimeZone = "Mars/Olympus" }, "you"},
		"no such feature":   {func(a *Answers) { a.FeaturesOff = []string{"rockets"} }, "features"},
		"no server":         {func(a *Answers) { a.Proxmox = &Server{TokenID: "iglu@pve!iglu", Secret: "x", Storage: "tank"} }, "server"}, //nolint:gosec // G101: a made-up token
		"no storage": {func(a *Answers) {
			a.Proxmox = &Server{Address: "https://pve.lan:8006", TokenID: "iglu@pve!iglu", Secret: "x"} //nolint:gosec // G101: a made-up token
		}, "server"},
		"a company's address": {func(a *Answers) { *a = aCompany(); a.Address = "" }, "address"},
		"no first admin":      {func(a *Answers) { *a = aCompany(); a.Company.Admin = "" }, "signin"},
		"no tenant":           {func(a *Answers) { *a = aCompany(); a.Company.Tenant = "" }, "signin"},
		"no issuer":           {func(a *Answers) { *a = aCompany(); a.Company.Provider = identity.OIDC }, "signin"},
		"no such provider":    {func(a *Answers) { *a = aCompany(); a.Company.Provider = identity.GitHub }, "signin"},
	} {
		a := aHome()
		tc.change(&a)
		var wrong *WrongError
		if err := a.Check(); !errors.As(err, &wrong) || wrong.Page != tc.page || wrong.Message == "" {
			t.Errorf("%s: %v, want it on the page %q", name, err, tc.page)
		}
	}
	for _, a := range []Answers{aHome(), aCompany()} {
		if err := a.Check(); err != nil {
			t.Errorf("good answers: %v", err)
		}
	}
}

func TestAnswersBecomeTheVariablesOfACompany(t *testing.T) {
	a := aCompany()
	a.Proxmox = &Server{Address: "https://pve.lan:8006", TokenID: "iglu@pve!iglu", Secret: "t0ken", Storage: "tank", CA: "PEM"}                                  //nolint:gosec // G101: a made-up token
	want := map[string]string{"IGLU_BASE_URL": "https://iglu.firm.example", "IGLU_WORKSPACE_DOMAIN": "ws.iglu.firm.example", "IGLU_DISPLAY_TZ": "Europe/London", //nolint:gosec // G101: made up
		"COMPANY_PROVIDER": "microsoft", "LOGIN_PROVIDERS": "microsoft", "ENTRA_TENANT_ID": a.Company.Tenant, "ENTRA_CLIENT_ID": "app", "IGLU_ENTRA_CLIENT_SECRET": "s3cret",
		"IGLU_BOOTSTRAP_ADMIN_UPNS": "alice@firm.example",
		"PVE_URL":                   "https://pve.lan:8006", "PVE_TOKEN_ID": "iglu@pve!iglu", "PVE_STORAGE": "tank", "IGLU_PVE_TOKEN_SECRET": "t0ken", "IGLU_PVE_CA": "PEM"}
	if got := a.Values(); !maps.Equal(got, want) {
		t.Errorf("Values = %v\nwant     %v", got, want)
	}
	a.Company = Company{WorkspaceDomain: "ws.iglu.firm.example", Provider: identity.OIDC, ProviderName: "Firm ID", Issuer: "https://id.firm.example", ClientID: "iglu", ClientSecret: "s3cret", Admin: "iglu-admins"}
	got := a.Values()
	for name, value := range map[string]string{"COMPANY_PROVIDER": "oidc", "LOGIN_PROVIDERS": "oidc", "OIDC_NAME": "Firm ID", "OIDC_ISSUER": "https://id.firm.example",
		"OIDC_CLIENT_ID": "iglu", "IGLU_OIDC_CLIENT_SECRET": "s3cret", "ROLE_MAP": "admin=oidc:iglu-admins", "IGLU_BOOTSTRAP_ADMIN_UPNS": ""} {
		if got[name] != value {
			t.Errorf("%s = %q, want %q", name, got[name], value)
		}
	}
}

func TestSettingUpAHomeMakesItsOwner(t *testing.T) {
	f := newFixture(t)
	f.prepare(t)
	a := aHome()
	config := settings.New(f.pool)
	if problems := config.Seed(t.Context(), func(name string) string { return a.Values()[name] }); len(problems) > 0 {
		t.Fatal(problems)
	}
	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := f.SetUp(store.WithTx(t.Context(), tx), a)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	now, err := f.Installation(t.Context())
	if err != nil || now == nil || !now.Home || !slices.Equal(now.FeaturesOff, []string{"docker"}) {
		t.Fatalf("Installation = %+v, %v", now, err)
	}
	// What has a setting is there, and nowhere else.
	if !maps.Equal(now.Values, map[string]string{"IGLU_BASE_URL": "http://192.168.1.20:8787"}) {
		t.Errorf("the saved values = %v", now.Values)
	}
	if got, err := f.Enter(t.Context(), "246810"); err != nil || got != (Owner{ID: owner, Name: "Robin"}) {
		t.Errorf("Enter = %+v, %v", got, err)
	}
	held, err := roles.New(f.pool).Effective(t.Context(), owner, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range roles.Catalogue() {
		if !slices.Contains(held.Names(), string(p.Name)) {
			t.Errorf("the owner does not hold %s", p.Name)
		}
	}
	if fields, _ := f.policy(t); fields["features.docker"] != false || fields["features.terminal"] != true {
		t.Errorf("the Home policy = %v", fields)
	}
	if err := config.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"identity.company_provider": "home", "admins.require_four_eyes": false, "admins.min_admins": 1.0, "data.prod_requires_approval": false,
		"data.prod_deny_open_network": false, "data.rw_on_prod_allowed": true, "system.display_tz": "Europe/London"} {
		var got any
		if err := config.Decode(key, &got); err != nil || got != want {
			t.Errorf("%s = %v (%v), want %v", key, got, err, want)
		}
	}
	var linked []string
	if err := config.Decode("identity.link_only_providers", &linked); err != nil || !slices.Equal(linked, []string{"github"}) {
		t.Errorf("accounts to link = %v, %v", linked, err)
	}
	for name := range now.Values {
		for _, def := range registry.All() {
			if def.EnvSeed == name {
				t.Errorf("%s is sealed and a setting too", name)
			}
		}
	}
	if _, err := f.SetUp(t.Context(), a); !errors.Is(err, ErrSetUp) {
		t.Errorf("set up twice: %v", err)
	}
}
