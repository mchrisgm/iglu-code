package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/mchrisgm/iglu-code/internal/clitoken"
)

// connectQuery is what /connect passes on of the query it was opened with.
func connectQuery(query string) map[string]any {
	values, _ := url.ParseQuery(query)
	out := map[string]any{}
	for k := range values {
		out[k] = values.Get(k)
	}
	return out
}

// decide answers an authorization request as the page does.
func decideConnect(t *testing.T, s *Server, session *http.Cookie, query string, approve bool, rights ...string) *httptest.ResponseRecorder {
	t.Helper()
	body := connectQuery(query)
	body["approve"], body["rights"] = approve, slices.Concat([]string{}, rights)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return send(s, http.MethodPost, "/api/oauth/connect", string(raw), session)
}

// assistant connects a real MCP client to s, as an assistant does that knows
// the address alone. Its person gives it these rights.
func assistant(t *testing.T, s *Server, session *http.Cookie, rights ...string) *mcp.ClientSession {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	s.baseURL = srv.URL
	back := "http://127.0.0.1:4711/callback"
	handler, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			ClientName: "Test assistant", RedirectURIs: []string{back}, GrantTypes: []string{"authorization_code", "refresh_token"}}},
		AuthorizationCodeFetcher: func(_ context.Context, args *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			page, query, _ := strings.Cut(args.URL, "?")
			if page != srv.URL+"/connect" {
				t.Errorf("the browser opens %s", page)
			}
			rec := call(s, http.MethodGet, "/api/oauth/connect?"+query, session)
			if got := decode[ConnectRequest](t, rec); rec.Code != http.StatusOK || got.Name != "Test assistant" || got.RedirectUri != back || !got.OnThisComputer {
				t.Fatalf("the page shows %d %s", rec.Code, rec.Body)
			}
			rec = decideConnect(t, s, session, query, true, rights...)
			if rec.Code != http.StatusOK {
				t.Fatalf("connect = %d %s", rec.Code, rec.Body)
			}
			location, err := url.Parse(decode[struct{ Location string }](t, rec).Location)
			if err != nil || location.Host != "127.0.0.1:4711" {
				t.Fatalf("the browser goes to %v, %v", location, err)
			}
			q := location.Query()
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	c, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: srv.URL + mcpPath, OAuthHandler: handler}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func toolNames(t *testing.T, c *mcp.ClientSession) []string {
	t.Helper()
	list, err := c.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return names(list.Tools, func(t *mcp.Tool) string { return t.Name })
}

// used is what a tool answered, and whether it refused.
func used(t *testing.T, c *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	got, err := c.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return got.Content[0].(*mcp.TextContent).Text, got.IsError
}

func TestAnAssistantConnectsWithTheAddressAlone(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	hostingIgloo(t, s, pool)
	everyone(t, s, pool, map[string]string{"ai.mcp": `"read"`, "ai.mcp_logs": "false"})
	c := assistant(t, s, alice, "mcp")
	if got := c.InitializeResult(); got.Instructions != mcpInstructions || got.ServerInfo.Name != "iglu" {
		t.Errorf("it is told %q by %+v", got.Instructions, got.ServerInfo)
	}
	if got := toolNames(t, c); !slices.Contains(got, "list_igloos") || slices.Contains(got, "start_igloo") {
		t.Errorf("tools at read = %q", got)
	}
	if out, failed := used(t, c, "list_igloos", nil); failed || !strings.Contains(out, `"status":"running"`) {
		t.Errorf("list_igloos = %s", out)
	}
	if out, failed := used(t, c, "igloo_status", map[string]any{"igloo": "nowhere"}); !failed || !strings.Contains(out, "no igloo with that name") {
		t.Errorf("a refusal = %s", out)
	}
	// Its person sees the connection and what it did, and ends it.
	list := decode[struct{ Tokens []CliToken }](t, call(s, http.MethodGet, "/api/me/cli-tokens", alice)).Tokens
	if len(list) != 1 || list[0].Kind != "app" || list[0].Machine != "Test assistant" || !slices.Equal(list[0].Scopes, []string{"mcp"}) {
		t.Fatalf("connections = %+v", list)
	}
	calls := decode[ListMyMcpCalls200JSONResponse](t, call(s, http.MethodGet, "/api/me/mcp-calls", alice))
	if len(calls.Calls) != 2 || deref(calls.Calls[0].Machine) != "Test assistant" || calls.Address != s.baseURL+"/mcp" || !slices.Equal(calls.Rights, []AssistantRight{Mcp}) {
		t.Errorf("calls = %+v", calls)
	}
	// A policy that is taken back counts at once, on the same connection.
	everyone(t, s, pool, map[string]string{"ai.mcp": `"off"`})
	if got := toolNames(t, c); len(got) != 0 {
		t.Errorf("tools at off = %q", got)
	}
	everyone(t, s, pool, map[string]string{"ai.mcp": `"read"`})
	if rec := call(s, http.MethodDelete, "/api/me/cli-tokens/"+list[0].Id.String(), alice); rec.Code != http.StatusNoContent {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body)
	}
	if left := decode[struct{ Tokens []CliToken }](t, call(s, http.MethodGet, "/api/me/cli-tokens", alice)).Tokens; len(left) != 0 {
		t.Errorf("after disconnecting = %+v", left)
	}
}

// mcpPost asks for the tools with a token, in raw HTTP.
func mcpPost(s *Server, token, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, mcpPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	req.Host = "iglu.firm.example"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestTheMcpAddressTakesAssistantsTokensOnly(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	everyone(t, s, pool, map[string]string{"ai.mcp": `"full"`})
	rec := mcpPost(s, "", "")
	if got := rec.Header().Get("WWW-Authenticate"); rec.Code != http.StatusUnauthorized || got != `Bearer resource_metadata="`+origin+`/.well-known/oauth-protected-resource/mcp", scope="mcp mcp:work mcp:admin"` {
		t.Errorf("without a token = %d %q", rec.Code, got)
	}
	command := cliSignIn(t, s, alice, "igloos:read tunnel mcp mcp:work").Access
	for name, token := range map[string]string{"the iglu command's": command, "made up": "iglu_ma_nothing"} {
		if rec := mcpPost(s, token, ""); rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Header().Get("WWW-Authenticate"), "invalid_token") {
			t.Errorf("a token that is %s = %d %s", name, rec.Code, rec.Body)
		}
	}
	key := madeKey(t, s, alice, "mcp")
	if rec := mcpPost(s, key, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "list_igloos") {
		t.Errorf("a key = %d %s", rec.Code, rec.Body)
	}
	if rec := mcpPost(s, key, "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Errorf("from another site's page = %d", rec.Code)
	}
	// It opens nothing else, and the browser's cookie does not open this.
	if rec := withToken(s, http.MethodGet, "/api/me", key); rec.Code != http.StatusUnauthorized {
		t.Errorf("the API with a key = %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, mcpPath, strings.NewReader(`{}`))
	req.AddCookie(alice)
	rec = httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("a browser's session = %d", rec.Code)
	}
}

// madeKey makes a key for an assistant as Profile does.
func madeKey(t *testing.T, s *Server, session *http.Cookie, rights ...string) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"name": "Script", "rights": rights, "days": 30})
	rec := send(s, http.MethodPost, "/api/me/assistant-keys", string(raw), session)
	if rec.Code != http.StatusCreated {
		t.Fatalf("key = %d %s", rec.Code, rec.Body)
	}
	return decode[CreateAssistantKey201JSONResponse](t, rec).Key
}

func TestRegisteringAnAssistant(t *testing.T) {
	s, _ := authServer(t)
	register := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/oauth/register", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		return rec
	}
	for _, uri := range []string{"http://evil.example/cb", "javascript:alert(1)", "cursor://app/cb", "https://a.example/cb#x", "https://me@a.example/cb", "//a.example", "https://" + strings.Repeat("a", 200), ""} {
		if rec := register(`{"redirect_uris":["` + uri + `"]}`); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_redirect_uri") {
			t.Errorf("register %q = %d %s", uri, rec.Code, rec.Body)
		}
	}
	if rec := register(`{"redirect_uris":[]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("without an address = %d", rec.Code)
	}
	rec := register(`{"client_name":"Tool\u202e\n","redirect_uris":["https://a.example/cb","http://localhost/cb"],"token_endpoint_auth_method":"client_secret_post"}`)
	got := decode[RegisterAssistant201JSONResponse](t, rec)
	if rec.Code != http.StatusCreated || got.ClientName != "Tool" || got.TokenEndpointAuthMethod != "none" {
		t.Errorf("register = %d %s", rec.Code, rec.Body)
	}
}

func TestSameRedirect(t *testing.T) {
	for _, c := range []struct {
		registered, asked string
		want              bool
	}{
		{"https://a.example/cb", "https://a.example/cb", true},
		{"https://a.example/cb", "https://a.example:444/cb", false},
		{"https://a.example/cb", "https://a.example/cb/", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1:5000/cb", true},
		{"http://localhost:1/cb", "http://localhost:2/cb", true},
		{"http://localhost:1/cb", "http://127.0.0.1:1/cb", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1/other", false},
		{"http://127.0.0.1/cb", "http://127.0.0.1.evil.example/cb", false},
		{"http://[::1]/cb", "http://[::1]:99/cb", true},
	} {
		if got := sameRedirect(c.registered, c.asked); got != c.want {
			t.Errorf("sameRedirect(%q, %q) = %v", c.registered, c.asked, got)
		}
	}
}

func TestWhatAPersonIsAskedToConnect(t *testing.T) {
	s, pool := authServer(t)
	alice, carol := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "carol")
	everyone(t, s, pool, map[string]string{"ai.mcp": `"full"`})
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/register", strings.NewReader(`{"client_name":"Tool","redirect_uris":["https://a.example/cb?x=1"]}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	good := url.Values{"response_type": {"code"}, "client_id": {decode[RegisterAssistant201JSONResponse](t, rec).ClientId}, "redirect_uri": {"https://a.example/cb?x=1"},
		"code_challenge": {strings.Repeat("a", 43)}, "code_challenge_method": {"S256"}, "resource": {origin + "/mcp"}, "state": {"s&1"}}
	with := func(key, value string) string {
		q := url.Values{}
		for k, v := range good {
			q[k] = v
		}
		q.Set(key, value)
		return q.Encode()
	}
	for key, bad := range map[string]string{"client_id": "x", "redirect_uri": "https://evil.example/cb", "response_type": "token", "code_challenge": "short", "code_challenge_method": "plain", "resource": "https://other.example/mcp"} {
		if rec := call(s, http.MethodGet, "/api/oauth/connect?"+with(key, bad), alice); rec.Code != http.StatusBadRequest {
			t.Errorf("a bad %s = %d %s", key, rec.Code, rec.Body)
		}
		if rec := decideConnect(t, s, alice, with(key, bad), true, "mcp"); rec.Code != http.StatusBadRequest {
			t.Errorf("deciding on a bad %s = %d %s", key, rec.Code, rec.Body)
		}
	}
	// Only who holds a role can give admin rights, and only what was asked is offered.
	for _, c := range []struct {
		who   *http.Cookie
		scope string
		want  []AssistantRight
	}{
		{alice, "", []AssistantRight{Mcp, McpWork}},
		{carol, "", []AssistantRight{Mcp, McpWork, McpAdmin}},
		{carol, "mcp:admin offline_access", []AssistantRight{Mcp, McpAdmin}},
	} {
		if got := decode[ConnectRequest](t, call(s, http.MethodGet, "/api/oauth/connect?"+with("scope", c.scope), c.who)); !slices.Equal(got.Rights, c.want) || got.OnThisComputer {
			t.Errorf("rights for scope %q = %q, want %q", c.scope, got.Rights, c.want)
		}
	}
	if rec := decideConnect(t, s, alice, good.Encode(), true, "mcp", "mcp:admin"); rec.Code != http.StatusForbidden {
		t.Errorf("giving rights one has not = %d %s", rec.Code, rec.Body)
	}
	rec = decideConnect(t, s, alice, good.Encode(), false)
	if got := decode[struct{ Location string }](t, rec).Location; got != "https://a.example/cb?error=access_denied&iss="+url.QueryEscape(origin)+"&state=s%261&x=1" {
		t.Errorf("turning it away goes to %s", got)
	}
	//nolint:gosec // G124: a request's cookie, which has no attributes
	if rec := decideConnect(t, s, &http.Cookie{Name: "none", Value: "x"}, good.Encode(), true, "mcp"); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
	everyone(t, s, pool, map[string]string{"ai.mcp": `"off"`})
	if got := decode[ConnectRequest](t, call(s, http.MethodGet, "/api/oauth/connect?"+good.Encode(), alice)); got.Mcp != McpLevelOff || len(got.Rights) != 0 {
		t.Errorf("at off = %+v", got)
	}
	if rec := decideConnect(t, s, alice, good.Encode(), true, "mcp"); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "mcp_off" {
		t.Errorf("connecting at off = %d %s", rec.Code, rec.Body)
	}
}

func TestAnAssistantsAdminRightsGoByItsPersonsSignIn(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	everyone(t, s, pool, map[string]string{"ai.mcp": `"full"`})
	session := func(token string) (admin bool, at time.Time) {
		r := httptest.NewRequest(http.MethodPost, mcpPath, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		ctx := t.Context()
		got, err := s.assistantSession(&ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		return got.Admin(), got.AuthenticatedAt
	}
	if admin, at := session(madeKey(t, s, carol, "mcp", "mcp:work")); admin || !at.IsZero() {
		t.Error("an assistant has admin rights that it was not given")
	}
	key := madeKey(t, s, carol, "mcp", "mcp:work", "mcp:admin")
	if admin, at := session(key); !admin || time.Since(at) > time.Minute {
		t.Errorf("admin rights = %v, signed in at %v", admin, at)
	}
	id := ""
	for _, c := range decode[struct{ Tokens []CliToken }](t, call(s, http.MethodGet, "/api/me/cli-tokens", carol)).Tokens {
		if slices.Contains(c.Scopes, "mcp:admin") {
			if id = c.Id.String(); c.Kind != CliTokenKind(clitoken.Key) || c.AdminUntil == nil || time.Until(*c.AdminUntil) < 7*time.Hour {
				t.Errorf("listed as %+v", c)
			}
		}
	}
	// A session of eight hours is over, so are the rights.
	if _, err := pool.Exec(t.Context(), "UPDATE cli_tokens SET authenticated_at = now() - interval '9 hours'"); err != nil {
		t.Fatal(err)
	}
	if admin, _ := session(key); admin {
		t.Error("admin rights outlive an admin's session")
	}
	if rec := call(s, http.MethodPost, "/api/me/cli-tokens/"+id+"/confirm", carol); rec.Code != http.StatusNoContent {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body)
	}
	if admin, _ := session(key); !admin {
		t.Error("confirming did not bring the admin rights back")
	}
	// Another company sign-in does not vouch for the old one's people.
	if _, err := pool.Exec(t.Context(), "UPDATE cli_tokens SET auth_provider = 'github'"); err != nil {
		t.Fatal(err)
	}
	if admin, _ := session(key); admin {
		t.Error("admin rights without the company sign-in")
	}
}
