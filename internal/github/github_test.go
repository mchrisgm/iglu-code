package github

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

const (
	clientID = "Iv23liAbCdEfGhIjKlMn"
	secret   = "login-secret-from-the-cookie-0123456789abcdefghi" //nolint:gosec // G101: a made-up value for tests
)

// fakeGitHub stands in for github.com and api.github.com: the token endpoint,
// the signed-in user and their organisation memberships.
type fakeGitHub struct {
	*httptest.Server
	tokenForm   url.Values        // the last token request
	tokenBody   string            // what the token endpoint answers
	user        string            // what GET /user answers
	memberships map[string]string // org (lower case) -> membership state
	orgStatus   map[string]int    // org -> a status other than 200/404
	asked       []string          // the API paths asked, in order
	teams       []string          // each page GET /user/teams answers, in order
	teamsStatus int               // a status other than 200 for /user/teams
	emails      string            // what GET /user/emails answers; empty: 403
}

func newFake(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{
		tokenBody:   `{"access_token":"ghu_user","expires_in":28800,"refresh_token":"ghr_user","refresh_token_expires_in":15897600,"token_type":"bearer","scope":""}`,
		user:        `{"id":583231,"login":"hugo","name":"Hugo Contractor","email":"hugo@contractor.example"}`,
		memberships: map[string]string{"firm": "active"},
		orgStatus:   map[string]int{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.tokenForm = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(f.tokenBody)) // GitHub answers 200 even for a refused code
	})
	api := func(handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.asked = append(f.asked, r.URL.EscapedPath())
			if r.Header.Get("Authorization") != "Bearer ghu_user" || r.Header.Get("X-GitHub-Api-Version") == "" {
				http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
				return
			}
			handler(w, r)
		}
	}
	mux.HandleFunc("GET /api/user", api(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(f.user))
	}))
	mux.HandleFunc("GET /api/user/memberships/orgs/{org}", api(func(w http.ResponseWriter, r *http.Request) {
		org := strings.ToLower(r.PathValue("org"))
		if status, ok := f.orgStatus[org]; ok {
			http.Error(w, `{"message":"no"}`, status)
			return
		}
		state, ok := f.memberships[org]
		if !ok {
			http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"state": state, "role": "member"})
	}))
	mux.HandleFunc("GET /api/user/teams", api(func(w http.ResponseWriter, r *http.Request) {
		if f.teamsStatus != 0 {
			http.Error(w, `{"message":"no"}`, f.teamsStatus)
			return
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if r.URL.Query().Get("per_page") != "100" || page < 1 || page > len(f.teams) {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(f.teams[page-1]))
	}))
	// Not in asked: the emails are optional, and the order tests ignore them.
	mux.HandleFunc("GET /api/user/emails", func(w http.ResponseWriter, r *http.Request) {
		if f.emails == "" || r.Header.Get("Authorization") != "Bearer ghu_user" {
			http.Error(w, `{"message":"Resource not accessible by integration"}`, http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(f.emails))
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeGitHub) provider(orgs ...string) *Provider {
	return New(Config{
		WebURL:       f.URL,
		APIURL:       f.URL + "/api",
		ClientID:     clientID,
		ClientSecret: "app-secret",
		RedirectURL:  "https://iglu.firm.example/auth/callback/github",
		Orgs:         orgs,
	})
}

func TestAuthURLCarriesStateAndPKCEButNotTheSecret(t *testing.T) {
	f := newFake(t)
	raw := f.provider("firm").AuthURL("the-state", secret)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != f.URL+"/login/oauth/authorize" {
		t.Errorf("authorize endpoint = %s", got)
	}
	challenge := sha256.Sum256([]byte(secret))
	for key, want := range map[string]string{
		"client_id":             clientID,
		"redirect_uri":          "https://iglu.firm.example/auth/callback/github",
		"state":                 "the-state",
		"code_challenge_method": "S256",
		"code_challenge":        base64.RawURLEncoding.EncodeToString(challenge[:]),
		"allow_signup":          "false",
		"scope":                 "offline_access",
	} {
		if got := u.Query().Get(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	if strings.Contains(raw, secret) {
		t.Error("the login secret is in the address")
	}
}

func TestDefaultsPointAtGitHub(t *testing.T) {
	p := New(Config{ClientID: clientID})
	if got := p.AuthURL("s", secret); !strings.HasPrefix(got, "https://github.com/login/oauth/authorize?") {
		t.Errorf("AuthURL = %s", got)
	}
	if p.api != "https://api.github.com" {
		t.Errorf("api = %s", p.api)
	}
}

func TestExchangeIdentifiesAnActiveMemberByNumericID(t *testing.T) {
	f := newFake(t)
	got, err := f.provider("firm").Exchange(context.Background(), "the-code", secret)
	if err != nil {
		t.Fatal(err)
	}
	want := identity.Profile{Provider: identity.GitHub, Subject: "583231", Login: "hugo", DisplayName: "Hugo Contractor", Email: "hugo@contractor.example", RefreshToken: "ghr_user", Groups: []identity.ExternalGroup{}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("profile = %+v, want %+v", got, want)
	}
	for key, want := range map[string]string{
		"code":          "the-code",
		"code_verifier": secret,
		"client_id":     clientID,
		"client_secret": "app-secret",
		"redirect_uri":  "https://iglu.firm.example/auth/callback/github",
	} {
		if got := f.tokenForm.Get(key); got != want {
			t.Errorf("token request %s = %q, want %q", key, got, want)
		}
	}
}

func TestExchangeFallsBackToTheLoginWhenThereIsNoName(t *testing.T) {
	f := newFake(t)
	f.user = `{"id":7,"login":"hugo","name":null,"email":null}`
	got, err := f.provider("firm").Exchange(context.Background(), "c", secret)
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != "hugo" || got.Email != "" || got.Subject != "7" {
		t.Errorf("profile = %+v", got)
	}
}

func TestExchangeAcceptsActiveMembershipOfAnyAllowedOrg(t *testing.T) {
	f := newFake(t)
	f.memberships = map[string]string{"firm-ds": "active"}
	if _, err := f.provider("firm", "Firm-DS").Exchange(context.Background(), "c", secret); err != nil {
		t.Fatalf("member of the second org: %v", err)
	}
	if want := []string{"/api/user", "/api/user/memberships/orgs/firm", "/api/user/memberships/orgs/Firm-DS", "/api/user/teams"}; strings.Join(f.asked, " ") != strings.Join(want, " ") {
		t.Errorf("asked %q, want %q", f.asked, want)
	}
}

func TestExchangeDeniesPeopleWhoAreNotActiveMembers(t *testing.T) {
	for name, set := range map[string]func(f *fakeGitHub) []string{
		"not a member":      func(f *fakeGitHub) []string { f.memberships = nil; return []string{"firm"} },
		"invited only":      func(f *fakeGitHub) []string { f.memberships["firm"] = "pending"; return []string{"firm"} },
		"app blocked":       func(f *fakeGitHub) []string { f.orgStatus["firm"] = http.StatusForbidden; return []string{"firm"} },
		"no orgs set":       func(*fakeGitHub) []string { return nil },
		"another org":       func(*fakeGitHub) []string { return []string{"elsewhere"} },
		"unknown state":     func(f *fakeGitHub) []string { f.memberships["firm"] = ""; return []string{"firm"} },
		"capitalised state": func(f *fakeGitHub) []string { f.memberships["firm"] = "Active"; return []string{"firm"} },
	} {
		f := newFake(t)
		orgs := set(f)
		_, err := f.provider(orgs...).Exchange(context.Background(), "c", secret)
		if !errors.Is(err, identity.ErrDenied) {
			t.Errorf("%s: err = %v, want identity.ErrDenied", name, err)
		}
	}
}

func TestExchangeFailsWithoutDenyingWhenGitHubIsBroken(t *testing.T) {
	for name, set := range map[string]func(f *fakeGitHub){
		"refused code":       func(f *fakeGitHub) { f.tokenBody = `{"error":"bad_verification_code","error_description":"expired"}` },
		"no token":           func(f *fakeGitHub) { f.tokenBody = `{}` },
		"membership outage":  func(f *fakeGitHub) { f.orgStatus["firm"] = http.StatusBadGateway },
		"user without an id": func(f *fakeGitHub) { f.user = `{"login":"hugo"}` },
		"user without login": func(f *fakeGitHub) { f.user = `{"id":9}` },
		"user is not JSON":   func(f *fakeGitHub) { f.user = `<html>` },
	} {
		f := newFake(t)
		set(f)
		_, err := f.provider("firm").Exchange(context.Background(), "c", secret)
		if err == nil || errors.Is(err, identity.ErrDenied) {
			t.Errorf("%s: err = %v, want a failure that is not a denial", name, err)
		}
		if err != nil && (strings.Contains(err.Error(), "ghu_user") || strings.Contains(err.Error(), "app-secret")) {
			t.Errorf("%s: the error carries a credential: %v", name, err)
		}
	}
}

func TestOrgNamesCannotReachAnotherPath(t *testing.T) {
	f := newFake(t)
	_, err := f.provider("../../user").Exchange(context.Background(), "c", secret)
	if !errors.Is(err, identity.ErrDenied) {
		t.Errorf("err = %v, want identity.ErrDenied", err)
	}
	if len(f.asked) != 2 || f.asked[1] != "/api/user/memberships/orgs/..%2F..%2Fuser" {
		t.Errorf("asked %q", f.asked)
	}
}

func TestRefreshChecksMembershipAndReturnsTheNewToken(t *testing.T) {
	f := newFake(t)
	f.tokenBody = `{"access_token":"ghu_user","expires_in":28800,"refresh_token":"ghr_next","refresh_token_expires_in":15897600,"token_type":"bearer"}`
	got, err := f.provider("firm").Refresh(context.Background(), "ghr_user")
	if err != nil || got.RefreshToken != "ghr_next" {
		t.Fatalf("Refresh = %+v, %v; want ghr_next", got, err)
	}
	for key, want := range map[string]string{"grant_type": "refresh_token", "refresh_token": "ghr_user", "client_id": clientID, "client_secret": "app-secret"} {
		if got := f.tokenForm.Get(key); got != want {
			t.Errorf("token request %s = %q, want %q", key, got, want)
		}
	}
	if want := "/api/user/memberships/orgs/firm /api/user/teams"; strings.Join(f.asked, " ") != want {
		t.Errorf("asked %q, want %q", f.asked, want)
	}
}

func TestRefreshReportsALostMembershipButStillReturnsTheNewToken(t *testing.T) {
	f := newFake(t)
	f.tokenBody = `{"access_token":"ghu_user","refresh_token":"ghr_next","token_type":"bearer"}`
	f.memberships = map[string]string{}
	got, err := f.provider("firm").Refresh(context.Background(), "ghr_user")
	if !errors.Is(err, identity.ErrRevoked) {
		t.Fatalf("err = %v, want ErrRevoked", err)
	}
	// GitHub has already retired the old token, so the new one must not be lost.
	if got.RefreshToken != "ghr_next" {
		t.Errorf("token = %q, want ghr_next", got.RefreshToken)
	}
}

func TestRefreshKeepsTheNewTokenWhenMembershipCannotBeAsked(t *testing.T) {
	f := newFake(t)
	f.tokenBody = `{"access_token":"ghu_user","refresh_token":"ghr_next","token_type":"bearer"}`
	f.orgStatus["firm"] = http.StatusInternalServerError
	got, err := f.provider("firm").Refresh(context.Background(), "ghr_user")
	if err == nil || errors.Is(err, identity.ErrRevoked) || got.RefreshToken != "ghr_next" {
		t.Fatalf("Refresh = %+v, %v; want ghr_next and a failure that is not ErrRevoked", got, err)
	}
}

func TestRefreshReportsADeadTokenButNotAWrongClientSecret(t *testing.T) {
	f := newFake(t)
	f.tokenBody = `{"error":"bad_refresh_token","error_description":"The refresh token passed is incorrect or expired."}`
	if got, err := f.provider("firm").Refresh(context.Background(), "ghr_user"); !errors.Is(err, identity.ErrRevoked) || got.RefreshToken != "" {
		t.Fatalf("dead token: Refresh = %+v, %v; want ErrRevoked", got, err)
	}
	f.tokenBody = `{"error":"incorrect_client_credentials","error_description":"The client_id and/or client_secret passed are incorrect."}`
	if _, err := f.provider("firm").Refresh(context.Background(), "ghr_user"); err == nil || errors.Is(err, identity.ErrRevoked) {
		t.Fatalf("wrong client secret: err = %v, want a failure that is not ErrRevoked", err)
	}
	if len(f.asked) != 0 {
		t.Errorf("asked %q after a refused refresh", f.asked)
	}
}

// A full page of 100 teams in another organisation, so the second page is asked for.
func otherOrgPage() string {
	teams := make([]string, 100)
	for i := range teams {
		teams[i] = fmt.Sprintf(`{"id":%d,"slug":"t%d","name":"T","organization":{"login":"elsewhere"}}`, 9000+i, i)
	}
	return "[" + strings.Join(teams, ",") + "]"
}

func TestExchangeReadsTheTeamsInAllowedOrganisationsOnly(t *testing.T) {
	f := newFake(t)
	f.teams = []string{
		otherOrgPage(),
		`[{"id":11,"slug":"quant-devs","name":"Quant Devs","organization":{"login":"Firm"}},
		  {"id":12,"slug":"platform","name":"Platform","organization":{"login":"firm-ds"}},
		  {"id":11,"slug":"quant-devs","name":"Quant Devs","organization":{"login":"Firm"}}]`,
	}
	got, err := f.provider("firm", "Firm-DS").Exchange(context.Background(), "c", secret)
	if err != nil {
		t.Fatal(err)
	}
	want := []identity.ExternalGroup{{ID: "11", Name: "Firm/quant-devs"}, {ID: "12", Name: "firm-ds/platform"}}
	if !reflect.DeepEqual(got.Groups, want) {
		t.Errorf("groups = %+v, want %+v", got.Groups, want)
	}
}

func TestExchangeFailsWhenTeamsCannotBeRead(t *testing.T) {
	f := newFake(t)
	f.teamsStatus = http.StatusInternalServerError
	_, err := f.provider("firm").Exchange(context.Background(), "c", secret)
	if err == nil || errors.Is(err, identity.ErrDenied) {
		t.Fatalf("err = %v, want a failure that is not a refusal", err)
	}
}

func TestRefreshReturnsTheTeamsAndKeepsTheTokenWhenTheyCannotBeRead(t *testing.T) {
	f := newFake(t)
	f.tokenBody = `{"access_token":"ghu_user","refresh_token":"ghr_next","token_type":"bearer"}`
	f.teams = []string{`[{"id":11,"slug":"quant-devs","name":"Quant Devs","organization":{"login":"firm"}}]`}
	got, err := f.provider("firm").Refresh(context.Background(), "ghr_user")
	if err != nil || got.RefreshToken != "ghr_next" || len(got.Groups) != 1 || got.Groups[0].ID != "11" {
		t.Fatalf("Refresh = %+v, %v; want ghr_next and team 11", got, err)
	}
	f.teamsStatus = http.StatusBadGateway
	got, err = f.provider("firm").Refresh(context.Background(), "ghr_user")
	if err == nil || errors.Is(err, identity.ErrRevoked) || got.RefreshToken != "ghr_next" {
		t.Fatalf("Refresh = %+v, %v; want ghr_next beside a failure that is not ErrRevoked", got, err)
	}
}

// Spec §4.2: verified GitHub emails can match an invitation when an admin
// allows it; without the permission there are none, and sign-in goes on.
func TestExchangeListsOnlyVerifiedEmails(t *testing.T) {
	f := newFake(t)
	got, err := f.provider("firm").Exchange(context.Background(), "c", secret)
	if err != nil || got.VerifiedEmails != nil {
		t.Fatalf("no permission: %v %v", got.VerifiedEmails, err)
	}
	f.emails = `[{"email":"hugo@firm.example","verified":true,"primary":true,"visibility":"private"},{"email":"h@x.example","verified":false,"primary":false,"visibility":null}]`
	got, err = f.provider("firm").Exchange(context.Background(), "c", secret)
	if err != nil || len(got.VerifiedEmails) != 1 || got.VerifiedEmails[0] != "hugo@firm.example" {
		t.Errorf("verified emails = %v %v", got.VerifiedEmails, err)
	}
}
