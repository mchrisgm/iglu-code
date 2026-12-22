package source

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// Rules are what a protected default branch asks for (spec §10.1).
type Rules struct {
	RequirePullRequests bool
	MinReviewers        int
	BlockForcePush      bool
	// Checks are the status checks that must pass; genre/name on Azure DevOps.
	Checks []string
}

// Target is the repository to protect; Project is empty on GitHub.
type Target struct{ Org, Project, Name, Branch string }

// Protector puts rules on a repository's default branch with the firm's own
// identity at the provider, never the person's. Doing it again changes the
// rules it made before.
type Protector interface {
	Protect(ctx context.Context, t Target, r Rules) error
	// SetUp says whether the firm has set an identity up; it may still be
	// refused.
	SetUp(ctx context.Context) bool
}

// ErrNoIdentity means the firm has set up no identity Iglu may protect
// branches with at that provider.
var ErrNoIdentity = errors.New("source: no identity to protect branches with")

// ErrNoBranch means the branch has no commit yet, so protecting it would
// refuse the first one.
var ErrNoBranch = errors.New("source: the branch does not exist yet")

// protectionName names what Iglu makes, so that it finds it again.
const protectionName = "Iglu branch protection"

// GitHubApp protects branches with the GitHub App's installation token
// (spec §10.1). It needs the app's Administration (write) and Contents (read)
// repository permissions.
type GitHubApp struct {
	client *http.Client
	api    string
	// key is the app's client id and private key; an empty key means none
	// is set up. Read each time, so a rotated key works at once.
	key func(ctx context.Context) (clientID string, pem []byte, err error)
}

// NewGitHubApp returns a GitHubApp that reads its key from key.
func NewGitHubApp(key func(context.Context) (string, []byte, error)) *GitHubApp {
	return &GitHubApp{client: &http.Client{Timeout: 15 * time.Second, Transport: metrics.Transport{System: metrics.To(metrics.GitHub)}},
		api: "https://api.github.com", key: key}
}

// SetUp implements Protector.
func (g *GitHubApp) SetUp(ctx context.Context) bool {
	clientID, key, err := g.key(ctx)
	return err != nil || clientID != "" && len(key) > 0
}

// ParseAppKey reads a GitHub App private key: PEM, in the PKCS#1 form
// GitHub downloads or in PKCS#8.
func ParseAppKey(raw []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("github: the app's private key is not PEM")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if k, ok := key.(*rsa.PrivateKey); ok {
			return k, nil
		}
	}
	return nil, errors.New("github: the app's private key is not an RSA key")
}

// token is a one-hour installation token for one repository, with only the
// permissions protecting it needs.
// https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app
func (g *GitHubApp) token(ctx context.Context, org, repo string) (string, error) {
	clientID, raw, err := g.key(ctx)
	if err != nil {
		return "", err
	}
	if clientID == "" || len(raw) == 0 {
		return "", ErrNoIdentity
	}
	key, err := ParseAppKey(raw)
	if err != nil {
		return "", err
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		return "", fmt.Errorf("github: signing key: %w", err)
	}
	// Issued a minute ago for clock drift, and gone within GitHub's ten.
	now := time.Now()
	assertion, err := jwt.Signed(signer).Claims(jwt.Claims{Issuer: clientID,
		IssuedAt: jwt.NewNumericDate(now.Add(-time.Minute)), Expiry: jwt.NewNumericDate(now.Add(9 * time.Minute))}).Serialize()
	if err != nil {
		return "", fmt.Errorf("github: signing: %w", err)
	}
	var inst struct {
		ID int64 `json:"id"`
	}
	status, err := send(ctx, g.client, http.MethodGet, g.api+"/orgs/"+url.PathEscape(org)+"/installation", githubHeader(assertion), nil, &inst)
	switch {
	case err != nil:
		return "", fmt.Errorf("github: %w", err)
	case status == http.StatusUnauthorized:
		return "", errors.New("GitHub does not accept the app's private key")
	case status == http.StatusNotFound:
		return "", fmt.Errorf("the GitHub App is not installed on %s", org)
	case status != http.StatusOK:
		return "", fmt.Errorf("finding the GitHub App's installation on %s: status %d", org, status)
	}
	var got struct {
		Token string `json:"token"`
	}
	status, err = send(ctx, g.client, http.MethodPost, g.api+"/app/installations/"+strconv.FormatInt(inst.ID, 10)+"/access_tokens", githubHeader(assertion),
		map[string]any{"repositories": []string{repo}, "permissions": map[string]string{"administration": "write", "contents": "read"}}, &got)
	switch {
	case err != nil:
		return "", fmt.Errorf("github: %w", err)
	case status == http.StatusUnprocessableEntity:
		return "", fmt.Errorf("the GitHub App may not administer %s/%s: give it the Administration (write) permission and access to the repository", org, repo)
	case status != http.StatusCreated || got.Token == "":
		return "", fmt.Errorf("getting the GitHub App's token for %s: status %d", org, status)
	}
	return got.Token, nil
}

// Protect implements Protector with a repository ruleset on the default
// branch: https://docs.github.com/en/rest/repos/rules
func (g *GitHubApp) Protect(ctx context.Context, t Target, r Rules) error {
	token, err := g.token(ctx, t.Org, t.Name)
	if err != nil {
		return err
	}
	base := g.api + "/repos/" + url.PathEscape(t.Org) + "/" + url.PathEscape(t.Name)
	// The first branch pushed becomes the default one, whatever its name.
	var branches []struct {
		Name string `json:"name"`
	}
	status, err := send(ctx, g.client, http.MethodGet, base+"/branches?per_page=1", githubHeader(token), nil, &branches)
	switch {
	case err != nil:
		return fmt.Errorf("github: %w", err)
	case status != http.StatusOK:
		return fmt.Errorf("reading the branches of %s/%s: status %d", t.Org, t.Name, status)
	case len(branches) == 0:
		return ErrNoBranch
	}
	var sets []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	// shortcut: only the first 100 rulesets are looked through; a repository
	// just made has none but the ones it was given here.
	status, err = send(ctx, g.client, http.MethodGet, base+"/rulesets?includes_parents=false&per_page=100", githubHeader(token), nil, &sets)
	switch {
	case err != nil:
		return fmt.Errorf("github: %w", err)
	case status != http.StatusOK:
		return fmt.Errorf("reading the rulesets of %s/%s: status %d", t.Org, t.Name, status)
	}
	method, target := http.MethodPost, base+"/rulesets"
	for _, s := range sets {
		if s.Name == protectionName {
			method, target = http.MethodPut, base+"/rulesets/"+strconv.FormatInt(s.ID, 10)
		}
	}
	status, err = send(ctx, g.client, method, target, githubHeader(token), ruleset(r), nil)
	switch {
	case err != nil:
		return fmt.Errorf("github: %w", err)
	case status == http.StatusCreated || status == http.StatusOK:
		return nil
	case status == http.StatusForbidden:
		return fmt.Errorf("GitHub refused rules on %s/%s: the organisation's plan may not have them for private repositories", t.Org, t.Name)
	}
	return fmt.Errorf("adding rules to %s/%s: status %d", t.Org, t.Name, status)
}

func ruleset(r Rules) map[string]any {
	rules := []map[string]any{}
	if r.RequirePullRequests {
		rules = append(rules, map[string]any{"type": "pull_request", "parameters": map[string]any{
			"required_approving_review_count": r.MinReviewers,
			// An approval counts for the code its reviewer saw.
			"dismiss_stale_reviews_on_push":     true,
			"require_code_owner_review":         false,
			"require_last_push_approval":        false,
			"required_review_thread_resolution": false,
		}})
	}
	if r.BlockForcePush {
		rules = append(rules, map[string]any{"type": "non_fast_forward"})
	}
	if len(r.Checks) > 0 {
		checks := make([]map[string]any, len(r.Checks))
		for i, c := range r.Checks {
			checks[i] = map[string]any{"context": c}
		}
		rules = append(rules, map[string]any{"type": "required_status_checks", "parameters": map[string]any{
			"required_status_checks": checks, "strict_required_status_checks_policy": false}})
	}
	return map[string]any{"name": protectionName, "target": "branch", "enforcement": "active",
		"conditions": map[string]any{"ref_name": map[string]any{"include": []string{"~DEFAULT_BRANCH"}, "exclude": []string{}}},
		"rules":      rules}
}

func githubHeader(token string) http.Header {
	h := http.Header{}
	h.Set("Accept", "application/vnd.github+json")
	h.Set("Authorization", "Bearer "+token)
	h.Set("X-GitHub-Api-Version", githubAPIVersion)
	return h
}

// AzureIdentity protects branches with the firm's service identity (spec
// §10.1), which needs the Edit policies permission on the repositories.
type AzureIdentity struct {
	client *http.Client
	api    string
	// identity is what signs in; ErrNoIdentity when none is set up. Read
	// each time, so a rotated secret works at once.
	identity func(ctx context.Context) (azcore.TokenCredential, error)
}

// azureDevOpsScope asks Entra for a token to Azure DevOps with whatever
// the identity was given there.
const azureDevOpsScope = "499b84ac-1321-427f-aa17-267ca6975798/.default"

// NewAzureIdentity returns an AzureIdentity that signs in as identity.
func NewAzureIdentity(identity func(context.Context) (azcore.TokenCredential, error)) *AzureIdentity {
	return &AzureIdentity{client: &http.Client{Timeout: 15 * time.Second, Transport: metrics.Transport{System: metrics.To(metrics.AzureDevOps)}},
		api: "https://dev.azure.com", identity: identity}
}

// SetUp implements Protector.
func (a *AzureIdentity) SetUp(ctx context.Context) bool {
	_, err := a.identity(ctx)
	return !errors.Is(err, ErrNoIdentity)
}

// Azure DevOps' built-in policy for approvals.
// https://learn.microsoft.com/en-us/rest/api/azure/devops/policy/configurations/create
const approvalPolicy = "fa4e907d-c16b-4a4c-9dfa-4906e5d171dd"

type adoPolicy struct {
	ID        int            `json:"id,omitempty"`
	IsEnabled bool           `json:"isEnabled"`
	Blocking  bool           `json:"isBlocking"`
	IsDeleted bool           `json:"isDeleted,omitempty"`
	Type      adoRef         `json:"type"`
	Settings  map[string]any `json:"settings"`
}

type adoRef struct {
	ID string `json:"id"`
}

// Protect implements Protector with branch policies: one for approvals and
// one for each status check. A branch with a required policy takes changes
// only through pull requests, so it also refuses force pushes.
// https://learn.microsoft.com/en-us/azure/devops/repos/git/branch-policies
func (a *AzureIdentity) Protect(ctx context.Context, t Target, r Rules) error {
	cred, err := a.identity(ctx)
	if err != nil {
		return err
	}
	signed, err := cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{azureDevOpsScope}})
	if err != nil {
		return errors.New("the Azure DevOps service identity cannot sign in with Microsoft Entra: check its client ID and secret")
	}
	token := signed.Token
	base := a.api + "/" + url.PathEscape(t.Org) + "/" + url.PathEscape(t.Project)
	get := func(what, target string, into any) error {
		status, err := send(ctx, a.client, http.MethodGet, target, adoHeader(token), nil, into)
		return adoError(what, status, err)
	}
	var repo adoRef
	if err := get("reading the repository "+t.Name, base+"/_apis/git/repositories/"+url.PathEscape(t.Name)+"?api-version=7.1", &repo); err != nil {
		return err
	}
	ref := "refs/heads/" + t.Branch
	var refs struct {
		Value []struct {
			Name string `json:"name"`
		} `json:"value"`
	}
	// The filter is what the name starts with.
	if err := get("reading the branches of "+t.Name, base+"/_apis/git/repositories/"+url.PathEscape(repo.ID)+"/refs?filter="+url.QueryEscape("heads/"+t.Branch)+"&api-version=7.1", &refs); err != nil {
		return err
	}
	found := false
	for _, r := range refs.Value {
		found = found || r.Name == ref
	}
	if !found {
		return ErrNoBranch
	}

	scope := []map[string]any{{"repositoryId": repo.ID, "refName": ref, "matchKind": "exact"}}
	var want []adoPolicy
	if r.RequirePullRequests {
		want = append(want, adoPolicy{IsEnabled: true, Blocking: true, Type: adoRef{approvalPolicy}, Settings: map[string]any{
			// Azure DevOps counts to one at least: with no reviewers asked
			// for, the author's own approval is the one.
			"minimumApproverCount": max(1, r.MinReviewers), "creatorVoteCounts": r.MinReviewers == 0,
			"allowDownvotes": false, "resetOnSourcePush": true, "scope": scope}})
	}
	if len(r.Checks) > 0 {
		// The type's id is looked up by its name: Microsoft documents none.
		var types struct {
			Value []struct {
				ID          string `json:"id"`
				DisplayName string `json:"displayName"`
			} `json:"value"`
		}
		if err := get("reading the policy types", base+"/_apis/policy/types?api-version=7.1", &types); err != nil {
			return err
		}
		status := ""
		for _, p := range types.Value {
			if p.DisplayName == "Status" {
				status = p.ID
			}
		}
		if status == "" {
			return errors.New("azure devops has no status check policy here")
		}
		for _, c := range r.Checks {
			genre, name := "", c
			if i := strings.LastIndex(c, "/"); i >= 0 {
				genre, name = c[:i], c[i+1:]
			}
			want = append(want, adoPolicy{IsEnabled: true, Blocking: true, Type: adoRef{status}, Settings: map[string]any{
				"statusGenre": genre, "statusName": name, "invalidateOnSourceUpdate": true, "scope": scope}})
		}
	}

	var raw json.RawMessage
	if err := get("reading the policies of "+t.Name, base+"/_apis/git/policy/configurations?repositoryId="+url.QueryEscape(repo.ID)+"&refName="+url.QueryEscape(ref)+"&api-version=7.1", &raw); err != nil {
		return err
	}
	have, err := adoPolicies(raw)
	if err != nil {
		return err
	}
	for _, p := range want {
		method, target := http.MethodPost, base+"/_apis/policy/configurations?api-version=7.1"
		if i := slices.IndexFunc(have, func(h adoPolicy) bool { return !h.IsDeleted && h.sameAs(p, repo.ID) }); i >= 0 {
			p.ID = have[i].ID
			method, target = http.MethodPut, base+"/_apis/policy/configurations/"+strconv.Itoa(p.ID)+"?api-version=7.1"
		}
		status, err := send(ctx, a.client, method, target, adoHeader(token), p, nil)
		if err := adoError("setting a policy on "+t.Name, status, err); err != nil {
			return err
		}
	}
	return nil
}

// sameAs says whether h is the policy want would make, on this repository
// alone: a policy for the whole project is not Iglu's to change.
func (h adoPolicy) sameAs(want adoPolicy, repoID string) bool {
	if h.Type.ID != want.Type.ID {
		return false
	}
	for _, k := range []string{"statusGenre", "statusName"} {
		a, _ := h.Settings[k].(string)
		b, _ := want.Settings[k].(string)
		if a != b {
			return false
		}
	}
	scopes, _ := h.Settings["scope"].([]any)
	if len(scopes) != 1 {
		return false
	}
	scope, _ := scopes[0].(map[string]any)
	id, _ := scope["repositoryId"].(string)
	return strings.EqualFold(id, repoID)
}

// adoPolicies reads a list of policies. Microsoft documents a bare array
// here, and its other lists come inside value; both are read.
func adoPolicies(raw json.RawMessage) ([]adoPolicy, error) {
	var out []adoPolicy
	if b := bytes.TrimSpace(raw); len(b) > 0 && b[0] == '{' {
		var list struct {
			Value []adoPolicy `json:"value"`
		}
		err := json.Unmarshal(b, &list)
		return list.Value, err
	}
	return out, json.Unmarshal(raw, &out)
}

func adoHeader(token string) http.Header {
	h := http.Header{}
	h.Set("Accept", "application/json")
	h.Set("Authorization", "Bearer "+token)
	return h
}

// adoError is what went wrong with one call; nil for a 200. Azure DevOps
// answers 203 with a sign-in page when it does not take the token.
func adoError(what string, status int, err error) error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusNonAuthoritativeInfo:
		return fmt.Errorf("%s: Azure DevOps does not accept the service identity: add it to the organisation", what)
	case err != nil:
		return fmt.Errorf("azure devops: %s: %w", what, err)
	case status == http.StatusForbidden || status == http.StatusNotFound:
		return fmt.Errorf("%s: the service identity needs access to the repository and the Edit policies permission", what)
	case status != http.StatusOK:
		return fmt.Errorf("%s: status %d", what, status)
	}
	return nil
}

// MockProtector protects the mock provider's repositories. Those whose
// name starts with "refused-" fail once each, so a demo can show a step to
// retry.
type MockProtector struct {
	// Identity says whether an identity is set up; nil means it is.
	Identity func() bool

	mu      sync.Mutex
	refused map[string]bool
	// Protected are the rules on each repository, by org/name.
	Protected map[string]Rules
}

// Protect implements Protector.
func (m *MockProtector) Protect(ctx context.Context, t Target, r Rules) error {
	if !m.SetUp(ctx) {
		return ErrNoIdentity
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.HasPrefix(t.Name, "refused-") && !m.refused[t.Name] {
		if m.refused == nil {
			m.refused = map[string]bool{}
		}
		m.refused[t.Name] = true
		return errors.New("mock: the provider refused the rules this time")
	}
	if m.Protected == nil {
		m.Protected = map[string]Rules{}
	}
	m.Protected[t.Org+"/"+t.Name] = r
	return nil
}

// SetUp implements Protector.
func (m *MockProtector) SetUp(context.Context) bool { return m.Identity == nil || m.Identity() }
