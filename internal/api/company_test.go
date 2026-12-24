package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/identity"
)

// With another provider as the company sign-in, a Microsoft session is what a
// GitHub one was: no roles and no owner's rights (spec §35.1).
func TestAdminAndOwnerRightsMoveWithTheCompanySignIn(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	microsoft := signIn(t, s, "microsoft", "carol") // admin
	carol := userID(t, pool, "Carol Clark")
	if _, err := s.groups.Create(ctx, groups.Draft{Name: "Rates", Owners: []string{carol}}); err != nil {
		t.Fatal(err)
	}
	if got := me(t, s, microsoft); got.CompanyProvider != "microsoft" || !got.OwnsGroups || !slices.Contains(got.Permissions, "settings.manage") {
		t.Fatalf("before = %+v", got)
	}

	// Her role comes from an Entra group, so she is given one herself as well.
	if _, err := pool.Exec(ctx, `INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'user', $1 FROM roles WHERE name = 'admin'`, carol); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"oidc"'), ('identity.login_providers', '["microsoft","github","oidc"]')`); err != nil {
		t.Fatal(err)
	}
	account := identity.Profile{Provider: identity.OIDC, Subject: "sub-carol", Login: "carol.clark", DisplayName: "Carol Clark"}
	if err := s.identity.Link(ctx, carol, account); err != nil {
		t.Fatal(err)
	}
	token, err := s.identity.SignIn(ctx, account, identity.Client{})
	if err != nil {
		t.Fatal(err)
	}
	oidc := &http.Cookie{Name: sessionCookie, Value: token} //nolint:gosec // G124: request cookie

	if got := me(t, s, microsoft); got.CompanyProvider != "oidc" || got.OwnsGroups || len(got.Permissions) != 0 {
		t.Errorf("in the Microsoft session = %+v, want no rights", got)
	}
	if got := me(t, s, oidc); !got.OwnsGroups || !slices.Contains(got.Permissions, "settings.manage") {
		t.Errorf("in the company session = %+v, want the owner's and the admin's rights", got)
	}
	if rec := call(s, http.MethodGet, "/api/admin/settings", microsoft); rec.Code != http.StatusForbidden {
		t.Errorf("an admin page in the Microsoft session = %d, want 403", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/admin/admins", oidc); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"login":"carol.clark"`) ||
		!strings.Contains(rec.Body.String(), `"admin_sessions":1`) {
		t.Errorf("the admin directory = %d %s", rec.Code, rec.Body)
	}
	// Nobody could administer Iglu without the company sign-in in the list.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[{"key":"identity.login_providers","value":["microsoft","github"]}]}`, oidc); rec.Code != http.StatusConflict {
		t.Errorf("a list without the company sign-in = %d %s, want 409", rec.Code, rec.Body)
	}
	// Microsoft is now an account like another, which one takes off oneself.
	if rec, _ := unlink(s, "microsoft", oidc); rec.Code != http.StatusOK {
		t.Errorf("unlinking one's own Microsoft account = %d %s", rec.Code, rec.Body)
	}
}
