package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/mchrisgm/iglu-code/internal/clitoken"
	"github.com/mchrisgm/iglu-code/internal/identity"
)

// form sends what an OAuth client sends: no cookie and no Origin.
func form(s *Server, target string, fields url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(fields.Encode()))
	req.Host = "iglu.firm.example"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// withToken sends what the iglu command sends.
func withToken(s *Server, method, target, token string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = "iglu.firm.example"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", "key-"+token[len(token)-8:])
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

// cliSignIn signs a machine in as the person behind session.
func cliSignIn(t *testing.T, s *Server, session *http.Cookie, scope string) clitoken.Tokens {
	t.Helper()
	d := decode[StartDeviceLogin200JSONResponse](t, form(s, "/api/device/code", url.Values{"client_id": {"iglu-cli"}, "scope": {scope}, "machine": {"test-laptop"}}))
	if rec := call(s, http.MethodPost, "/api/device/requests/"+d.UserCode+"/approve", session); rec.Code != http.StatusNoContent {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	tokens, err := s.cliTokens.Redeem(t.Context(), d.DeviceCode)
	if err != nil {
		t.Fatal(err)
	}
	return tokens
}

// The wire format is what a real OAuth client library speaks (RFC 8628).
func TestIgluLoginWithAnOAuthClientLibrary(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	srv := httptest.NewServer(s)
	defer srv.Close()
	client := oauth2.Config{ClientID: "iglu-cli", Endpoint: oauth2.Endpoint{DeviceAuthURL: srv.URL + "/api/device/code", TokenURL: srv.URL + "/api/device/token", AuthStyle: oauth2.AuthStyleInParams}}

	d, err := client.DeviceAuth(t.Context(), oauth2.SetAuthURLParam("machine", "ALICE-LAPTOP"), oauth2.SetAuthURLParam("os", "windows"), oauth2.SetAuthURLParam("client_version", "1.4.0"))
	if err != nil {
		t.Fatal(err)
	}
	if d.VerificationURI != origin+"/device" || d.VerificationURIComplete != origin+"/device?code="+d.UserCode || d.Interval != 5 || time.Until(d.Expiry) > 10*time.Minute {
		t.Errorf("device = %+v", d)
	}
	// Alice checks what asks before she decides.
	rec := call(s, http.MethodGet, "/api/device/requests/"+strings.ToLower(d.UserCode), alice)
	if r := decode[DeviceRequest](t, rec); rec.Code != http.StatusOK || r.UserCode != d.UserCode || r.Machine != "ALICE-LAPTOP" || r.Os != "windows" || r.Version != "1.4.0" ||
		deref(r.Ip) != "127.0.0.1" || !slices.Equal(r.Scopes, []string{"igloos:read", "tunnel"}) {
		t.Errorf("request = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodPost, "/api/device/requests/"+d.UserCode+"/approve", alice); rec.Code != http.StatusNoContent {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	d.Interval = 1 // the server allows the first question at once
	token, err := client.DeviceAccessToken(t.Context(), d)
	if err != nil {
		t.Fatal(err)
	}
	if token.Type() != "Bearer" || token.Extra("minimum_version") != "0.1.0" || time.Until(token.Expiry) < 11*time.Hour {
		t.Errorf("token = %+v", token)
	}
	if rec := withToken(s, http.MethodGet, "/api/cli/igloos", token.AccessToken); rec.Code != http.StatusOK {
		t.Errorf("igloos = %d %s", rec.Code, rec.Body)
	}
	// The library refreshes with the refresh token, which changes each time.
	token.Expiry = time.Now()
	fresh, err := client.TokenSource(t.Context(), token).Token()
	if err != nil || fresh.AccessToken == token.AccessToken || fresh.RefreshToken == token.RefreshToken {
		t.Fatalf("refresh = %+v, %v", fresh, err)
	}
	got := strings.Join(events(t, pool), "\n")
	aliceID := userID(t, pool, "Alice Adams")
	for _, want := range []string{"cli_login.approve success " + aliceID, "cli_token.issue success " + aliceID} {
		if !strings.Contains(got, want) {
			t.Errorf("no audit event %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "ALICE-LAPTOP") || strings.Contains(got, d.UserCode) || strings.Contains(got, token.AccessToken) {
		t.Errorf("the audit log holds more than it should:\n%s", got)
	}
}

func TestDeviceSignInRefusals(t *testing.T) {
	s, pool := authServer(t)
	refusal := func(rec *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if got := decode[OAuthErrorJSONResponse](t, rec); rec.Code != status || got.Error != code || got.ErrorDescription == "" {
			t.Errorf("got %d %s; want %d %s", rec.Code, rec.Body, status, code)
		}
	}
	refusal(form(s, "/api/device/code", url.Values{"client_id": {"other"}}), 400, "invalid_client")
	refusal(form(s, "/api/device/code", url.Values{"client_id": {"iglu-cli"}, "scope": {"admin"}}), 400, "invalid_scope")
	old := form(s, "/api/device/code", url.Values{"client_id": {"iglu-cli"}, "client_version": {"0.0.9"}})
	refusal(old, 400, "invalid_client")
	if !strings.Contains(old.Body.String(), "https://github.com/mchrisgm/iglu-code/releases") {
		t.Errorf("an old command is not told where the new one is: %s", old.Body)
	}
	refusal(form(s, "/api/device/token", url.Values{"grant_type": {"password"}}), 400, "unsupported_grant_type")
	refusal(form(s, "/api/device/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"iglu_rt_made-up"}}), 400, "invalid_grant")

	d := decode[StartDeviceLogin200JSONResponse](t, form(s, "/api/device/code", url.Values{"client_id": {"iglu-cli"}}))
	poll := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {d.DeviceCode}}
	refusal(form(s, "/api/device/token", poll), 400, "authorization_pending")
	request := "/api/device/requests/" + d.UserCode
	for _, target := range []string{request, request + "/approve", request + "/deny"} {
		method := http.MethodPost
		if target == request {
			method = http.MethodGet
		}
		if rec := call(s, method, target); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a session = %d", method, target, rec.Code)
		}
	}
	bob := signIn(t, s, "microsoft", "bob")
	req := httptest.NewRequest(http.MethodPost, request+"/approve", nil)
	req.Host = "iglu.firm.example"
	req.Header.Set("Origin", "https://evil.example")
	req.AddCookie(bob)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("another site's approval = %d", rec.Code)
	}
	if rec := call(s, http.MethodPost, request+"/deny", bob); rec.Code != http.StatusNoContent {
		t.Fatalf("deny = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodPost, request+"/approve", bob); rec.Code != http.StatusNotFound {
		t.Errorf("approve after deny = %d", rec.Code)
	}
	refusal(form(s, "/api/device/token", poll), 400, "access_denied")
	if got := events(t, pool); !slices.ContainsFunc(got, func(e string) bool { return strings.HasPrefix(e, "cli_login.deny success") }) {
		t.Errorf("the refusal is not audited: %v", got)
	}
}

func TestTheBreakGlassAccountApprovesNoMachine(t *testing.T) {
	s, _ := authServer(t)
	secret, err := s.identity.SetUpBreakGlass(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	password, _, err := s.identity.EnableBreakGlass(t.Context(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := identity.TOTPCode(secret, time.Now())
	glass := cookie(breakGlassCall(s, `{"password":"`+password+`","code":"`+code+`"}`), sessionCookie)
	d := decode[StartDeviceLogin200JSONResponse](t, form(s, "/api/device/code", url.Values{"client_id": {"iglu-cli"}}))
	if rec := call(s, http.MethodPost, "/api/device/requests/"+d.UserCode+"/approve", glass); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "break_glass" {
		t.Errorf("approve = %d %s", rec.Code, rec.Body)
	}
}

func TestACLITokenOpensOnlyItsOwnOperations(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // an admin in the browser
	signIn(t, s, "microsoft", "alice")
	igloo := hostingIgloo(t, s, pool)
	both, reads := cliSignIn(t, s, carol, ""), cliSignIn(t, s, carol, "igloos:read")

	for _, target := range []string{"/api/me", "/api/admin/users", "/api/me/sessions", "/api/me/cli-tokens", "/api/igloos", "/api/igloos/" + igloo} {
		if rec := withToken(s, http.MethodGet, target, both.Access); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "insufficient_scope" {
			t.Errorf("GET %s with a CLI token = %d %s", target, rec.Code, rec.Body)
		}
	}
	start := "/api/igloos/" + igloo + "/start"
	if rec := withToken(s, http.MethodPost, start, reads.Access); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "insufficient_scope" {
		t.Errorf("start with igloos:read = %d %s", rec.Code, rec.Body)
	}
	// Alice's igloo: an admin's token reaches no further than their own.
	if rec := withToken(s, http.MethodPost, start, both.Access); rec.Code != http.StatusNotFound {
		t.Errorf("start someone else's igloo = %d %s", rec.Code, rec.Body)
	}
	// A token never leans on the browser's cookie beside it.
	for _, token := range []string{"iglu_at_made-up-token", both.Refresh} {
		if rec := withToken(s, http.MethodGet, "/api/cli/igloos", "iglu_at_"+token, carol); rec.Code != http.StatusUnauthorized {
			t.Errorf("a bad token beside a good cookie = %d", rec.Code)
		}
	}
	// A role is held by a Microsoft sign-in in the browser alone.
	ctx, ok := s.cliSession(t.Context(), httptest.NewRecorder(), "ListCliIgloos", both.Access)
	if session, _ := currentSession(ctx); !ok || session.Admin() {
		t.Errorf("a CLI token holds roles: %+v", session)
	}
	// Another kind of Authorization header changes nothing.
	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("Authorization", "Basic Zm9vOmJhcg==")
	req.AddCookie(carol)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("a proxy's Authorization header = %d", rec.Code)
	}
}

func TestTheProfileListsAndRevokesMachines(t *testing.T) {
	s, _ := authServer(t)
	alice, bob := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "bob")
	list := func(who *http.Cookie) []CliToken {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/me/cli-tokens", who)
		if rec.Code != http.StatusOK {
			t.Fatalf("list = %d %s", rec.Code, rec.Body)
		}
		return decode[ListMyCliTokens200JSONResponse](t, rec).Tokens
	}
	if got := list(alice); got == nil || len(got) != 0 {
		t.Errorf("list = %v, want an empty one", got)
	}
	first, second := cliSignIn(t, s, alice, ""), cliSignIn(t, s, alice, "")
	if got := list(alice); len(got) != 2 {
		t.Fatalf("list = %+v", got)
	}
	target := "/api/me/cli-tokens/" + first.ID
	if rec := call(s, http.MethodDelete, target, bob); rec.Code != http.StatusNotFound {
		t.Errorf("Bob revokes Alice's machine = %d", rec.Code)
	}
	if rec := call(s, http.MethodDelete, target, alice); rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := withToken(s, http.MethodGet, "/api/cli/igloos", first.Access); rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") == "" {
		t.Errorf("a revoked token = %d", rec.Code)
	}
	if got := list(alice); len(got) != 1 || got[0].Id.String() != second.ID {
		t.Errorf("list = %+v, want the second machine", got)
	}
	// Signing out everywhere takes the command line with it (spec §24.7).
	if ok, err := s.identity.SignOutEverywhere(context.Background(), second.UserID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if rec := withToken(s, http.MethodGet, "/api/cli/igloos", second.Access); rec.Code != http.StatusUnauthorized {
		t.Errorf("a token after signing out everywhere = %d", rec.Code)
	}
}

func TestIgluLogoutAndACopiedSignInAreAudited(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	left, copied := cliSignIn(t, s, alice, ""), cliSignIn(t, s, alice, "")
	for range 2 { // RFC 7009: a token that had ended is no error
		if rec := form(s, "/api/device/revoke", url.Values{"token": {left.Refresh}}); rec.Code != http.StatusOK {
			t.Errorf("revoke = %d %s", rec.Code, rec.Body)
		}
	}
	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {copied.Refresh}}
	if rec := form(s, "/api/device/token", refresh); rec.Code != http.StatusOK {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body)
	}
	if rec := form(s, "/api/device/token", refresh); rec.Code != http.StatusBadRequest {
		t.Errorf("the same refresh token again = %d", rec.Code)
	}
	var revoked []string
	for _, e := range events(t, pool) {
		if strings.HasPrefix(e, "cli_token.revoke") {
			revoked = append(revoked, e)
		}
	}
	id := userID(t, pool, "Alice Adams")
	want := []string{`cli_token.revoke success ` + id + ` ` + left.ID + ` {"reason": "logout"}`, `cli_token.revoke success ` + id + ` ` + copied.ID + ` {"reason": "refresh_token_reused"}`}
	if !slices.Equal(revoked, want) {
		t.Errorf("events = %v\nwant %v", revoked, want)
	}
}

func TestListCliIgloosSaysWhatTunnelsMay(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	igloo := hostingIgloo(t, s, pool)
	if rec := send(s, http.MethodPost, "/api/igloos/"+igloo+"/sites", `{"name":"myriskapp","type":"live_port","port":8501}`, alice); rec.Code != http.StatusCreated {
		t.Fatalf("site = %d %s", rec.Code, rec.Body)
	}
	token := cliSignIn(t, s, alice, "").Access
	set := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
		if err := s.settings.Load(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	get := func() CliIgloo {
		t.Helper()
		rec := withToken(s, http.MethodGet, "/api/cli/igloos", token)
		got := decode[ListCliIgloos200JSONResponse](t, rec)
		if rec.Code != http.StatusOK || got.LocalPort != 7700 || len(got.Igloos) != 1 {
			t.Fatalf("igloos = %d %s", rec.Code, rec.Body)
		}
		return got.Igloos[0]
	}
	ig := get()
	if ig.Id.String() != igloo || ig.Name != "risk" || ig.Status != "running" || len(ig.Sites) != 1 || ig.Sites[0].Name != "myriskapp" || deref(ig.Sites[0].Port) != 8501 {
		t.Errorf("igloo = %+v", ig)
	}
	if ig.Forward.Allowed || !strings.Contains(ig.Forward.Reason, "policies") || !slices.Equal(ig.Forward.Ports, []string{"1024-65535"}) {
		t.Errorf("by default: forward = %+v", ig.Forward)
	}
	// The person may, but this igloo's own download setting says no (#101).
	set(`INSERT INTO settings (key, value_json) VALUES ('hosting.local_forward', 'true'), ('features.file_download', '"on"')`)
	if ig = get(); ig.Forward.Allowed || !strings.Contains(ig.Forward.Reason, "Downloads") {
		t.Errorf("downloads off in the igloo: forward = %+v", ig.Forward)
	}
	set(`UPDATE igloos SET settings_json = settings_json || '{"features.file_download": "on"}'`)
	if ig = get(); !ig.Forward.Allowed || ig.Forward.Reason != "" {
		t.Errorf("allowed: forward = %+v", ig.Forward)
	}
	// A person whose downloads need approval has no tunnels, whatever the switch says.
	set(`UPDATE settings SET value_json = '"approval"' WHERE key = 'features.file_download'`)
	if ig = get(); ig.Forward.Allowed {
		t.Errorf("downloads by approval: forward = %+v", ig.Forward)
	}
}
