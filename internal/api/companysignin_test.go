package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

const (
	companySignIn = "/api/admin/company-sign-in"
	toOIDC        = `{"changes":[{"key":"identity.company_provider","value":"oidc"}]}`
	toMicrosoft   = `{"changes":[{"key":"identity.company_provider","value":"microsoft"}]}`
)

// Extension spec §35.4: every admin right moves with the company sign-in, so
// each condition holds the change back until it is met.
func TestSwitchingTheCompanySignInIsGuarded(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	s.roles.MinAdmins = func() int { return 2 }
	carol, dave, erin := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "erin")
	if rec := call(s, http.MethodGet, companySignIn, dave); rec.Code != http.StatusForbidden {
		t.Errorf("the preview with no role = %d, want 403", rec.Code)
	}
	change := func(body string, session *http.Cookie) *httptest.ResponseRecorder {
		return send(s, http.MethodPatch, "/api/admin/settings", body, session)
	}
	// missing checks which conditions are not met, and that the change is
	// refused for the first of them.
	missing := func(when string, want ...string) CompanySignIn {
		t.Helper()
		got := decode[CompanySignIn](t, call(s, http.MethodGet, companySignIn, carol))
		var ids []string
		first := ""
		for _, c := range got.Conditions {
			if !c.Met {
				ids = append(ids, string(c.Id))
				if first == "" {
					first = c.Text
				}
			}
		}
		if !slices.Equal(ids, want) || got.Ready != (len(want) == 0) {
			t.Errorf("%s: missing %v, ready %v; want %v", when, ids, got.Ready, want)
		}
		if len(want) > 0 {
			if rec := change(toOIDC, carol); rec.Code != http.StatusConflict || first == "" {
				t.Errorf("%s: the change = %d %s, want a refusal", when, rec.Code, rec.Body)
			}
		}
		return got
	}

	got := missing("at first", "on_sign_in_page", "own_account", "tested", "says_when", "refreshes", "admins", "own_rights")
	if got.Company.Id != "microsoft" || got.Other.Id != "oidc" || got.WithoutAccountTotal != 3 || !slices.Contains(got.WithoutAccount, "Dave Diaz") || len(got.Assignments) == 0 {
		t.Errorf("the preview = %+v", got)
	}
	if i := slices.IndexFunc(got.People, func(p RoleLoss) bool { return p.Name == "Carol Clark" }); i < 0 || !slices.Contains(got.People[i].Roles, "admin") {
		t.Errorf("people who lose roles = %+v, want Carol", got.People)
	}
	oidcOn(t, s, pool)
	link(t, s, "oidc", "carol", carol)
	testSignIn(t, s, carol, "alice")
	missing("tested with another person's account", "tested", "says_when", "refreshes", "admins", "own_rights")
	testSignIn(t, s, carol, "carol+no-auth-time+no-refresh")
	missing("tested, and the provider falls short", "says_when", "refreshes", "admins", "own_rights")
	// §34.3: SCIM does in place of a refresh token, once it knows the admin.
	letIn(t, s, carol)
	missing("SCIM without a record of her", "says_when", "refreshes", "admins", "own_rights")
	pushed(t, s, "Users", `{"userName":"carol@firm.example","externalId":"mock-sub-carol","active":true}`)
	missing("SCIM with a record of her", "says_when", "admins", "own_rights")
	if rec := change(`{"changes":[{"key":"identity.scim_enabled","value":false}]}`, carol); rec.Code != http.StatusOK {
		t.Fatalf("SCIM off = %d %s", rec.Code, rec.Body)
	}
	testSignIn(t, s, carol, "carol")
	missing("tested", "admins", "own_rights")

	give := func(code string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO role_assignments (role_id, principal_type, principal_id)
			SELECT r.id, 'user', i.user_id::text FROM roles r, identities i WHERE r.name = 'admin' AND i.login = $1 AND i.provider = 'microsoft'`, code+"@firm.example"); err != nil {
			t.Fatal(err)
		}
	}
	give("carol")
	missing("one admin of two", "admins")
	give("erin")
	link(t, s, "oidc", "erin", erin)
	missing("ready")
	// The test was made with other settings than those that would be in force.
	if rec := change(`{"changes":[{"key":"identity.company_provider","value":"oidc"},{"key":"identity.oidc_login_claim","value":"email"}]}`, carol); rec.Code != http.StatusConflict {
		t.Errorf("with another claim = %d %s, want 409", rec.Code, rec.Body)
	}
	if rec := change(`{"changes":[{"key":"identity.company_provider","value":"oidc"},{"key":"admins.admin_upn_pattern","value":"^adm-"}]}`, carol); rec.Code != http.StatusConflict {
		t.Errorf("with another account rule = %d %s, want 409", rec.Code, rec.Body)
	}

	if rec := change(toOIDC, carol); rec.Code != http.StatusOK {
		t.Fatalf("the change = %d %s", rec.Code, rec.Body)
	}
	for who, want := range map[*http.Cookie]int{carol: http.StatusUnauthorized, erin: http.StatusUnauthorized, dave: http.StatusOK} {
		if rec := call(s, http.MethodGet, "/api/me", who); rec.Code != want {
			t.Errorf("a session after it = %d, want %d", rec.Code, want)
		}
	}
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'identity.company_change' AND target_id = 'oidc' AND details_json->>'sessions_ended' = '2'`).Scan(&events); err != nil || events != 1 {
		t.Errorf("%d audit entries (%v)", events, err)
	}
	carol = signIn(t, s, "oidc", "carol")
	if got := me(t, s, carol); got.CompanyProvider != "oidc" || !slices.Contains(got.Permissions, "settings.manage") {
		t.Errorf("Carol, signed in again = %+v", got)
	}

	// Another issuer would now end every admin's account.
	const elsewhere = `{"disable_oidc_accounts":true,"changes":[{"key":"identity.oidc_issuer","value":"https://login.other.example"}]}`
	if rec := change(elsewhere, carol); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "break-glass") {
		t.Errorf("another issuer = %d %s, want a refusal", rec.Code, rec.Body)
	}
	issuer := []settings.Change{{Key: "identity.oidc_issuer", Value: json.RawMessage(`"https://login.other.example"`)}}
	if why, err := s.companyRefused(ctx, identity.Session{AuthProvider: identity.BreakGlass}, issuer); why != "" || err != nil {
		t.Errorf("another issuer from the break-glass account: %q %v", why, err)
	}

	// The way back asks for no test, and its conditions are met.
	if got := decode[CompanySignIn](t, call(s, http.MethodGet, companySignIn, carol)); got.Other.Id != "microsoft" || !got.Ready || len(got.Conditions) != 4 {
		t.Errorf("the way back = %+v", got)
	}
	if rec := change(toMicrosoft, carol); rec.Code != http.StatusOK {
		t.Errorf("the way back = %d %s", rec.Code, rec.Body)
	}
}

// Extension spec §35.5: a firm that starts without Microsoft finds its first
// admin by subject ID, and setup is not over until the provider has been seen
// to say when somebody leaves.
func TestSetupWithOIDCAsTheCompanySignInNeedsATestThatShowsLeavers(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	oidcOn(t, s, pool)
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"oidc"')`); err != nil {
		t.Fatal(err)
	}
	carol := signIn(t, s, "oidc", "carol")
	if got := me(t, s, carol); len(got.Identities) != 1 || deref(got.Identities[0].Subject) != "mock-sub-carol" || len(got.Permissions) != 0 {
		t.Fatalf("on her first sign-in = %+v", got)
	}
	s.roles = roles.New(pool, "oidc:mock-sub-carol")
	if got := me(t, s, carol); !slices.Contains(got.Permissions, "settings.manage") {
		t.Fatalf("on the emergency list = %+v", got)
	}
	signIn(t, s, "microsoft", "dave")
	signIn(t, s, "github", "hugo")
	step := func(want string, state SetupWizardStepState) {
		t.Helper()
		got := setupStep(t, decode[SetupState](t, call(s, http.MethodGet, "/api/admin/setup", carol)), SetupWizardStepIdIdentity)
		if got.State != state || !strings.Contains(got.Detail, want) {
			t.Errorf("the identity step = %+v, want %s with %q", got, state, want)
		}
	}
	step("Run Test sign-in", SetupWizardStepStateTodo)
	testSignIn(t, s, carol, "carol+no-refresh")
	step("no refresh token that works", SetupWizardStepStateTodo)
	letIn(t, s, carol)
	step("no refresh token that works", SetupWizardStepStateTodo)
	pushed(t, s, "Users", `{"userName":"carol@firm.example","externalId":"mock-sub-carol","active":true}`)
	step("Signed in with", SetupWizardStepStateDone)
	testSignIn(t, s, carol, "carol")
	step("Signed in with", SetupWizardStepStateDone)
}
