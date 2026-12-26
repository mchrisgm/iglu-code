//go:build idp

// Package idptest tries Iglu against a real identity provider and a real
// secrets store: authentik and OpenBao in containers (extension spec §41.2).
// `make test-idp` starts them and runs it.
package idptest

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// The addresses and the password of deploy/test-idp/compose.yml.
const (
	authentikPlain = "http://127.0.0.1:9000"
	authentikAt    = "127.0.0.1:9444"
	baoPlain       = "http://127.0.0.1:8200"
	throwaway      = "iglu-test-only"

	igluPlain = "http://127.0.0.1:8787"
	// Where authentik's container finds Iglu on this machine.
	igluFromContainer = "http://host.docker.internal:8787"
)

// overTLS serves to at listen over https, as the firm's reverse proxy does.
func overTLS(t *testing.T, listen, to string) *httptest.Server {
	t.Helper()
	target, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.SetXForwarded()
		r.Out.Host = r.In.Host
	}})
	_ = s.Listener.Close()
	if s.Listener, err = net.Listen("tcp", listen); err != nil {
		t.Fatal(err)
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

// authoritiesFile holds the certificate of a server made by overTLS, for Iglu to trust.
func authoritiesFile(t *testing.T, s *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// call sends body as JSON, decodes the answer into out, and fails the test
// unless the answer is a success.
func call(t *testing.T, client *http.Client, method, address string, header http.Header, body, out any) {
	t.Helper()
	status, answer := try(t, client, method, address, header, body)
	if status >= 300 {
		t.Fatalf("%s %s = %d %.600s", method, address, status, answer)
	}
	if out != nil {
		if err := json.Unmarshal(answer, out); err != nil {
			t.Fatalf("%s %s: %v in %.300s", method, address, err, answer)
		}
	}
}

func try(t *testing.T, client *http.Client, method, address string, header http.Header, body any) (int, []byte) {
	t.Helper()
	var sent io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		sent = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, address, sent)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, answer
}

// eventually waits for ok, and says how long it took.
func eventually(t *testing.T, what string, within time.Duration, ok func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !ok() {
		if time.Since(start) > within {
			t.Fatalf("%s: not after %s", what, within)
		}
		time.Sleep(200 * time.Millisecond)
	}
	return time.Since(start)
}

type object = map[string]any

var authentikAdmin = http.Header{"Authorization": {"Bearer " + throwaway}}

// authentik is the provider, set up as docs/admin/sign-in-authentik.md says.
type authentik struct {
	t      *testing.T
	app    string // the application's ID
	people map[string]int
	groups map[string]string
}

func (a *authentik) call(method, path string, body, out any) {
	a.t.Helper()
	call(a.t, http.DefaultClient, method, authentikPlain+"/api/v3/"+path, authentikAdmin, body, out)
}

// find is the ID of the one object in a list. authentik makes its own flows and
// mappings after it says that it is ready, so find waits for them.
func (a *authentik) find(path string) string {
	a.t.Helper()
	var list struct{ Results []struct{ Pk string } }
	eventually(a.t, "authentik has made "+path, 3*time.Minute, func() bool {
		status, answer := try(a.t, http.DefaultClient, http.MethodGet, authentikPlain+"/api/v3/"+path, authentikAdmin, nil)
		return status == http.StatusOK && json.Unmarshal(answer, &list) == nil && len(list.Results) == 1
	})
	return list.Results[0].Pk
}

func newAuthentik(t *testing.T, callback string) *authentik {
	a := &authentik{t: t, people: map[string]int{}, groups: map[string]string{}}
	a.find("flows/instances/?slug=default-authentication-flow")
	for _, group := range []string{"iglu-users", "iglu-admins", "Developers"} {
		var made struct{ Pk string }
		a.call(http.MethodPost, "core/groups/", object{"name": group}, &made)
		a.groups[group] = made.Pk
	}
	for name, groups := range map[string][]string{"ada": {"iglu-users", "iglu-admins", "Developers"}, "ben": {"iglu-users", "Developers"}, "cleo": {"iglu-users"}} {
		ids := make([]string, len(groups))
		for i, g := range groups {
			ids[i] = a.groups[g]
		}
		var made struct{ Pk int }
		a.call(http.MethodPost, "core/users/", object{"username": name, "name": strings.ToUpper(name[:1]) + name[1:] + " Example", "email": name + "@firm.example", "is_active": true, "groups": ids}, &made)
		a.call(http.MethodPost, fmt.Sprintf("core/users/%d/set_password/", made.Pk), object{"password": throwaway}, nil)
		a.people[name] = made.Pk
	}
	var scopes []string
	for _, scope := range []string{"openid", "profile", "email", "offline_access"} {
		scopes = append(scopes, a.find("propertymappings/provider/scope/?managed=goauthentik.io/providers/oauth2/scope-"+scope))
	}
	var provider struct{ Pk int }
	a.call(http.MethodPost, "providers/oauth2/", object{
		"name": "Iglu", "client_type": "confidential", "client_id": "iglu", "client_secret": throwaway,
		"authorization_flow": a.find("flows/instances/?slug=default-provider-authorization-implicit-consent"),
		"invalidation_flow":  a.find("flows/instances/?slug=default-provider-invalidation-flow"),
		"grant_types":        []string{"authorization_code", "refresh_token"},
		"redirect_uris":      []object{{"matching_mode": "strict", "url": callback}},
		"property_mappings":  scopes, "signing_key": a.find("crypto/certificatekeypairs/?name=authentik%20Self-signed%20Certificate"),
		"refresh_token_validity": "days=90",
	}, &provider)
	var app struct{ Pk string }
	a.call(http.MethodPost, "core/applications/", object{"name": "Iglu", "slug": "iglu", "provider": provider.Pk}, &app)
	a.app = app.Pk
	a.call(http.MethodPost, "policies/bindings/", object{"target": app.Pk, "group": a.groups["iglu-users"], "order": 0}, nil)
	return a
}

func (a *authentik) leaves(name string) {
	a.t.Helper()
	a.call(http.MethodPatch, fmt.Sprintf("core/users/%d/", a.people[name]), object{"is_active": false}, nil)
}

// browser is a person's browser, which types their password when authentik
// asks for it.
type browser struct {
	*http.Client
	t     *testing.T
	iglu  string
	name  string
	typed int // how often it typed the password
}

func newBrowser(t *testing.T, proxy *httptest.Server, name string) *browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := *proxy.Client()
	client.Jar = jar
	return &browser{Client: &client, t: t, iglu: proxy.URL, name: name}
}

// visit opens an address and goes through authentik's pages until it is back
// at Iglu.
func (b *browser) visit(address string) *url.URL {
	b.t.Helper()
	for range 10 {
		req, err := http.NewRequestWithContext(b.t.Context(), http.MethodGet, address, nil)
		if err != nil {
			b.t.Fatal(err)
		}
		req.Header.Set("Accept", "text/html")
		res, err := b.Do(req)
		if err != nil {
			b.t.Fatal(err)
		}
		_ = res.Body.Close()
		at := res.Request.URL
		slug, isFlow := strings.CutPrefix(at.Path, "/if/flow/")
		if at.Host != authentikAt || !isFlow {
			if res.StatusCode >= 400 || at.Host == authentikAt {
				b.t.Fatalf("%s ended at %s with %s", b.name, at, res.Status)
			}
			return at
		}
		address = b.flow(strings.TrimSuffix(slug, "/"), at)
	}
	b.t.Fatalf("%s goes round and round at %s", b.name, address)
	return nil
}

// flow answers authentik's questions as its page does, and gives the address
// that the page goes to at the end.
func (b *browser) flow(slug string, at *url.URL) string {
	b.t.Helper()
	executor := "https://" + authentikAt + "/api/v3/flows/executor/" + slug + "/?query=" + url.QueryEscape(at.RawQuery)
	var asks struct{ Component, To string }
	raw := json.RawMessage{}
	next := func(method string, body any) {
		b.t.Helper()
		headers := http.Header{"Referer": {at.String()}}
		for _, c := range b.Jar.Cookies(at) {
			if c.Name == "authentik_csrf" {
				headers.Set("X-authentik-CSRF", c.Value)
			}
		}
		call(b.t, b.Client, method, executor, headers, body, &raw)
		if err := json.Unmarshal(raw, &asks); err != nil {
			b.t.Fatal(err)
		}
	}
	for next(http.MethodGet, nil); ; {
		switch asks.Component {
		case "ak-stage-identification":
			next(http.MethodPost, object{"component": asks.Component, "uid_field": b.name})
		case "ak-stage-password":
			b.typed++
			next(http.MethodPost, object{"component": asks.Component, "password": throwaway})
		case "xak-flow-redirect":
			to, err := at.Parse(asks.To)
			if err != nil {
				b.t.Fatal(err)
			}
			return to.String()
		default:
			b.t.Fatalf("%s: authentik asks %.500s", b.name, raw)
		}
	}
}

func (b *browser) api(method, path string, body, out any) {
	b.t.Helper()
	call(b.t, b.Client, method, b.iglu+path, http.Header{"Origin": {b.iglu}}, body, out)
}

func (b *browser) status(method, path string, body any) int {
	b.t.Helper()
	status, _ := try(b.t, b.Client, method, b.iglu+path, http.Header{"Origin": {b.iglu}}, body)
	return status
}

func (b *browser) signIn() {
	b.t.Helper()
	if at := b.visit(b.iglu + "/auth/login/oidc"); at.Query().Has("error") {
		b.t.Fatalf("%s is not signed in: %s", b.name, at)
	}
	if got := b.status(http.MethodGet, "/api/me", nil); got != http.StatusOK {
		b.t.Fatalf("%s signed in, and /api/me = %d", b.name, got)
	}
}

func (b *browser) signedOut() bool {
	return b.status(http.MethodGet, "/api/me", nil) == http.StatusUnauthorized
}

// openBao gives Iglu an AppRole that can read below iglu/, and one secret.
func openBao(t *testing.T, signingKey string) (roleID, secretID string) {
	bao := func(method, path string, body, out any) {
		t.Helper()
		call(t, http.DefaultClient, method, baoPlain+"/v1/"+path, http.Header{"X-Vault-Token": {throwaway}}, body, out)
	}
	if status, body := try(t, http.DefaultClient, http.MethodPost, baoPlain+"/v1/sys/auth/approle", http.Header{"X-Vault-Token": {throwaway}}, object{"type": "approle"}); status >= 300 && !bytes.Contains(body, []byte("already in use")) {
		t.Fatalf("approle = %d %s", status, body)
	}
	bao(http.MethodPut, "sys/policies/acl/iglu", object{"policy": `path "secret/data/iglu/*" { capabilities = ["read"] }`}, nil)
	bao(http.MethodPost, "auth/approle/role/iglu", object{"token_policies": "iglu", "token_ttl": "1h", "token_max_ttl": "24h"}, nil)
	bao(http.MethodPost, "secret/data/iglu/config-signing", object{"data": object{"value": signingKey}}, nil)
	var role struct{ Data struct{ Role_id string } }
	bao(http.MethodGet, "auth/approle/role/iglu/role-id", nil, &role)
	var secret struct{ Data struct{ Secret_id string } }
	bao(http.MethodPost, "auth/approle/role/iglu/secret-id", object{}, &secret)
	return role.Data.Role_id, secret.Data.Secret_id
}

// environment is what Iglu starts with at a firm without Microsoft.
func environment(t *testing.T, database, address, authorities string) []string {
	return []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "SSL_CERT_FILE=" + authorities,
		"IGLU_DATABASE_URL=" + database, "IGLU_ENC_KEYS=k1:MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=",
		// httptest's certificate and client know this domain.
		"IGLU_BASE_URL=" + address, "IGLU_WORKSPACE_DOMAIN=example.com", "TRUSTED_PROXY_CIDRS=127.0.0.1/32", "REQUIRE_FOUR_EYES=false",
		"COMPANY_PROVIDER=oidc", "LOGIN_PROVIDERS=oidc,github", "OIDC_NAME=authentik", "OIDC_CLIENT_ID=iglu", "IGLU_OIDC_CLIENT_SECRET=" + throwaway,
		"OIDC_ISSUER=https://" + authentikAt + "/application/o/iglu/", "ROLE_MAP=admin=oidc:iglu-admins",
	}
}

// startIglu runs the built server.
func startIglu(t *testing.T, env []string) {
	server := exec.CommandContext(context.WithoutCancel(t.Context()), "../../bin/iglu-server")
	server.Env = env
	log := &bytes.Buffer{}
	server.Stdout, server.Stderr = log, log
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- server.Wait() }()
	t.Cleanup(func() {
		_ = server.Process.Signal(syscall.SIGTERM)
		if err := <-ended; err != nil {
			t.Errorf("Iglu did not stop cleanly: %v", err)
		}
		if t.Failed() {
			t.Logf("Iglu's log:\n%s", log)
		}
	})
	eventually(t, "Iglu starts", time.Minute, func() bool {
		select {
		case err := <-ended:
			ended <- err
			t.Fatalf("Iglu stopped: %v", errors.Join(err))
		default:
		}
		res, err := http.Get(igluPlain + "/healthz") //nolint:noctx // a look at a local address
		if err != nil {
			return false
		}
		_ = res.Body.Close()
		return res.StatusCode == http.StatusOK
	})
}

func TestIgluWithAuthentikAndOpenBao(t *testing.T) {
	iglu, provider, vault := overTLS(t, "127.0.0.1:0", igluPlain), overTLS(t, authentikAt, authentikPlain), overTLS(t, "127.0.0.1:0", baoPlain)
	authorities, secretIDFile := authoritiesFile(t, provider), filepath.Join(t.TempDir(), "secret-id")
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	roleID, secretID := openBao(t, base64.StdEncoding.EncodeToString(key.Seed()))
	if err := os.WriteFile(secretIDFile, []byte(secretID), 0o600); err != nil {
		t.Fatal(err)
	}
	idp := newAuthentik(t, iglu.URL+"/auth/callback/oidc")
	database := storetest.NewEmptyDatabase(t)
	startIglu(t, append(environment(t, database, iglu.URL, authorities),
		"IGLU_VAULT_ADDR="+vault.URL, "IGLU_VAULT_CA_FILE="+authorities, "IGLU_VAULT_ROLE_ID="+roleID, "IGLU_VAULT_SECRET_ID_FILE="+secretIDFile))
	pool, err := pgxpool.New(t.Context(), database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	run := func(sql string, args ...any) {
		t.Helper()
		if got, err := pool.Exec(t.Context(), sql, args...); err != nil || got.RowsAffected() == 0 {
			t.Fatalf("%s: %v, %d rows", sql, err, got.RowsAffected())
		}
	}
	step := func(name string, f func(t *testing.T)) {
		t.Helper()
		if !t.Run(name, f) {
			t.FailNow() // the next steps build on this one
		}
	}
	ada, ben, cleo := newBrowser(t, iglu, "ada"), newBrowser(t, iglu, "ben"), newBrowser(t, iglu, "cleo")
	setting := func(key string, value any) object { return object{"changes": []object{{"key": key, "value": value}}} }

	step("sign-in, with the role of a group", func(t *testing.T) {
		for _, b := range []*browser{ada, ben, cleo} {
			b.signIn()
		}
		var me struct {
			Display_name string
			Microsoft    bool
			Permissions  []string
		}
		ada.api(http.MethodGet, "/api/me", nil, &me)
		if me.Display_name != "Ada Example" || me.Microsoft || !slices.Contains(me.Permissions, "settings.manage") {
			t.Errorf("Ada is %+v", me)
		}
		if got := ben.status(http.MethodGet, "/api/admin/settings", nil); got != http.StatusForbidden {
			t.Errorf("Ben reads the settings: %d", got)
		}
	})

	step("a forced sign-in before an admin action", func(t *testing.T) {
		run(`UPDATE sessions SET authenticated_at = now() - interval '1 day' WHERE user_id = (SELECT id FROM users WHERE display_name = 'Ada Example')`)
		change := setting("configio.signing_key_ref", "config-signing")
		if got := ada.status(http.MethodPatch, "/api/admin/settings", change); got != http.StatusForbidden {
			t.Fatalf("a change long after signing in = %d", got)
		}
		typed := ada.typed
		ada.visit(ada.iglu + "/auth/login/company?fresh=true")
		if ada.typed != typed+1 {
			t.Errorf("authentik asked for the password %d times", ada.typed-typed)
		}
		ada.api(http.MethodPatch, "/api/admin/settings", change, nil)
	})

	step("a secret from OpenBao", func(t *testing.T) {
		// A bundle is signed with the key that OpenBao holds.
		status, bundle := try(t, ada.Client, http.MethodPost, iglu.URL+"/api/admin/export", http.Header{"Origin": {iglu.URL}}, object{"kinds": []string{"policies"}})
		if status != http.StatusOK {
			t.Fatalf("export = %d %.600s", status, bundle)
		}
		if m, _, signed, err := configio.Read(bundle); err != nil || !signed || m.Signature.KeyID != configio.KeyID(public) {
			t.Errorf("signed %v with %s, %v; OpenBao's key is %s", signed, m.Signature.KeyID, err, configio.KeyID(public))
		}
	})

	step("Test sign-in", func(t *testing.T) {
		var start struct{ Location string }
		ada.api(http.MethodPost, "/api/admin/sign-in-test", nil, &start)
		ada.visit(start.Location)
		var test struct {
			Last struct {
				Passed bool
				Found  struct {
					Login                                                 string
					Groups                                                []string
					Refresh_token, Refreshed, Signed_in_again, Groups_cut bool
					Problem, Refresh_problem                              string
					Refresh_lasts_seconds                                 int
				}
			}
		}
		ada.api(http.MethodGet, "/api/admin/sign-in-test", nil, &test)
		found := test.Last.Found
		slices.Sort(found.Groups)
		if !test.Last.Passed || found.Login != "ada" || !found.Refresh_token || !found.Refreshed || !found.Signed_in_again || !slices.Equal(found.Groups, []string{"Developers", "iglu-admins", "iglu-users"}) {
			t.Errorf("found %+v", test.Last)
		}
	})

	step("the 15-minute check", func(t *testing.T) {
		idp.leaves("cleo")
		run(`UPDATE identities SET token_checked_at = now() - interval '16 minutes'`)
		took := eventually(t, "Cleo is out", 90*time.Second, cleo.signedOut) // the check runs every minute
		t.Logf("Cleo was out %s after the check was due", took.Round(time.Second))
		if ada.signedOut() || ben.signedOut() {
			t.Error("the check signed out somebody who is still at the firm")
		}
	})

	step("people and groups by SCIM", func(t *testing.T) {
		ada.api(http.MethodPatch, "/api/admin/settings", setting("identity.scim_enabled", true), nil)
		const token = "scim-token-for-the-test-only-0123456789" //nolint:gosec // G101: made up here
		sum := sha256.Sum256([]byte(token))
		ada.api(http.MethodPost, "/api/admin/scim/tokens", object{"label": "authentik", "sha256": hex.EncodeToString(sum[:]), "days": 30, "addresses": []string{}}, nil)
		var made struct{ Pk int }
		idp.call(http.MethodPost, "providers/scim/", object{"name": "Iglu people", "url": igluFromContainer + "/scim/v2", "token": token,
			"property_mappings":       []string{idp.find("propertymappings/provider/scim/?managed=goauthentik.io/providers/scim/user")},
			"property_mappings_group": []string{idp.find("propertymappings/provider/scim/?managed=goauthentik.io/providers/scim/group")}}, &made)
		idp.call(http.MethodPatch, "core/applications/iglu/", object{"backchannel_providers": []int{made.Pk}}, nil)
		// authentik syncs when a provider is saved, and only one that an application has: the
		// sync of the line that made it finds none when it is quick. The next would be in an hour.
		idp.call(http.MethodPatch, fmt.Sprintf("providers/scim/%d/", made.Pk), object{"name": "Iglu people"}, nil)
		took := eventually(t, "the directory arrives", 2*time.Minute, func() bool {
			var people, members int
			if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM scim_people WHERE subject IS NOT NULL AND active), (SELECT count(*) FROM scim_group_members)`).Scan(&people, &members); err != nil {
				t.Fatal(err)
			}
			return people >= 2 && members >= 5
		})
		t.Logf("the directory was there after %s", took.Round(time.Second))
	})

	step("a leaver by SCIM", func(t *testing.T) {
		idp.leaves("ben")
		took := eventually(t, "Ben is out", 10*time.Second, ben.signedOut)
		t.Logf("Ben was out after %s", took.Round(100*time.Millisecond))
		var reason string
		if err := pool.QueryRow(t.Context(), `SELECT suspended_reason FROM users WHERE display_name = 'Ben Example'`).Scan(&reason); err != nil || reason != "directory" {
			t.Errorf("Ben is suspended by %q, %v", reason, err)
		}
		if ada.signedOut() {
			t.Error("Ada is out too")
		}
	})
}
