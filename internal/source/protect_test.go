package source

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// calls is a provider that answers from a table and keeps what it was sent.
type calls struct {
	answers map[string]string // "METHOD path" to "status body"
	bodies  map[string]map[string]any
	auth    map[string]string
	order   []string
}

func (c *calls) serve(t *testing.T) string {
	t.Helper()
	c.bodies, c.auth = map[string]map[string]any{}, map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		what := r.Method + " " + r.URL.Path
		answer, ok := c.answers[what]
		if !ok {
			t.Errorf("unexpected %s", what)
			w.WriteHeader(http.StatusTeapot)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.bodies[what], c.auth[what] = body, r.Header.Get("Authorization")
		c.order = append(c.order, what)
		status, text, _ := strings.Cut(answer, " ")
		switch status {
		case "200":
		case "201":
			w.WriteHeader(http.StatusCreated)
		case "203":
			w.WriteHeader(http.StatusNonAuthoritativeInfo)
		case "403":
			w.WriteHeader(http.StatusForbidden)
		case "404":
			w.WriteHeader(http.StatusNotFound)
		case "422":
			w.WriteHeader(http.StatusUnprocessableEntity)
		}
		_, _ = w.Write([]byte(text))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func at(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			l, _ := v.([]any)
			if k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

func githubAnswers() map[string]string {
	return map[string]string{ //nolint:gosec // G101: a made-up token for the fake GitHub
		"GET /orgs/firm-ds/installation":           `200 {"id":42}`,
		"POST /app/installations/42/access_tokens": `201 {"token":"ghs_one"}`,
		"GET /repos/firm-ds/risk/branches":         `200 [{"name":"main"}]`,
		"GET /repos/firm-ds/risk/rulesets":         `200 [{"id":7,"name":"Someone else's"}]`,
		"POST /repos/firm-ds/risk/rulesets":        `201 {"id":8}`,
	}
}

func TestGitHubAppProtectsTheDefaultBranch(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	raw := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	give := func(context.Context) (string, []byte, error) { return "Iv1.app", raw, nil }
	target := Target{Org: "firm-ds", Name: "risk", Branch: "main"}
	rules := Rules{RequirePullRequests: true, MinReviewers: 2, BlockForcePush: true, Checks: []string{"code quality"}}

	c := &calls{answers: githubAnswers()}
	app := NewGitHubApp(give)
	app.api = c.serve(t)
	if err := app.Protect(t.Context(), target, rules); err != nil {
		t.Fatal(err)
	}
	// The app signs for itself with its key, for less than GitHub's ten minutes.
	tok, err := jwt.ParseSigned(strings.TrimPrefix(c.auth["GET /orgs/firm-ds/installation"], "Bearer "), []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		t.Fatal(err)
	}
	var claims jwt.Claims
	if err := tok.Claims(&key.PublicKey, &claims); err != nil || claims.Issuer != "Iv1.app" || time.Until(claims.Expiry.Time()) > 10*time.Minute || claims.IssuedAt.Time().After(time.Now()) {
		t.Errorf("claims = %+v, %v", claims, err)
	}
	// The token reaches this one repository, with two permissions.
	ask := c.bodies["POST /app/installations/42/access_tokens"]
	if at(ask, "repositories", 0) != "risk" || at(ask, "permissions", "administration") != "write" || at(ask, "permissions", "contents") != "read" || len(at(ask, "permissions").(map[string]any)) != 2 {
		t.Errorf("token request = %v", ask)
	}
	const post = "POST /repos/firm-ds/risk/rulesets"
	if c.auth[post] != "Bearer ghs_one" {
		t.Errorf("the ruleset was sent with %q", c.auth[post])
	}
	set := c.bodies[post]
	if at(set, "enforcement") != "active" || at(set, "conditions", "ref_name", "include", 0) != "~DEFAULT_BRANCH" ||
		at(set, "rules", 0, "type") != "pull_request" || at(set, "rules", 0, "parameters", "required_approving_review_count") != 2.0 ||
		at(set, "rules", 1, "type") != "non_fast_forward" ||
		at(set, "rules", 2, "parameters", "required_status_checks", 0, "context") != "code quality" {
		t.Errorf("ruleset = %v", set)
	}

	// Doing it again changes the ruleset Iglu made.
	c = &calls{answers: githubAnswers()}
	c.answers["GET /repos/firm-ds/risk/rulesets"] = `200 [{"id":7,"name":"Someone else's"},{"id":8,"name":"Iglu branch protection"}]`
	c.answers["PUT /repos/firm-ds/risk/rulesets/8"] = `200 {"id":8}`
	app.api = c.serve(t)
	if err := app.Protect(t.Context(), target, Rules{BlockForcePush: true}); err != nil {
		t.Fatal(err)
	}
	if got := at(c.bodies["PUT /repos/firm-ds/risk/rulesets/8"], "rules"); len(got.([]any)) != 1 {
		t.Errorf("rules after the change = %v", got)
	}

	c = &calls{answers: githubAnswers()}
	c.answers["GET /repos/firm-ds/risk/branches"] = `200 []`
	app.api = c.serve(t)
	if err := app.Protect(t.Context(), target, rules); !errors.Is(err, ErrNoBranch) {
		t.Errorf("an empty repository: %v", err)
	}

	for what, answer := range map[string]string{
		"GET /orgs/firm-ds/installation":           "404 {}",
		"POST /app/installations/42/access_tokens": "422 {}",
		"POST /repos/firm-ds/risk/rulesets":        "403 {}",
	} {
		c = &calls{answers: githubAnswers()}
		c.answers[what] = answer
		app.api = c.serve(t)
		if err := app.Protect(t.Context(), target, rules); err == nil || errors.Is(err, ErrNoBranch) || errors.Is(err, ErrNoIdentity) {
			t.Errorf("%s answers %s: %v", what, answer, err)
		}
	}

	none := NewGitHubApp(func(context.Context) (string, []byte, error) { return "Iv1.app", nil, nil })
	if err := none.Protect(t.Context(), target, rules); !errors.Is(err, ErrNoIdentity) || none.SetUp(t.Context()) || !app.SetUp(t.Context()) {
		t.Errorf("no key: %v", err)
	}
}

func TestParseAppKey(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ParseAppKey(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err != nil || !got.Equal(key) {
		t.Errorf("PKCS#8: %v", err)
	}
	for _, bad := range []string{"", "not a key", "-----BEGIN RSA PRIVATE KEY-----\nAAAA\n-----END RSA PRIVATE KEY-----\n"} {
		if _, err := ParseAppKey([]byte(bad)); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

// entra signs in with a fixed token; an empty one is refused.
type entra string

func (e entra) GetToken(_ context.Context, o policy.TokenRequestOptions) (azcore.AccessToken, error) {
	if e == "" || !slices.Equal(o.Scopes, []string{azureDevOpsScope}) {
		return azcore.AccessToken{}, errors.New("AADSTS7000215: invalid client secret")
	}
	return azcore.AccessToken{Token: string(e)}, nil
}

func adoAnswers() map[string]string {
	return map[string]string{ //nolint:gosec // G101: a made-up token for the fake GitHub
		"GET /firm/Quant Research/_apis/git/repositories/risk":        `200 {"id":"repo-1"}`,
		"GET /firm/Quant Research/_apis/git/repositories/repo-1/refs": `200 {"value":[{"name":"refs/heads/main-old"},{"name":"refs/heads/main"}]}`,
		"GET /firm/Quant Research/_apis/policy/types":                 `200 {"value":[{"id":"build-type","displayName":"Build"},{"id":"status-type","displayName":"Status"}]}`,
		"GET /firm/Quant Research/_apis/git/policy/configurations":    `200 {"value":[]}`,
		"POST /firm/Quant Research/_apis/policy/configurations":       `200 {"id":1}`,
	}
}

func TestAzureIdentityProtectsTheBranch(t *testing.T) {
	target := Target{Org: "firm", Project: "Quant Research", Name: "risk", Branch: "main"}
	id := NewAzureIdentity(func(context.Context) (azcore.TokenCredential, error) { return entra("entra-token"), nil })
	const post = "POST /firm/Quant Research/_apis/policy/configurations"

	c := &calls{answers: adoAnswers()}
	id.api = c.serve(t)
	if err := id.Protect(t.Context(), target, Rules{RequirePullRequests: true, MinReviewers: 2, BlockForcePush: true}); err != nil {
		t.Fatal(err)
	}
	got := c.bodies[post]
	if c.auth[post] != "Bearer entra-token" || at(got, "isBlocking") != true || at(got, "isEnabled") != true || at(got, "type", "id") != approvalPolicy ||
		at(got, "settings", "minimumApproverCount") != 2.0 || at(got, "settings", "creatorVoteCounts") != false ||
		at(got, "settings", "scope", 0, "repositoryId") != "repo-1" || at(got, "settings", "scope", 0, "refName") != "refs/heads/main" || at(got, "settings", "scope", 0, "matchKind") != "exact" {
		t.Errorf("policy = %v", got)
	}

	// With no reviewers asked for, the author's own approval is enough.
	c = &calls{answers: adoAnswers()}
	id.api = c.serve(t)
	if err := id.Protect(t.Context(), target, Rules{RequirePullRequests: true}); err != nil {
		t.Fatal(err)
	}
	if got := c.bodies[post]; at(got, "settings", "minimumApproverCount") != 1.0 || at(got, "settings", "creatorVoteCounts") != true {
		t.Errorf("no reviewers = %v", got)
	}

	// A check is a status policy; one Iglu made before is changed, and one
	// for the whole project is left alone.
	c = &calls{answers: adoAnswers()}
	c.answers["GET /firm/Quant Research/_apis/git/policy/configurations"] = `200 [
		{"id":3,"isEnabled":true,"type":{"id":"status-type"},"settings":{"statusGenre":"ci","statusName":"tests","scope":[{"repositoryId":null}]}},
		{"id":4,"isEnabled":true,"type":{"id":"status-type"},"settings":{"statusGenre":"ci","statusName":"lint","scope":[{"repositoryId":"REPO-1"}]}},
		{"id":5,"isEnabled":true,"type":{"id":"status-type"},"settings":{"statusGenre":"ci","statusName":"tests","scope":[{"repositoryId":"repo-1"}]}}]`
	c.answers["PUT /firm/Quant Research/_apis/policy/configurations/5"] = `200 {"id":5}`
	id.api = c.serve(t)
	if err := id.Protect(t.Context(), target, Rules{Checks: []string{"ci/tests"}}); err != nil {
		t.Fatal(err)
	}
	if got := c.bodies["PUT /firm/Quant Research/_apis/policy/configurations/5"]; at(got, "settings", "statusName") != "tests" || at(got, "settings", "statusGenre") != "ci" {
		t.Errorf("status policy = %v", got)
	}
	if c.bodies[post] != nil {
		t.Error("a second policy was made for a check that has one")
	}

	c = &calls{answers: adoAnswers()}
	c.answers["GET /firm/Quant Research/_apis/git/repositories/repo-1/refs"] = `200 {"value":[{"name":"refs/heads/main-old"}]}`
	id.api = c.serve(t)
	if err := id.Protect(t.Context(), target, Rules{RequirePullRequests: true}); !errors.Is(err, ErrNoBranch) {
		t.Errorf("no such branch: %v", err)
	}

	for what, want := range map[string]string{
		"GET /firm/Quant Research/_apis/git/repositories/risk": "203 <html>Sign in</html>",
		post: "403 {}",
	} {
		c = &calls{answers: adoAnswers()}
		c.answers[what] = want
		id.api = c.serve(t)
		if err := id.Protect(t.Context(), target, Rules{RequirePullRequests: true}); err == nil || !strings.Contains(err.Error(), "service identity") {
			t.Errorf("%s answers %s: %v", what, want, err)
		}
	}

	// Entra's own words may name the tenant and app, so they are not shown.
	refused := NewAzureIdentity(func(context.Context) (azcore.TokenCredential, error) { return entra(""), nil })
	if err := refused.Protect(t.Context(), target, Rules{RequirePullRequests: true}); err == nil || strings.Contains(err.Error(), "AADSTS") || !refused.SetUp(t.Context()) {
		t.Errorf("a wrong secret: %v", err)
	}
	none := NewAzureIdentity(func(context.Context) (azcore.TokenCredential, error) { return nil, ErrNoIdentity })
	if err := none.Protect(t.Context(), target, Rules{RequirePullRequests: true}); !errors.Is(err, ErrNoIdentity) || none.SetUp(t.Context()) {
		t.Errorf("no identity: %v", err)
	}
}
