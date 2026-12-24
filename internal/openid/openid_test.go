package openid

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

const (
	clientID = "iglu-client"
	secret   = "login-secret-from-the-cookie-0123456789abcdefghi" //nolint:gosec // G101: a made-up value for tests
)

// fakeIdP is a stand-in for an OpenID Connect provider, signing whatever
// claims the test asks for.
type fakeIdP struct {
	*httptest.Server
	doc         map[string]any
	keys        map[string]*rsa.PrivateKey // published, by key ID
	kid         string                     // the key that signs
	claims      map[string]any             // of the ID token; nil sends none
	info        map[string]any             // the userinfo answer; nil answers 500
	form        url.Values                 // the last token request
	basic       bool                       // whether it came with an Authorization header
	extra       map[string]any             // more fields of the token answer
	tokenStatus int
	tokenBody   string
	keyReads    int
	sign        func(payload []byte) string // in place of the key's signature
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func newFake(t *testing.T) *fakeIdP {
	t.Helper()
	f := &fakeIdP{keys: map[string]*rsa.PrivateKey{"k1": newKey(t)}, kid: "k1"}
	answer := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) { answer(w, f.doc) })
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		f.keyReads++
		set := jose.JSONWebKeySet{}
		for id, key := range f.keys {
			set.Keys = append(set.Keys, jose.JSONWebKey{Key: &key.PublicKey, KeyID: id, Algorithm: "RS256", Use: "sig"})
		}
		answer(w, set)
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, r *http.Request) {
		if f.info == nil || r.Header.Get("Authorization") != "Bearer at" {
			http.Error(w, "provider's own words", http.StatusInternalServerError)
			return
		}
		answer(w, f.info)
	})
	mux.HandleFunc("GET /moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example/keys", http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.form = r.PostForm
		_, _, f.basic = r.BasicAuth()
		if f.tokenStatus != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(f.tokenStatus)
			_, _ = w.Write([]byte(f.tokenBody))
			return
		}
		out := map[string]any{"access_token": "at", "refresh_token": "rt", "token_type": "Bearer", "expires_in": 3600}
		if f.claims != nil {
			out["id_token"] = f.token(t)
		}
		for k, v := range f.extra {
			out[k] = v
		}
		answer(w, out)
	})
	f.Server = httptest.NewTLSServer(mux)
	t.Cleanup(f.Close)
	f.doc = map[string]any{
		"issuer": f.URL, "authorization_endpoint": f.URL + "/authorize", "token_endpoint": f.URL + "/token",
		"jwks_uri": f.URL + "/keys", "userinfo_endpoint": f.URL + "/userinfo",
		"id_token_signing_alg_values_supported": []string{"RS256", "HS256", "none"},
	}
	f.claims = map[string]any{
		"iss": f.URL, "aud": clientID, "exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(), "sub": "00u1alice",
		"nonce": nonce(secret), "name": "Alice Adams", "preferred_username": "alice@firm.example",
		"email": "alice.adams@firm.example", "email_verified": true, "groups": []string{"Developers", "developers"},
	}
	return f
}

func (f *fakeIdP) token(t *testing.T) string {
	payload, _ := json.Marshal(f.claims)
	if f.sign != nil {
		return f.sign(payload)
	}
	return signed(t, jose.RS256, f.keys[f.kid], f.kid, payload)
}

func signed(t *testing.T, alg jose.SignatureAlgorithm, key any, kid string, payload []byte) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: alg, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", kid))
	if err != nil {
		t.Fatal(err)
	}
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

func (f *fakeIdP) provider(change ...func(*Settings)) *Provider {
	s := Settings{Issuer: f.URL, ClientID: clientID, Scopes: []string{"openid", "profile", "email", "offline_access"},
		LoginClaim: "preferred_username", GroupsClaim: "groups"}
	for _, c := range change {
		c(&s)
	}
	p := New(func() Settings { return s }, "s3cret", "https://iglu.firm.example/auth/callback/oidc")
	p.client.Transport = limited{f.Client().Transport}
	return p
}

// refusedWith fails the test unless err is the Problem with this code.
func refusedWith(t *testing.T, err error, code string) {
	t.Helper()
	if p, ok := errors.AsType[*Problem](err); !ok || p.Code != code {
		t.Errorf("err = %v, want the problem %q", err, code)
	}
	if err != nil && strings.Contains(err.Error(), "own words") {
		t.Errorf("the error repeats what the provider wrote: %v", err)
	}
}

func ids(groups []identity.ExternalGroup) string {
	var out []string
	for _, g := range groups {
		out = append(out, g.ID)
	}
	return strings.Join(out, ",")
}

func TestAuthURLCarriesStatePKCEAndNonceButNotTheSecret(t *testing.T) {
	f := newFake(t)
	raw := f.provider().AuthURL("the-state", secret)
	u, err := url.Parse(raw)
	if err != nil || !strings.HasPrefix(raw, f.URL+"/authorize?") {
		t.Fatalf("address = %s (%v)", raw, err)
	}
	challenge := sha256.Sum256([]byte(secret))
	q := u.Query()
	for key, want := range map[string]string{
		"response_type": "code", "client_id": clientID, "state": "the-state", "scope": "openid profile email offline_access",
		"redirect_uri":   "https://iglu.firm.example/auth/callback/oidc",
		"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256", "nonce": nonce(secret),
		"prompt": "", "max_age": "",
	} {
		if q.Get(key) != want {
			t.Errorf("%s = %q, want %q", key, q.Get(key), want)
		}
	}
	if strings.Contains(raw, secret) {
		t.Error("the login secret is in the address")
	}
	fresh, _ := url.Parse(f.provider().FreshAuthURL("the-state", secret))
	if q := fresh.Query(); q.Get("prompt") != "login" || q.Get("max_age") != "0" {
		t.Errorf("a fresh sign-in asks for prompt %q, max_age %q", q.Get("prompt"), q.Get("max_age"))
	}
}

func TestExchangeReturnsWhoSignedIn(t *testing.T) {
	f := newFake(t)
	signedInAt := time.Now().Add(-time.Minute).Truncate(time.Second)
	f.claims["auth_time"] = signedInAt.Unix()
	f.claims["dept"] = "Research"
	f.extra = map[string]any{"refresh_expires_in": 7776000}
	p, err := f.provider(func(s *Settings) { s.DepartmentClaim = "dept" }).Exchange(context.Background(), "the-code", secret)
	if err != nil {
		t.Fatal(err)
	}
	if p.Provider != identity.OIDC || p.Subject != f.URL+" 00u1alice" || p.Login != "alice@firm.example" || p.DisplayName != "Alice Adams" ||
		p.Email != "alice.adams@firm.example" || p.RefreshToken != "rt" || !p.AuthenticatedAt.Equal(signedInAt) || p.RefreshLasts != 90*24*time.Hour {
		t.Errorf("profile = %+v", p)
	}
	// Groups match exactly, so two spellings are two groups (§35.3).
	if ids(p.Groups) != "Developers,developers" || p.GroupsCut {
		t.Errorf("groups = %v, cut %v", p.Groups, p.GroupsCut)
	}
	if p.Directory == nil || p.Directory.Department != "Research" {
		t.Errorf("directory = %+v", p.Directory)
	}
	if f.form.Get("code") != "the-code" || f.form.Get("code_verifier") != secret || !f.basic || f.form.Get("client_secret") != "" {
		t.Errorf("token request = %v, basic %v", f.form, f.basic)
	}
}

func TestExchangeRefusesATokenThatDoesNotCheckOut(t *testing.T) {
	stranger := newKey(t)
	for name, c := range map[string]struct {
		set  func(f *fakeIdP)
		code string
	}{
		"another nonce":            {func(f *fakeIdP) { f.claims["nonce"] = nonce("another") }, "nonce"},
		"no nonce":                 {func(f *fakeIdP) { delete(f.claims, "nonce") }, "nonce"},
		"another issuer":           {func(f *fakeIdP) { f.claims["iss"] = "https://elsewhere.example" }, "issuer"},
		"the issuer with a slash":  {func(f *fakeIdP) { f.claims["iss"] = f.URL + "/" }, "issuer"},
		"another audience":         {func(f *fakeIdP) { f.claims["aud"] = "someone-else" }, "audience"},
		"issued to another client": {func(f *fakeIdP) { f.claims["aud"], f.claims["azp"] = []string{clientID, "other"}, "other" }, "audience"},
		"expired":                  {func(f *fakeIdP) { f.claims["exp"] = time.Now().Add(-time.Hour).Unix() }, "expired"},
		"another key": {func(f *fakeIdP) {
			f.sign = func(p []byte) string { return signed(t, jose.RS256, stranger, "k1", p) }
		}, "signature"},
		"signed with the client secret": {func(f *fakeIdP) {
			f.sign = func(p []byte) string {
				return signed(t, jose.HS256, []byte("s3cret-long-enough-for-an-hs256-signature"), "k1", p)
			}
		}, "signature"},
		"not signed": {func(f *fakeIdP) {
			f.sign = func(p []byte) string {
				return base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`)) + "." + base64.RawURLEncoding.EncodeToString(p) + "."
			}
		}, "signature"},
		"no ID token":   {func(f *fakeIdP) { f.claims = nil }, "id_token"},
		"no sub":        {func(f *fakeIdP) { delete(f.claims, "sub") }, "id_token"},
		"no login name": {func(f *fakeIdP) { f.claims["preferred_username"] = " " }, "login_claim"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			c.set(f)
			_, err := f.provider().Exchange(context.Background(), "the-code", secret)
			refusedWith(t, err, c.code)
		})
	}
}

func TestAnUnknownKeyIsLookedUpOnce(t *testing.T) {
	f := newFake(t)
	p := f.provider()
	if _, err := p.Exchange(context.Background(), "c", secret); err != nil {
		t.Fatal(err)
	}
	f.keys["k2"], f.kid = newKey(t), "k2"
	if _, err := p.Exchange(context.Background(), "c", secret); err != nil {
		t.Errorf("after the provider changed its key: %v", err)
	}
	if f.keyReads != 2 {
		t.Errorf("the keys were read %d times, want 2", f.keyReads)
	}
}

func TestOnlyAVerifiedEmailIsUsed(t *testing.T) {
	f := newFake(t)
	f.claims["email_verified"] = false
	if p, err := f.provider().Exchange(context.Background(), "c", secret); err != nil || p.Email != "" {
		t.Errorf("email = %q (%v), want none", p.Email, err)
	}
	// A verified mark counts only for the address it came with.
	delete(f.claims, "email_verified")
	delete(f.claims, "name")
	f.info = map[string]any{"sub": "00u1alice", "name": "Alice", "email": "other@firm.example", "email_verified": true}
	if p, err := f.provider().Exchange(context.Background(), "c", secret); err != nil || p.Email != "" || p.DisplayName != "Alice" {
		t.Errorf("profile = %+v (%v), want no email", p, err)
	}
}

func TestWhatTheIDTokenLeavesOutComesFromUserinfo(t *testing.T) {
	f := newFake(t)
	for _, c := range []string{"groups", "name", "email", "email_verified", "preferred_username"} {
		delete(f.claims, c)
	}
	f.info = map[string]any{"sub": "00u1alice", "name": "Alice Adams", "preferred_username": "alice@firm.example",
		"email": "alice.adams@firm.example", "email_verified": true, "groups": "Developers"}
	p, err := f.provider().Exchange(context.Background(), "c", secret)
	if err != nil || p.Login != "alice@firm.example" || p.Email != "alice.adams@firm.example" || ids(p.Groups) != "Developers" {
		t.Errorf("profile = %+v (%v)", p, err)
	}
	f.info["sub"] = "00u2bob"
	_, err = f.provider().Exchange(context.Background(), "c", secret)
	refusedWith(t, err, "userinfo")
	f.info = nil
	_, err = f.provider().Exchange(context.Background(), "c", secret)
	refusedWith(t, err, "userinfo")
}

func TestAListOfGroupsThatLooksCutShortIsTold(t *testing.T) {
	f := newFake(t)
	many := make([]string, 100)
	for i := range many {
		many[i] = strings.Repeat("g", i+1)
	}
	f.claims["groups"] = many
	if p, err := f.provider().Exchange(context.Background(), "c", secret); err != nil || !p.GroupsCut || len(p.Groups) != 100 {
		t.Errorf("100 groups: %d, cut %v (%v)", len(p.Groups), p.GroupsCut, err)
	}
	delete(f.claims, "groups")
	f.claims["_claim_names"], f.claims["_claim_sources"] = map[string]any{"groups": "src1"}, map[string]any{"src1": map[string]any{"endpoint": "https://sso.example/groups"}}
	f.info = map[string]any{"sub": "00u1alice"}
	if p, err := f.provider().Exchange(context.Background(), "c", secret); err != nil || !p.GroupsCut {
		t.Errorf("a distributed claim: cut %v (%v)", p.GroupsCut, err)
	}
}

func TestRefreshKeepsGroupsTheProviderDoesNotMention(t *testing.T) {
	f := newFake(t)
	delete(f.claims, "nonce")
	now, err := f.provider().Refresh(context.Background(), "old-token")
	if err != nil || now.RefreshToken != "rt" || now.GroupsUnknown || ids(now.Groups) != "Developers,developers" || now.Subject != f.URL+" 00u1alice" {
		t.Fatalf("refreshed = %+v (%v)", now, err)
	}
	if f.form.Get("grant_type") != "refresh_token" || f.form.Get("refresh_token") != "old-token" {
		t.Errorf("token request = %v", f.form)
	}
	delete(f.claims, "groups")
	f.info = map[string]any{"sub": "00u1alice"}
	if now, err = f.provider().Refresh(context.Background(), "t"); err != nil || !now.GroupsUnknown {
		t.Errorf("without a groups claim: %+v (%v), want the groups unknown", now, err)
	}
	// Set to take no groups from the token, there are none.
	if now, err = f.provider(func(s *Settings) { s.GroupsClaim = "" }).Refresh(context.Background(), "t"); err != nil || now.GroupsUnknown || now.Groups != nil {
		t.Errorf("with no groups claim set: %+v (%v)", now, err)
	}
	// Some providers send no ID token here.
	f.claims, f.info = nil, map[string]any{"sub": "00u1alice", "name": "A", "preferred_username": "a", "groups": []string{"Analysts"}}
	if now, err = f.provider().Refresh(context.Background(), "t"); err != nil || ids(now.Groups) != "Analysts" || now.Subject != f.URL+" 00u1alice" {
		t.Errorf("from userinfo alone: %+v (%v)", now, err)
	}
}

func TestOnlyInvalidGrantRevokesAnAccount(t *testing.T) {
	f := newFake(t)
	for _, c := range []struct {
		status  int
		body    string
		revoked bool
	}{
		{http.StatusBadRequest, `{"error":"invalid_grant","error_description":"provider's own words"}`, true},
		{http.StatusUnauthorized, `{"error":"invalid_client","error_description":"provider's own words"}`, false},
		{http.StatusBadRequest, `{"error":"own words"}`, false},
		{http.StatusServiceUnavailable, `down, in its own words`, false},
	} {
		f.tokenStatus, f.tokenBody = c.status, c.body
		_, err := f.provider().Refresh(context.Background(), "t")
		if err == nil || errors.Is(err, identity.ErrRevoked) != c.revoked || strings.Contains(err.Error(), "own words") {
			t.Errorf("%d %s: err = %v, want revoked %v", c.status, c.body, err, c.revoked)
		}
	}
	p := f.provider()
	f.Close()
	if _, err := p.Refresh(context.Background(), "t"); err == nil || errors.Is(err, identity.ErrRevoked) {
		t.Errorf("with the provider down: err = %v, want an error that revokes nothing", err)
	}
}

func TestDiscoveryIsCheckedBeforeItIsUsed(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(f *fakeIdP, s *Settings)
		code string
	}{
		"plain http":          {func(_ *fakeIdP, s *Settings) { s.Issuer = "http://sso.firm.example" }, "issuer"},
		"another name":        {func(f *fakeIdP, _ *Settings) { f.doc["issuer"] = f.URL + "/" }, "issuer"},
		"a token address":     {func(f *fakeIdP, _ *Settings) { f.doc["token_endpoint"] = "http://sso.firm.example/token" }, "discovery"},
		"no keys address":     {func(f *fakeIdP, _ *Settings) { delete(f.doc, "jwks_uri") }, "discovery"},
		"a userinfo address":  {func(f *fakeIdP, _ *Settings) { f.doc["userinfo_endpoint"] = "ftp://x" }, "discovery"},
		"an answer too large": {func(f *fakeIdP, _ *Settings) { f.doc["x"] = strings.Repeat("x", answerMax) }, "discovery"},
		"no document":         {func(f *fakeIdP, s *Settings) { s.Issuer = f.URL + "/none" }, "discovery"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			p := f.provider(func(s *Settings) { c.set(f, s) })
			refusedWith(t, p.Ready(context.Background()), c.code)
			if got := p.AuthURL("state", secret); got != TryAgain {
				t.Errorf("the browser is sent to %s, want %s", got, TryAgain)
			}
		})
	}
}

func TestAProviderThatIsDownIsNotAskedForEachSignIn(t *testing.T) {
	f := newFake(t)
	p := f.provider()
	gone, leave := context.WithCancel(context.Background())
	leave()
	if _, err := p.discover(gone, p.settings().Issuer); err != nil {
		t.Errorf("for a browser that left: %v", err)
	}
	p = f.provider()
	right := f.doc["issuer"]
	f.doc["issuer"] = "https://another.example"
	refusedWith(t, p.Ready(context.Background()), "issuer")
	f.doc["issuer"] = right
	refusedWith(t, p.Ready(context.Background()), "issuer") // the answer from before
	p.failed.at = p.failed.at.Add(-discoveryRests)
	if err := p.Ready(context.Background()); err != nil {
		t.Errorf("once it is back: %v", err)
	}
	p.found.at = p.found.at.Add(-discoveryLasts)
	f.Close()
	if got := p.AuthURL("state", secret); got == TryAgain {
		t.Error("the addresses that Iglu knew are not used while the document cannot be read")
	}
}

func TestReadyNeedsTheSigningKeysWithoutLeavingTheHost(t *testing.T) {
	f := newFake(t)
	if err := f.provider().Ready(context.Background()); err != nil {
		t.Errorf("a working provider: %v", err)
	}
	f.doc["jwks_uri"] = f.URL + "/moved"
	refusedWith(t, f.provider().Ready(context.Background()), "keys")
	f.doc["jwks_uri"], f.keys = f.URL+"/keys", nil
	refusedWith(t, f.provider().Ready(context.Background()), "keys")
	if err := f.provider(func(s *Settings) { s.ClientID = "" }).Ready(context.Background()); err != nil {
		t.Errorf("a provider that is not set up: %v", err)
	}
}

func TestAProviderThatOnlyTakesTheSecretInTheFormGetsItThere(t *testing.T) {
	f := newFake(t)
	f.doc["token_endpoint_auth_methods_supported"] = []string{"client_secret_post"}
	if _, err := f.provider().Exchange(context.Background(), "c", secret); err != nil || f.basic || f.form.Get("client_secret") != "s3cret" {
		t.Errorf("token request = %v, basic %v (%v)", f.form, f.basic, err)
	}
}

func TestTheHashFollowsTheSettings(t *testing.T) {
	a := Settings{Issuer: "https://a.example", ClientID: "x"}
	b := a
	if a.Hash() != b.Hash() {
		t.Error("the same settings have two hashes")
	}
	if b.GroupsClaim = "groups"; a.Hash() == b.Hash() {
		t.Error("another groups claim has the same hash")
	}
}
