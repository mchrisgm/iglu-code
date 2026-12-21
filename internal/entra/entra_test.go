package entra

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

const (
	tenant   = "0f0f0f0f-1111-2222-3333-444444444444"
	clientID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	secret   = "login-secret-from-the-cookie-0123456789abcdefghi" //nolint:gosec // G101: a made-up value for tests
)

// fakeEntra is a stand-in for login.microsoftonline.com: discovery, keys and
// the token endpoint, signing whatever claims the test asks for.
type fakeEntra struct {
	*httptest.Server
	key           *rsa.PrivateKey
	signWith      *rsa.PrivateKey // defaults to key
	claims        map[string]any
	tokenForm     url.Values // the last token request
	tokenFail     bool
	groups        string                            // what Graph answers for getMemberObjects
	graphStatus   int                               // a status other than 200 from Graph
	graphBody     string                            // the last body sent to Graph
	graphAuth     string                            // and its Authorization header
	me            string                            // what Graph answers for /me; {} when empty
	meStatus      int                               // a status other than 200 for /me
	meQuery       string                            // the last query sent to /me
	meAuth        string                            // and its Authorization header
	manager       string                            // what Graph answers for /me/manager; 404 when empty
	users         func(filter string) (int, string) // what Graph answers for /users
	managerStatus int                               // a status other than 200 or 404 for /me/manager
	nextRefresh   string                            // the refresh token a refresh answers with; may be empty
	tokenErr      string                            // the OAuth error the token endpoint answers; default invalid_grant
	adoForm       url.Values                        // the last refresh asking for Azure DevOps
	adoFail       bool                              // Azure DevOps refreshes answer consent_required
	resForm       url.Values                        // the last refresh asking for a data source's resource
	resFail       bool                              // resource refreshes answer consent_required
	down          atomic.Bool
}

func newFake(t *testing.T) *fakeEntra {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeEntra{key: key, groups: `{"value":[]}`}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /"+tenant+"/v2.0/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.URL + "/" + tenant + "/v2.0",
			"authorization_endpoint":                f.URL + "/" + tenant + "/oauth2/v2.0/authorize",
			"token_endpoint":                        f.URL + "/" + tenant + "/oauth2/v2.0/token",
			"jwks_uri":                              f.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("POST /"+tenant+"/oauth2/v2.0/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.tokenForm = r.PostForm
		w.Header().Set("Content-Type", "application/json")
		if f.tokenFail {
			w.WriteHeader(http.StatusBadRequest)
			code := f.tokenErr
			if code == "" {
				code = "invalid_grant"
			}
			_, _ = w.Write([]byte(`{"error":"` + code + `","error_description":"AADSTS50057: The user account is disabled.\r\nTrace ID: 0000aaaa"}`))
			return
		}
		if strings.HasPrefix(r.PostForm.Get("scope"), AzureDevOpsScope) {
			f.adoForm = r.PostForm
			if f.adoFail {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant","suberror":"consent_required","error_description":"AADSTS65001: The user or administrator has not consented."}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "ado-at", "refresh_token": "rt-ado", "token_type": "Bearer", "expires_in": 3600})
			return
		}
		if strings.HasSuffix(r.PostForm.Get("scope"), "/.default offline_access") {
			f.resForm = r.PostForm
			if f.resFail {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant","suberror":"consent_required","error_description":"AADSTS65001: The user or administrator has not consented."}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "res-at", "refresh_token": "rt-res", "token_type": "Bearer", "expires_in": 3600})
			return
		}
		if r.PostForm.Get("grant_type") == "refresh_token" {
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at2", "refresh_token": f.nextRefresh, "token_type": "Bearer", "expires_in": 3600})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "refresh_token": "rt-alice", "token_type": "Bearer", "expires_in": 3600, "id_token": f.sign(t)})
	})
	mux.HandleFunc("POST /graph/v1.0/me/getMemberObjects", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.graphBody, f.graphAuth = string(body), r.Header.Get("Authorization")
		if f.graphStatus != 0 {
			http.Error(w, `{"error":{"code":"no"}}`, f.graphStatus)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(f.groups))
	})
	mux.HandleFunc("GET /graph/v1.0/me", func(w http.ResponseWriter, r *http.Request) {
		f.meQuery, f.meAuth = r.URL.RawQuery, r.Header.Get("Authorization")
		if f.meStatus != 0 {
			http.Error(w, `{"error":{"code":"no"}}`, f.meStatus)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(cmp.Or(f.me, "{}")))
	})
	mux.HandleFunc("GET /graph/v1.0/users", func(w http.ResponseWriter, r *http.Request) {
		status, body := f.users(r.URL.Query().Get("$filter"))
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	mux.HandleFunc("GET /graph/v1.0/me/manager", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case f.managerStatus != 0:
			http.Error(w, `{"error":{"code":"no"}}`, f.managerStatus)
		case f.manager == "" || r.URL.RawQuery != "$select=id":
			http.Error(w, `{"error":{"code":"Request_ResourceNotFound"}}`, http.StatusNotFound)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(f.manager))
		}
	})
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.Close)
	f.claims = map[string]any{
		"iss":                f.URL + "/" + tenant + "/v2.0",
		"aud":                clientID,
		"exp":                time.Now().Add(time.Hour).Unix(),
		"iat":                time.Now().Unix(),
		"sub":                "pairwise-subject",
		"tid":                tenant,
		"oid":                "11111111-2222-3333-4444-555555555555",
		"nonce":              nonce(secret),
		"name":               "Alice Adams",
		"preferred_username": "alice@firm.example",
		"email":              "alice.adams@firm.example",
	}
	return f
}

func (f *fakeEntra) sign(t *testing.T) string {
	t.Helper()
	key := f.key
	if f.signWith != nil {
		key = f.signWith
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(f.claims)
	jws, err := signer.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := jws.CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (f *fakeEntra) provider() *Provider { return f.providerWith(false) }

func (f *fakeEntra) providerWith(azureDevOps bool) *Provider {
	return New(Config{
		AzureDevOps:  azureDevOps,
		Authority:    f.URL,
		GraphURL:     f.URL + "/graph",
		TenantID:     tenant,
		ClientID:     clientID,
		ClientSecret: "s3cret",
		RedirectURL:  "https://iglu.firm.example/auth/callback/microsoft",
	})
}

func TestAuthURLCarriesStatePKCEAndNonceButNotTheSecret(t *testing.T) {
	f := newFake(t)
	raw := f.provider().AuthURL("the-state", secret)
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Scheme + "://" + u.Host + u.Path; got != f.URL+"/"+tenant+"/oauth2/v2.0/authorize" {
		t.Errorf("authorize endpoint = %s", got)
	}
	q := u.Query()
	challenge := sha256.Sum256([]byte(secret))
	for key, want := range map[string]string{
		"response_type":         "code",
		"client_id":             clientID,
		"redirect_uri":          "https://iglu.firm.example/auth/callback/microsoft",
		"state":                 "the-state",
		"code_challenge_method": "S256",
		"code_challenge":        base64.RawURLEncoding.EncodeToString(challenge[:]),
		"nonce":                 nonce(secret),
		"scope":                 "openid profile email offline_access User.Read User.ReadBasic.All",
	} {
		if q.Get(key) != want {
			t.Errorf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
	if strings.Contains(raw, secret) {
		t.Error("the login secret is in the address")
	}
	if nonce(secret) == q.Get("code_challenge") {
		t.Error("the nonce equals the PKCE challenge; they must be derived apart")
	}
}

func TestExchangeReturnsTheVerifiedProfile(t *testing.T) {
	f := newFake(t)
	got, err := f.provider().Exchange(context.Background(), "the-code", secret)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	want := identity.Profile{
		Provider:     identity.Microsoft,
		Subject:      "11111111-2222-3333-4444-555555555555", // oid, never sub or e-mail (spec §4)
		Login:        "alice@firm.example",
		DisplayName:  "Alice Adams",
		Email:        "alice.adams@firm.example",
		RefreshToken: "rt-alice",
		Groups:       []identity.ExternalGroup{},
		Directory:    &identity.Directory{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("profile = %+v\nwant      %+v", got, want)
	}
	for key, want := range map[string]string{
		"grant_type":    "authorization_code",
		"code":          "the-code",
		"code_verifier": secret,
		"redirect_uri":  "https://iglu.firm.example/auth/callback/microsoft",
	} {
		if f.tokenForm.Get(key) != want {
			t.Errorf("token request %s = %q, want %q", key, f.tokenForm.Get(key), want)
		}
	}
}

func TestExchangeRefusesTokensThatFailACheck(t *testing.T) {
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(f *fakeEntra){
		"nonce of another login":  func(f *fakeEntra) { f.claims["nonce"] = nonce("someone-else") },
		"no nonce":                func(f *fakeEntra) { delete(f.claims, "nonce") },
		"another tenant":          func(f *fakeEntra) { f.claims["tid"] = "99999999-0000-0000-0000-000000000000" },
		"no tenant":               func(f *fakeEntra) { delete(f.claims, "tid") },
		"another app's token":     func(f *fakeEntra) { f.claims["aud"] = "another-app" },
		"another issuer":          func(f *fakeEntra) { f.claims["iss"] = "https://evil.example/" + tenant + "/v2.0" },
		"expired":                 func(f *fakeEntra) { f.claims["exp"] = time.Now().Add(-time.Hour).Unix() },
		"no oid":                  func(f *fakeEntra) { delete(f.claims, "oid") },
		"signed with another key": func(f *fakeEntra) { f.signWith = other },
		"token endpoint refuses":  func(f *fakeEntra) { f.tokenFail = true },
	} {
		f := newFake(t)
		spoil(f)
		if got, err := f.provider().Exchange(context.Background(), "the-code", secret); err == nil {
			t.Errorf("%s: Exchange accepted it and returned %+v", name, got)
		}
	}
}

func TestExchangeRecoversAfterMicrosoftWasUnreachable(t *testing.T) {
	f := newFake(t)
	p := f.provider()
	f.down.Store(true)
	if _, err := p.Exchange(context.Background(), "the-code", secret); err == nil {
		t.Fatal("Exchange succeeded while the provider was down")
	}
	f.down.Store(false)
	if _, err := p.Exchange(context.Background(), "the-code", secret); err != nil {
		t.Errorf("Exchange after recovery: %v", err)
	}
}

func TestPolicyErrorRecognisesConditionalAccess(t *testing.T) {
	const id = "7e8f9a0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b"
	for name, tc := range map[string]struct {
		description string
		policy      bool
		ref         string
	}{
		"device not compliant":  {"AADSTS53000: Device is not in required device state: compliant. Trace ID: 1 Correlation ID: " + id + " Timestamp: 2026-12-17 13:00:00Z", true, id},
		"blocked by policy":     {"AADSTS53003: Access has been blocked by Conditional Access policies. Correlation ID: " + id, true, id},
		"MFA required":          {"AADSTS50076: Due to a configuration change made by your administrator, you must use multi-factor authentication. Correlation ID: " + id, true, id},
		"no correlation id":     {"AADSTS53001: Device is not domain joined.", true, ""},
		"forged correlation id": {"AADSTS53000: x Correlation ID: <script>alert(1)</script>", true, ""},
		"user cancelled":        {"AADSTS65004: User declined to consent to access the app.", false, ""},
		"no code at all":        {"something else", false, ""},
	} {
		ref, policy := PolicyError(tc.description)
		if policy != tc.policy || ref != tc.ref {
			t.Errorf("%s: PolicyError = %q, %v; want %q, %v", name, ref, policy, tc.ref, tc.policy)
		}
	}
}

func TestRefreshReturnsTheTokenToKeep(t *testing.T) {
	f := newFake(t)
	f.nextRefresh = "rt-alice-2"
	got, err := f.provider().Refresh(context.Background(), "rt-alice")
	if err != nil || got.RefreshToken != "rt-alice-2" {
		t.Fatalf("Refresh = %+v, %v; want rt-alice-2", got, err)
	}
	for key, want := range map[string]string{"grant_type": "refresh_token", "refresh_token": "rt-alice", "client_id": clientID, "client_secret": "s3cret"} {
		if f.tokenForm.Get(key) != want {
			t.Errorf("token request %s = %q, want %q", key, f.tokenForm.Get(key), want)
		}
	}
	// Microsoft may answer without a new refresh token: the old one stays.
	f.nextRefresh = ""
	if got, err := f.provider().Refresh(context.Background(), "rt-alice"); err != nil || got.RefreshToken != "rt-alice" {
		t.Fatalf("Refresh with no new token = %+v, %v; want rt-alice", got, err)
	}
}

func TestRefreshReportsARevokedAccountOnInvalidGrantOnly(t *testing.T) {
	f := newFake(t)
	f.tokenFail = true
	_, err := f.provider().Refresh(context.Background(), "rt-alice")
	if !errors.Is(err, identity.ErrRevoked) {
		t.Fatalf("invalid_grant: err = %v, want ErrRevoked", err)
	}
	if !strings.Contains(err.Error(), "AADSTS50057") || strings.Contains(err.Error(), "Trace ID") {
		t.Errorf("err = %q; want Microsoft's error code and nothing else of its text", err)
	}
	// A wrong client secret or an outage must never look like a leaver.
	f.tokenErr = "invalid_client"
	if _, err := f.provider().Refresh(context.Background(), "rt-alice"); err == nil || errors.Is(err, identity.ErrRevoked) {
		t.Errorf("invalid_client: err = %v, want a failure that is not ErrRevoked", err)
	}
	f.down.Store(true)
	if _, err := f.provider().Refresh(context.Background(), "rt-alice"); err == nil || errors.Is(err, identity.ErrRevoked) {
		t.Errorf("outage: err = %v, want a failure that is not ErrRevoked", err)
	}
}

func TestExchangeReadsTheSecurityGroupsFromGraph(t *testing.T) {
	f := newFake(t)
	f.groups = `{"value":["aaaaaaaa-0000-0000-0000-000000000001","aaaaaaaa-0000-0000-0000-000000000002","","aaaaaaaa-0000-0000-0000-000000000001"]}`
	got, err := f.provider().Exchange(context.Background(), "the-code", secret)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	want := []identity.ExternalGroup{{ID: "aaaaaaaa-0000-0000-0000-000000000001"}, {ID: "aaaaaaaa-0000-0000-0000-000000000002"}}
	if !reflect.DeepEqual(got.Groups, want) {
		t.Errorf("groups = %+v, want %+v", got.Groups, want)
	}
	if f.graphAuth != "Bearer at" || !strings.Contains(f.graphBody, `"securityEnabledOnly":true`) {
		t.Errorf("Graph was asked with %q and %s", f.graphAuth, f.graphBody)
	}
}

func TestExchangeFailsWhenGroupsCannotBeRead(t *testing.T) {
	f := newFake(t)
	f.graphStatus = http.StatusForbidden
	if _, err := f.provider().Exchange(context.Background(), "the-code", secret); err == nil {
		t.Fatal("a sign-in without its groups was accepted")
	}
}

func TestRefreshReturnsTheGroupsAndKeepsTheTokenWhenTheyCannotBeRead(t *testing.T) {
	f := newFake(t)
	f.nextRefresh = "rt-alice-2"
	f.groups = `{"value":["aaaaaaaa-0000-0000-0000-000000000009"]}`
	got, err := f.provider().Refresh(context.Background(), "rt-alice")
	if err != nil || len(got.Groups) != 1 || got.Groups[0].ID != "aaaaaaaa-0000-0000-0000-000000000009" {
		t.Fatalf("Refresh = %+v, %v; want one group", got, err)
	}
	if f.graphAuth != "Bearer at2" {
		t.Errorf("Graph was asked with %q, want the refreshed access token", f.graphAuth)
	}
	f.graphStatus = http.StatusServiceUnavailable
	got, err = f.provider().Refresh(context.Background(), "rt-alice")
	if err == nil || errors.Is(err, identity.ErrRevoked) || got.RefreshToken != "rt-alice-2" {
		t.Fatalf("Refresh = %+v, %v; want the new token beside a failure that is not ErrRevoked", got, err)
	}
}

const (
	meResearch  = `{"@odata.context":"x","department":"Research","jobTitle":"Developer","employeeOrgData":{"division":"Markets","costCenter":"CC-100"}}`
	managerMaya = `{"@odata.type":"#microsoft.graph.user","id":"oid-maya"}`
)

func TestExchangeReadsTheDirectoryAttributesFromGraph(t *testing.T) {
	f := newFake(t)
	f.me, f.manager = meResearch, managerMaya
	got, err := f.provider().Exchange(context.Background(), "the-code", secret)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	want := identity.Directory{Department: "Research", JobTitle: "Developer", CostCentre: "CC-100", ManagerSubject: "oid-maya"}
	if got.Directory == nil || *got.Directory != want {
		t.Errorf("directory = %+v, want %+v", got.Directory, want)
	}
	// Graph leaves these three out unless they are asked for by name.
	if f.meQuery != "$select=department,jobTitle,employeeOrgData,userType,userPrincipalName,mail" || f.meAuth != "Bearer at" {
		t.Errorf("Graph was asked %q with %q", f.meQuery, f.meAuth)
	}
}

func TestExchangeAcceptsAPersonTheDirectorySaysLittleAbout(t *testing.T) {
	for name, status := range map[string]int{
		"no manager assigned":                 0, // the fake answers 404
		"the tenant keeps the manager secret": http.StatusForbidden,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.me, f.managerStatus = `{"department":null,"jobTitle":"Analyst","employeeOrgData":null}`, status
			got, err := f.provider().Exchange(context.Background(), "the-code", secret)
			if err != nil {
				t.Fatalf("Exchange: %v", err)
			}
			if got.Directory == nil || *got.Directory != (identity.Directory{JobTitle: "Analyst"}) {
				t.Errorf("directory = %+v, want only the job title", got.Directory)
			}
		})
	}
}

func TestExchangeFailsWhenTheDirectoryCannotBeRead(t *testing.T) {
	for name, breakIt := range map[string]func(*fakeEntra){
		"profile": func(f *fakeEntra) { f.meStatus = http.StatusServiceUnavailable },
		"manager": func(f *fakeEntra) { f.managerStatus = http.StatusServiceUnavailable },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			breakIt(f)
			if _, err := f.provider().Exchange(context.Background(), "the-code", secret); err == nil {
				t.Fatal("a sign-in without its directory attributes was accepted")
			}
		})
	}
}

func TestRefreshReturnsTheDirectoryAndKeepsTheTokenWhenItCannotBeRead(t *testing.T) {
	f := newFake(t)
	f.nextRefresh, f.me, f.manager = "rt-alice-2", meResearch, managerMaya
	got, err := f.provider().Refresh(context.Background(), "rt-alice")
	if err != nil || got.Directory == nil || got.Directory.CostCentre != "CC-100" || got.Directory.ManagerSubject != "oid-maya" {
		t.Fatalf("Refresh = %+v (%+v), %v; want the directory attributes", got, got.Directory, err)
	}
	if f.meAuth != "Bearer at2" {
		t.Errorf("Graph was asked with %q, want the refreshed access token", f.meAuth)
	}
	f.meStatus = http.StatusServiceUnavailable
	got, err = f.provider().Refresh(context.Background(), "rt-alice")
	if err == nil || errors.Is(err, identity.ErrRevoked) || got.RefreshToken != "rt-alice-2" {
		t.Fatalf("Refresh = %+v, %v; want the new token beside a failure that is not ErrRevoked", got, err)
	}
}

func TestFreshAuthURLAsksMicrosoftForCredentialsAgain(t *testing.T) {
	f := newFake(t)
	plain, err := url.Parse(f.provider().AuthURL("the-state", secret))
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := url.Parse(f.provider().FreshAuthURL("the-state", secret))
	if err != nil {
		t.Fatal(err)
	}
	if got := plain.Query().Get("prompt"); got != "" {
		t.Errorf("an ordinary sign-in has prompt=%q, want single sign-on left alone", got)
	}
	want := plain.Query()
	want.Set("prompt", "login")
	if !reflect.DeepEqual(fresh.Query(), want) || fresh.Path != plain.Path {
		t.Errorf("fresh = %s\nwant the ordinary address plus prompt=login", fresh)
	}
}

func TestExchangeReadsWhenThePersonAuthenticated(t *testing.T) {
	f := newFake(t)
	at := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
	f.claims["auth_time"] = at.Unix()
	got, err := f.provider().Exchange(context.Background(), "the-code", secret)
	if err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if !got.AuthenticatedAt.Equal(at) {
		t.Errorf("AuthenticatedAt = %v, want %v", got.AuthenticatedAt, at)
	}
}

func TestAuthURLAsksForAzureDevOpsOnlyWhenItIsOn(t *testing.T) {
	f := newFake(t)
	scope := func(p *Provider) string {
		u, err := url.Parse(p.AuthURL("state", "secret"))
		if err != nil {
			t.Fatal(err)
		}
		return u.Query().Get("scope")
	}
	if got := scope(f.provider()); strings.Contains(got, AzureDevOpsScope) {
		t.Errorf("scope without Azure DevOps = %q", got)
	}
	p := f.providerWith(true)
	// Graph's scope stays first, so the code is redeemed for Graph.
	if got := scope(p); got != "openid profile email offline_access User.Read User.ReadBasic.All "+AzureDevOpsScope {
		t.Errorf("scope with Azure DevOps = %q", got)
	}
}

func TestRefreshAlsoGetsAnAzureDevOpsTokenWhenItIsOn(t *testing.T) {
	f := newFake(t)
	f.nextRefresh = "rt-alice-2"
	if got, err := f.provider().Refresh(context.Background(), "rt-alice"); err != nil || got.AccessToken != "" || f.adoForm != nil {
		t.Fatalf("Refresh with Azure DevOps off = %+v, %v (asked: %v); want no access token", got, err, f.adoForm)
	}
	p := f.providerWith(true)
	got, err := p.Refresh(context.Background(), "rt-alice")
	if err != nil || got.AccessToken != "ado-at" || got.RefreshToken != "rt-ado" || time.Until(got.AccessExpiry) < 50*time.Minute {
		t.Fatalf("Refresh = %+v, %v; want the Azure DevOps token and the newest refresh token", got, err)
	}
	// It is asked for with the refresh token the Graph refresh returned.
	for key, want := range map[string]string{"grant_type": "refresh_token", "refresh_token": "rt-alice-2", "scope": AzureDevOpsScope + " offline_access", "client_id": clientID, "client_secret": "s3cret"} {
		if f.adoForm.Get(key) != want {
			t.Errorf("Azure DevOps request %s = %q, want %q", key, f.adoForm.Get(key), want)
		}
	}
	// A refused Azure DevOps token (no consent yet) leaves sign-in alone.
	f.adoFail = true
	if got, err := p.Refresh(context.Background(), "rt-alice"); err != nil || got.AccessToken != "" || got.RefreshToken != "rt-alice-2" {
		t.Fatalf("Refresh with Azure DevOps refused = %+v, %v; want the Graph refresh token and no access token", got, err)
	}
}

func TestReadyFetchesTheSigningKeys(t *testing.T) {
	f := newFake(t)
	p := f.provider()
	if err := p.Ready(t.Context()); err != nil {
		t.Fatalf("Ready = %v", err)
	}
	f.down.Store(true)
	if err := p.Ready(t.Context()); err == nil {
		t.Error("Ready with Microsoft down = nil")
	}
}

func TestResourceTokenRedeemsTheRefreshTokenForTheSourcesScope(t *testing.T) {
	f := newFake(t)
	got, err := f.provider().ResourceToken(context.Background(), "rt-alice", "https://database.windows.net/.default")
	if err != nil || got.AccessToken != "res-at" || got.RefreshToken != "rt-res" || time.Until(got.AccessExpiry) < 50*time.Minute {
		t.Fatalf("ResourceToken = %+v, %v; want the resource's token and the newest refresh token", got, err)
	}
	for key, want := range map[string]string{"grant_type": "refresh_token", "refresh_token": "rt-alice", "scope": "https://database.windows.net/.default offline_access", "client_id": clientID, "client_secret": "s3cret"} {
		if f.resForm.Get(key) != want {
			t.Errorf("resource request %s = %q, want %q", key, f.resForm.Get(key), want)
		}
	}
	// No consent: an error that keeps only Microsoft's error number.
	f.resFail = true
	if _, err := f.provider().ResourceToken(context.Background(), "rt-alice", "https://database.windows.net/.default"); err == nil || !strings.Contains(err.Error(), "AADSTS65001") || strings.Contains(err.Error(), "consented") {
		t.Fatalf("ResourceToken without consent = %v; want an error naming AADSTS65001 only", err)
	}
}

// Spec §4.2: an invited email resolves to one member account, by UPN, mail
// or proxy address; guests and shared addresses resolve to nobody, and a
// tenant that refuses the proxy filter is asked again without it.
func TestFindUserResolvesOneMemberAccountByEmail(t *testing.T) {
	f := newFake(t)
	p := New(Config{Authority: f.URL, TenantID: tenant, ClientID: clientID, GraphURL: f.URL + "/graph"})
	var asked []string
	answer := `{"value":[{"id":"oid-jane","displayName":"Jane Doe","department":"Risk","userType":"Member"}]}`
	f.users = func(filter string) (int, string) {
		asked = append(asked, filter)
		return http.StatusOK, answer
	}
	u, ok, err := p.FindUser(t.Context(), "at", "o'neil@firm.example")
	if err != nil || !ok || u != (DirectoryUser{ObjectID: "oid-jane", Name: "Jane Doe", Department: "Risk"}) {
		t.Fatalf("found %+v %v %v", u, ok, err)
	}
	if want := "userPrincipalName eq 'o''neil@firm.example' or mail eq 'o''neil@firm.example' or proxyAddresses/any(x:x eq 'smtp:o''neil@firm.example')"; asked[0] != want {
		t.Errorf("filter %q", asked[0])
	}
	for name, body := range map[string]string{
		"guest":  `{"value":[{"id":"g","displayName":"G","userType":"Guest"}]}`,
		"shared": `{"value":[{"id":"a","userType":"Member"},{"id":"b","userType":"Member"}]}`,
		"nobody": `{"value":[]}`,
	} {
		answer = body
		if _, ok, err := p.FindUser(t.Context(), "at", "x@firm.example"); ok || err != nil {
			t.Errorf("%s found: %v %v", name, ok, err)
		}
	}
	asked, answer = nil, `{"value":[{"id":"oid-jane","displayName":"Jane Doe","userType":"Member"}]}`
	f.users = func(filter string) (int, string) {
		asked = append(asked, filter)
		if strings.Contains(filter, "proxyAddresses") {
			return http.StatusForbidden, `{"error":{"code":"Authorization_RequestDenied"}}`
		}
		return http.StatusOK, answer
	}
	if _, ok, err := p.FindUser(t.Context(), "at", "jane@firm.example"); !ok || err != nil || len(asked) != 2 {
		t.Errorf("without proxy addresses: %v %v, asked %q", ok, err, asked)
	}
	f.users = func(string) (int, string) { return http.StatusInternalServerError, "" }
	if _, _, err := p.FindUser(t.Context(), "at", "jane@firm.example"); err == nil {
		t.Error("a failing directory found nothing without an error")
	}
}
