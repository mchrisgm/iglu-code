package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

const (
	scimDirectory = "/api/admin/scim"
	scimOn        = `{"changes":[{"key":"identity.scim_enabled","value":true}]}`
	scimSecret    = "a-token-made-in-the-browser"
)

// push sends what a provider does: a token and no cookie.
func push(s *Server, method, target, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Host = "iglu.firm.example"
	req.Header.Set("Content-Type", "application/scim+json")
	if len(cookies) == 0 {
		req.Header.Set("Authorization", "Bearer "+scimSecret)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// letIn turns SCIM on and gives the provider a token.
func letIn(t *testing.T, s *Server, admin *http.Cookie) ScimToken {
	t.Helper()
	if rec := send(s, http.MethodPatch, "/api/admin/settings", scimOn, admin); rec.Code != http.StatusOK {
		t.Fatalf("turning SCIM on = %d %s", rec.Code, rec.Body)
	}
	hash := sha256.Sum256([]byte(scimSecret))
	rec := send(s, http.MethodPost, scimDirectory+"/tokens", `{"label":"Okta","sha256":"`+hex.EncodeToString(hash[:])+`","days":90,"addresses":[]}`, admin)
	if rec.Code != http.StatusCreated {
		t.Fatalf("a token = %d %s", rec.Code, rec.Body)
	}
	return decode[ScimToken](t, rec)
}

// oidcCompany makes OpenID Connect the company sign-in, past the checks.
func oidcCompany(t *testing.T, s *Server, pool *pgxpool.Pool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('identity.company_provider', '"oidc"') ON CONFLICT (key) DO UPDATE SET value_json = excluded.value_json`); err != nil {
		t.Fatal(err)
	}
	oidcOn(t, s, pool)
}

// pushed creates a user or a group and returns its ID.
func pushed(t *testing.T, s *Server, kind, body string) string {
	t.Helper()
	rec := push(s, http.MethodPost, "/scim/v2/"+kind, body)
	id := rec.Header().Get("Location")
	if rec.Code != http.StatusCreated || id == "" {
		t.Fatalf("pushing one of %s = %d %s", kind, rec.Code, rec.Body)
	}
	return id[strings.LastIndex(id, "/")+1:]
}

// Extension spec §36.2, §36.8: an admin lets the provider in and sees how it
// does, and only the token opens the address.
func TestAdminsLetAProviderPushItsDirectory(t *testing.T) {
	s, pool := authServer(t)
	carol, dave := signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "dave")
	for _, rec := range []*httptest.ResponseRecorder{call(s, http.MethodGet, scimDirectory, dave), call(s, http.MethodGet, scimDirectory+"/groups", dave), send(s, http.MethodPost, scimDirectory+"/tokens", `{}`, dave)} {
		if rec.Code != http.StatusForbidden {
			t.Errorf("without a role = %d, want 403", rec.Code)
		}
	}
	if rec := push(s, http.MethodPost, "/scim/v2/Users", `{}`); rec.Code != http.StatusNotFound {
		t.Errorf("a push while SCIM is off = %d, want 404", rec.Code)
	}
	if got := decode[ScimDirectory](t, call(s, http.MethodGet, scimDirectory, carol)); got.On || got.Address != origin+"/scim/v2" || len(got.Tokens) != 0 || got.LastRequestAt != nil || len(got.Errors) != 0 {
		t.Errorf("at first = %+v", got)
	}
	token := letIn(t, s, carol)
	if token.Label != "Okta" || token.CreatedBy != "Carol Clark" {
		t.Errorf("the token = %+v", token)
	}
	if rec := send(s, http.MethodPost, scimDirectory+"/tokens", `{"label":"Other","sha256":"`+strings.Repeat("0", 64)+`","days":90,"addresses":["10.0.0.0/40"]}`, carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("an address that is none = %d %s", rec.Code, rec.Body)
	}
	if rec := push(s, http.MethodGet, "/scim/v2/Users", "", carol); rec.Code != http.StatusUnauthorized {
		t.Errorf("an admin's session at the address = %d, want 401", rec.Code)
	}

	person := pushed(t, s, "Users", `{"userName":"alice@firm.example","externalId":"mock-sub-alice","active":true}`)
	group := pushed(t, s, "Groups", `{"displayName":"Quants","members":[{"value":"`+person+`"}]}`)
	got := decode[ScimDirectory](t, call(s, http.MethodGet, scimDirectory, carol))
	if !got.On || got.People != 1 || got.Groups != 1 || got.LastRequestAt == nil || got.Silent || len(got.Tokens) != 1 || got.Tokens[0].LastUsedAt == nil || len(got.Errors) != 1 || !strings.Contains(got.Errors[0].What, "without a token") {
		t.Errorf("after a push = %+v", got)
	}
	found := decode[struct{ Groups []DirectoryGroup }](t, call(s, http.MethodGet, scimDirectory+"/groups?q=quan", carol))
	if len(found.Groups) != 1 || found.Groups[0].Id != group || found.Groups[0].Members != 1 {
		t.Errorf("groups named quan = %+v", found)
	}
	if none := decode[struct{ Groups []DirectoryGroup }](t, call(s, http.MethodGet, scimDirectory+"/groups?q=nothing", carol)); len(none.Groups) != 0 {
		t.Errorf("groups named nothing = %+v", none)
	}

	if rec := call(s, http.MethodDelete, scimDirectory+"/tokens/"+token.Id.String(), carol); rec.Code != http.StatusNoContent {
		t.Errorf("revoking = %d %s", rec.Code, rec.Body)
	}
	if rec := push(s, http.MethodGet, "/scim/v2/Users", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("a push with a revoked token = %d, want 401", rec.Code)
	}
	if rec := call(s, http.MethodDelete, scimDirectory+"/tokens/"+token.Id.String(), carol); rec.Code != http.StatusNotFound {
		t.Errorf("revoking it again = %d, want 404", rec.Code)
	}
	var events int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action IN ('scim.token.create', 'scim.token.revoke') AND target_id = $1 AND details_json->>'label' = 'Okta'`, token.Id.String()).Scan(&events); err != nil || events != 2 {
		t.Errorf("%d audit entries (%v), want 2", events, err)
	}
}

// §36.5: the groups another source gives carry other roles, so an admin cannot
// lock everybody out by changing it.
func TestWhereGroupsComeFromIsGuarded(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	s.roles.MinAdmins = func() int { return 1 }
	change := func(body string, who *http.Cookie) *httptest.ResponseRecorder {
		return send(s, http.MethodPatch, "/api/admin/settings", body, who)
	}
	refused := func(when, body, want string, who *http.Cookie) {
		t.Helper()
		if rec := change(body, who); rec.Code != http.StatusConflict || !strings.Contains(decode[Error](t, rec).Message, want) {
			t.Errorf("%s = %d %s, want 409 with %q", when, rec.Code, rec.Body, want)
		}
	}
	const (
		fromSCIM  = `{"changes":[{"key":"identity.oidc_groups_source","value":"scim"}]}`
		fromClaim = `{"changes":[{"key":"identity.oidc_groups_source","value":"claim"}]}`
	)
	carol := signIn(t, s, "microsoft", "carol")
	refused("groups from SCIM while it is off", fromSCIM, "only while SCIM is on", carol)
	letIn(t, s, carol)
	if rec := change(fromSCIM, carol); rec.Code != http.StatusOK {
		t.Errorf("groups from SCIM while Microsoft is the company sign-in = %d %s", rec.Code, rec.Body)
	}
	refused("SCIM off while groups come from it", `{"changes":[{"key":"identity.scim_enabled","value":false}]}`, "only while SCIM is on", carol)
	if rec := change(fromClaim, carol); rec.Code != http.StatusOK {
		t.Errorf("groups from the claims = %d %s", rec.Code, rec.Body)
	}

	// The firm signs in with OpenID Connect, and its admins are a group there.
	give := func(group string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'oidc_group', $1 FROM roles WHERE name = 'admin'`, group); err != nil {
			t.Fatal(err)
		}
	}
	give("iglu-admin")
	oidcCompany(t, s, pool)
	carol = signIn(t, s, "oidc", "carol")
	refused("groups from SCIM with no admin there", fromSCIM, "Only 0 people would hold the admin role", carol)
	refused("together with another company sign-in", `{"changes":[{"key":"identity.oidc_groups_source","value":"scim"},{"key":"identity.company_provider","value":"microsoft"}]}`, "one after the other", carol)

	// The provider sent somebody else as the admin first.
	alice := pushed(t, s, "Users", `{"userName":"alice@firm.example","externalId":"mock-sub-alice","active":true}`)
	give(pushed(t, s, "Groups", `{"displayName":"Admins","members":[{"value":"`+alice+`"}]}`))
	signIn(t, s, "oidc", "alice")
	refused("groups from SCIM without oneself", fromSCIM, "you could no longer change the settings", carol)
	mine := pushed(t, s, "Users", `{"userName":"carol@firm.example","externalId":"mock-sub-carol","active":true}`)
	give(pushed(t, s, "Groups", `{"displayName":"Operators","members":[{"value":"`+mine+`"}]}`))
	if rec := change(fromSCIM, carol); rec.Code != http.StatusOK {
		t.Fatalf("groups from SCIM = %d %s", rec.Code, rec.Body)
	}
	if err := s.scim.Tend(ctx); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, scimDirectory, carol); rec.Code != http.StatusOK {
		t.Errorf("Carol, admin by a SCIM group = %d %s", rec.Code, rec.Body)
	}
	var claims int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM external_groups WHERE provider = 'oidc' AND group_id = 'iglu-admin'`).Scan(&claims); err != nil || claims != 0 {
		t.Errorf("%d groups of the claims are left (%v)", claims, err)
	}
	refused("back to the claims, which may name nobody", fromClaim, "Only 0 people", carol)

	// With a role of her own the admin may go back, and so may the break-glass
	// account. Nobody keeps a group of the directory until their next check.
	if _, err := pool.Exec(ctx, `INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT r.id, 'user', i.user_id::text FROM roles r, identities i
		WHERE r.name = 'admin' AND i.provider = 'oidc' AND i.login LIKE 'carol@%'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.identity.SetUpBreakGlass(ctx); err != nil {
		t.Fatal(err)
	}
	glass := identity.Session{AuthProvider: identity.BreakGlass}
	if err := pool.QueryRow(ctx, `SELECT id::text FROM users WHERE display_name = $1`, identity.BreakGlassName).Scan(&glass.UserID); err != nil {
		t.Fatal(err)
	}
	if why, err := s.groupsRefused(ctx, glass, []settings.Change{{Key: sourceKey, Value: json.RawMessage(`"claim"`)}}); why != "" || err != nil {
		t.Errorf("groups from the claims, by the break-glass account: %q %v", why, err)
	}
	if rec := change(fromClaim, carol); rec.Code != http.StatusOK {
		t.Fatalf("groups from the claims again = %d %s", rec.Code, rec.Body)
	}
	if n := count(t, pool, "external_groups WHERE provider = 'oidc'"); n != 0 {
		t.Errorf("%d groups of the directory are left", n)
	}
}

// Extension spec §36.6: only people of the directory may sign in, and nobody
// locks themselves out with it.
func TestTheDirectoryCanDecideWhoSignsIn(t *testing.T) {
	s, pool := authServer(t)
	change := func(who *http.Cookie, pairs ...string) *httptest.ResponseRecorder {
		var changes []string
		for i := 0; i < len(pairs); i += 2 {
			changes = append(changes, `{"key":"identity.`+pairs[i]+`","value":`+pairs[i+1]+`}`)
		}
		return send(s, http.MethodPatch, "/api/admin/settings", `{"changes":[`+strings.Join(changes, ",")+`]}`, who)
	}
	refused := func(when, want string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusConflict || !strings.Contains(decode[Error](t, rec).Message, want) {
			t.Errorf("%s = %d %s, want 409 with %q", when, rec.Code, rec.Body, want)
		}
	}
	carol := signIn(t, s, "microsoft", "carol")
	if _, err := pool.Exec(t.Context(), `INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'oidc_group', 'iglu-admin' FROM roles WHERE name = 'admin'`); err != nil {
		t.Fatal(err)
	}
	refused("while SCIM is off", "needs SCIM turned on", change(carol, "scim_required", "true"))
	letIn(t, s, carol)
	oidcCompany(t, s, pool)
	carol, dave := signIn(t, s, "oidc", "carol"), signIn(t, s, "oidc", "dave")
	refused("without a record of oneself", "no active record of you", change(carol, "scim_required", "true"))
	pushed(t, s, "Users", `{"userName":"carol@firm.example","externalId":"mock-sub-carol","active":true}`)
	if got := decode[ScimDirectory](t, call(s, http.MethodGet, scimDirectory, carol)); got.WithoutRecord != 2 { // Dave, and Carol's Microsoft account, another person
		t.Errorf("%d people without a record, want 2", got.WithoutRecord)
	}
	if rec := change(carol, "scim_required", "true"); rec.Code != http.StatusOK {
		t.Fatalf("turning it on = %d %s", rec.Code, rec.Body)
	}
	if err := s.scim.Tend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rec := call(s, http.MethodGet, "/api/me", dave); rec.Code != http.StatusUnauthorized {
		t.Errorf("somebody without a record = %d, want their session ended", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/me", carol); rec.Code != http.StatusOK {
		t.Errorf("somebody with a record = %d", rec.Code)
	}
	if n := count(t, pool, "audit_events WHERE action = 'scim.sessions.end'"); n != 1 {
		t.Errorf("%d audit entries of the sessions, want 1", n)
	}
	refused("SCIM off meanwhile", "needs SCIM turned on", change(carol, "scim_enabled", "false"))
	// The break-glass account has no record, and may import settings that keep it on.
	if why, err := s.directoryRefused(t.Context(), identity.Session{AuthProvider: identity.BreakGlass}, map[string]json.RawMessage{requiredKey: json.RawMessage("true")}); why != "" || err != nil {
		t.Errorf("sent again by the break-glass account: %q %v", why, err)
	}
	refused("both off, with nothing else to notice leavers by", "notices leavers only by a refresh token", change(carol, "scim_required", "false", "scim_enabled", "false"))
	testSignIn(t, s, carol, "carol") // which finds a refresh token
	if rec := change(carol, "scim_required", "false", "scim_enabled", "false"); rec.Code != http.StatusOK {
		t.Errorf("both off = %d %s", rec.Code, rec.Body)
	}
}

// §34.6: the directory belongs to a provider, so it goes with it.
func TestAnotherIssuerEmptiesTheDirectory(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	letIn(t, s, carol)
	pushed(t, s, "Users", `{"userName":"alice@firm.example","externalId":"mock-sub-alice"}`)
	const other = `"changes":[{"key":"identity.oidc_issuer","value":"https://login.other.example"}]}`
	rec := send(s, http.MethodPatch, "/api/admin/settings", `{`+other, carol)
	if got := decode[Error](t, rec); rec.Code != http.StatusConflict || got.Error != "other_provider" || !strings.Contains(got.Message, "directory has 1 person or group") || strings.Contains(got.Message, "account") {
		t.Fatalf("another issuer = %d %s", rec.Code, rec.Body)
	}
	if n := count(t, pool, "scim_people"); n != 1 {
		t.Errorf("%d records after the refusal, want 1", n)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/settings", `{"disable_oidc_accounts":true,`+other, carol); rec.Code != http.StatusOK {
		t.Fatalf("another issuer, confirmed = %d %s", rec.Code, rec.Body)
	}
	if n := count(t, pool, "scim_people") + count(t, pool, "scim_tokens"); n != 0 {
		t.Errorf("%d records and tokens are left", n)
	}
	if rec := push(s, http.MethodGet, "/scim/v2/Users", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("the old provider's token = %d, want 401", rec.Code)
	}
	if n := count(t, pool, "audit_events WHERE action = 'scim.directory.delete' AND details_json->>'records' = '1'"); n != 1 {
		t.Errorf("%d audit entries, want 1", n)
	}
}

// §36.3: Test sign-in shows whether the directory knows the person who tests.
func TestTestSignInShowsTheRecord(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	record := func() *DirectoryRecord {
		t.Helper()
		testSignIn(t, s, carol, "carol")
		last := decode[SignInTest](t, call(s, http.MethodGet, oidcTest, carol)).Last
		if last == nil {
			t.Fatal("the test left no report")
		}
		return last.Found.Record
	}
	if got := record(); got != nil {
		t.Errorf("while SCIM is off = %+v", got)
	}
	letIn(t, s, carol)
	if got := record(); got == nil || got.Found {
		t.Errorf("with no record = %+v", got)
	}
	id := pushed(t, s, "Users", `{"userName":"carol@firm.example","externalId":"mock-sub-carol","active":true}`)
	pushed(t, s, "Groups", `{"displayName":"Admins","members":[{"value":"`+id+`"}]}`)
	if got := record(); got == nil || !got.Found || deref(got.UserName) != "carol@firm.example" || !deref(got.Active) || got.GroupsTotal != 1 || got.Groups[0] != "Admins" {
		t.Errorf("with a record = %+v", got)
	}
}

// §36.5, criterion 13: a role and a link belong to the group's ID, so they
// outlast a new name and are shown by it.
func TestARenamedGroupKeepsItsRoleAndLink(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	letIn(t, s, carol)
	quants := pushed(t, s, "Groups", `{"displayName":"Quants","members":[]}`)
	if _, err := pool.Exec(t.Context(), `INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT r.id, 'oidc_group', g FROM roles r, unnest($1::text[]) g WHERE r.name = 'helpdesk'`, []string{quants, "iglu-helpdesk"}); err != nil {
		t.Fatal(err)
	}
	var group string
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Desk') RETURNING id::text`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/groups/"+group+"/external-links", `{"provider":"oidc","ref":"`+quants+`","name":"Quants"}`, carol); rec.Code >= 300 {
		t.Fatalf("a link = %d %s", rec.Code, rec.Body)
	}
	oidcCompany(t, s, pool)
	if rec := push(s, http.MethodPatch, "/scim/v2/Groups/"+quants, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"displayName":"Quant desk"}}]}`); rec.Code >= 300 {
		t.Fatalf("a new name = %d %s", rec.Code, rec.Body)
	}
	give := func(code, role string) *http.Cookie { // admins of their own, whatever the groups say
		t.Helper()
		session := signIn(t, s, "oidc", code)
		if _, err := pool.Exec(t.Context(), `INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT r.id, 'user', $2 FROM roles r WHERE r.name = $1`, role, me(t, s, session).Id.String()); err != nil {
			t.Fatal(err)
		}
		return session
	}
	carol = give("carol", "admin")
	statuses := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, a := range decode[struct{ Assignments []RoleAssignment }](t, call(s, http.MethodGet, "/api/admin/role-assignments", carol)).Assignments {
			if a.PrincipalType == "oidc_group" {
				out[a.PrincipalId+"/"+a.PrincipalName] = string(a.Status)
			}
		}
		return out
	}
	want := func(when, scim, claim string) {
		t.Helper()
		if got := statuses(); len(got) != 2 || got[quants+"/Quant desk"] != scim || got["iglu-helpdesk/"] != claim {
			t.Errorf("%s: %v, want %s for the group of SCIM and %s for the one of the claims", when, got, scim, claim)
		}
	}
	want("groups by claim", "not_in_use", "active")
	for source, statuses := range map[string][2]string{"scim": {"active", "not_in_use"}, "none": {"not_in_use", "not_in_use"}} {
		if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('identity.oidc_groups_source', to_jsonb($1::text)) ON CONFLICT (key) DO UPDATE SET value_json = excluded.value_json`, source); err != nil {
			t.Fatal(err)
		}
		want("groups by "+source, statuses[0], statuses[1])
	}
	if got := decode[GroupDetail](t, call(s, http.MethodGet, "/api/admin/groups/"+group, carol)); len(got.Links) != 1 || got.Links[0].Name != "Quant desk" {
		t.Errorf("the link = %+v", got.Links)
	}
}
