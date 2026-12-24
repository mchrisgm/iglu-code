package scim

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http/httptest"
	"net/netip"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

const issuer = "https://firm.okta.com"

// values are settings by key. Those the database reads itself are stored too.
type values map[string]any

func (v values) Decode(key string, into any) error {
	raw, err := json.Marshal(v[key])
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

type fixture struct {
	*Service
	t      *testing.T
	pool   *pgxpool.Pool
	people *identity.Service
	set    values
	now    time.Time
	from   string
	secret string
	admin  string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, pool: pool, now: time.Now().UTC().Truncate(time.Second), from: "203.0.113.7", secret: "the-token", set: values{
		"identity.scim_match": "external_id", "identity.scim_silent_hours": 72, "identity.scim_deleted_record_days": 30,
		"identity.scim_mass_alert": 10, "identity.scim_required": false}}
	f.Service = New(pool, audit.New(pool, keys), f.set)
	f.Issuer, f.Base = func() string { return issuer }, "https://iglu.firm.example"
	f.Now = func() time.Time { return f.now }
	f.ClientIP = func(context.Context) netip.Addr { return netip.MustParseAddr(f.from) }
	f.people = identity.New(pool, keys, func() (time.Duration, time.Duration) { return 12 * time.Hour, time.Hour })
	f.people.SignedIn, f.people.Admit = f.SignedIn, f.Admit
	f.setting("identity.scim_enabled", true)
	f.setting("identity.company_provider", "oidc")
	f.setting("identity.oidc_groups_source", "scim")
	f.admin = f.signIn("admin", "admin@firm.example")
	f.token(f.secret)
	return f
}

// setting stores a setting that SQL reads.
func (f *fixture) setting(key string, value any) {
	f.t.Helper()
	f.set[key] = value
	raw, err := json.Marshal(value)
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO settings (key, value_json) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value_json = excluded.value_json`, key, raw)
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.t.Context(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) token(secret string, from ...string) Token {
	f.t.Helper()
	sum := sha256.Sum256([]byte(secret))
	made, err := f.AddToken(f.t.Context(), f.admin, NewToken{Label: "Okta " + secret, SHA256: hex.EncodeToString(sum[:]), Days: 365, Addresses: from})
	if err != nil {
		f.t.Fatal(err)
	}
	return made
}

func profile(sub, login string) identity.Profile {
	return identity.Profile{Provider: identity.OIDC, Subject: identity.OIDCSubject(issuer, sub), Login: login, DisplayName: login, Email: login, AuthenticatedAt: time.Now()}
}

// signIn signs somebody in with their OIDC account, and returns who they are.
func (f *fixture) signIn(sub, login string) string {
	f.t.Helper()
	cookie, err := f.people.SignIn(f.t.Context(), profile(sub, login), identity.Client{UserAgent: "Firefox"})
	if err != nil {
		f.t.Fatal(err)
	}
	session, err := f.people.Session(f.t.Context(), cookie)
	if err != nil {
		f.t.Fatal(err)
	}
	return session.UserID
}

// ask sends a request as the provider would, and returns what came back.
func (f *fixture) ask(status int, method, path, body string) map[string]any {
	f.t.Helper()
	r := httptest.NewRequestWithContext(f.t.Context(), method, Prefix+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+f.secret)
	w := httptest.NewRecorder()
	f.ServeHTTP(w, r)
	if w.Code != status {
		f.t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, status)
	}
	if w.Body.Len() == 0 {
		return nil
	}
	if got := w.Header().Get("Content-Type"); got != contentType {
		f.t.Errorf("%s %s content type = %q", method, path, got)
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

func (f *fixture) person(sub, userName string, more ...string) string {
	f.t.Helper()
	return f.ask(201, "POST", "/Users", fmt.Sprintf(`{"userName":%q,"externalId":%q%s}`, userName, sub, strings.Join(more, "")))["id"].(string)
}

func (f *fixture) group(name string, members ...string) string {
	f.t.Helper()
	refs := []string{}
	for _, m := range members {
		refs = append(refs, fmt.Sprintf(`{"value":%q}`, m))
	}
	return f.ask(201, "POST", "/Groups", fmt.Sprintf(`{"displayName":%q,"members":[%s]}`, name, strings.Join(refs, ",")))["id"].(string)
}

// groupsOf are the groups that count for an account, by ID.
func (f *fixture) groupsOf(sub string) map[string]string {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `SELECT group_id, name FROM external_groups WHERE provider = 'oidc' AND subject = $1`, identity.OIDCSubject(issuer, sub))
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			f.t.Fatal(err)
		}
		out[id] = name
	}
	return out
}

func (f *fixture) count(sql string, args ...any) (n int) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.t.Context(), sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

// holds checks that got has everything want has, at every depth.
func holds(got, want any) bool {
	switch want := want.(type) {
	case map[string]any:
		object, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for key, v := range want {
			if !holds(object[key], v) {
				return false
			}
		}
		return true
	case []any:
		values, ok := got.([]any)
		return ok && len(values) == len(want) && !slices.ContainsFunc(want, func(v any) bool {
			return !slices.ContainsFunc(values, func(g any) bool { return holds(g, v) })
		})
	}
	return reflect.DeepEqual(got, want)
}

func object(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The requests of Okta's guide, in its order, with the answers it documents
// (extension spec §41.3, criterion 11):
// https://developer.okta.com/docs/api/openapi/okta-scim/guides/scim-20/
func TestTheRequestsInOktasGuide(t *testing.T) {
	f := newFixture(t)
	list := func(total int) string {
		return fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:ListResponse"],"totalResults":%d,"startIndex":1}`, total)
	}
	expect := func(got map[string]any, want string) {
		t.Helper()
		if !holds(got, object(t, want)) {
			t.Fatalf("answer = %v\nwant %s", got, want)
		}
	}
	// Saving the configuration.
	expect(f.ask(200, "GET", "/Users?startIndex=1&count=2", ""), list(0))
	expect(f.ask(200, "GET", "/Groups?startIndex=1&count=100", ""), list(0))
	// A user is assigned to the integration.
	expect(f.ask(200, "GET", "/Users?filter=userName%20eq%20%22test.user%40okta.local%22&startIndex=1&count=100", ""),
		`{"schemas":["urn:ietf:params:scim:api:messages:2.0:ListResponse"],"totalResults":0,"startIndex":1,"itemsPerPage":0,"Resources":[]}`)
	const create = `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"test.user@okta.local","name":{"givenName":"Test","familyName":"User"},
		"emails":[{"primary":true,"value":"test.user@okta.local","type":"work"}],"displayName":"Test User","locale":"en-US","externalId":"00ujl29u0le5T6Aj10h7","groups":[],"password":"1mz050nq","active":true}`
	const kept = `{"userName":"test.user@okta.local","name":{"givenName":"Test","familyName":"User"},"emails":[{"primary":true,"value":"test.user@okta.local","type":"work"}],
		"displayName":"Test User","externalId":"00ujl29u0le5T6Aj10h7","active":true,"groups":[],"meta":{"resourceType":"User"}}`
	made := f.ask(201, "POST", "/Users", create)
	expect(made, kept)
	if _, there := made["password"]; there || strings.Contains(f.dump(), "1mz050nq") {
		t.Error("the placeholder password was kept")
	}
	id := made["id"].(string)
	expect(f.ask(409, "POST", "/Users", create), `{"schemas":["urn:ietf:params:scim:api:messages:2.0:Error"],"status":"409","scimType":"uniqueness"}`)
	expect(f.ask(200, "GET", "/Users?filter=userName%20eq%20%22TEST.user%40okta.local%22&startIndex=1&count=100", ""), list(1))
	expect(f.ask(200, "GET", "/Users/"+id, ""), kept)
	// A profile changes. Okta sends back what it read.
	expect(f.ask(200, "PUT", "/Users/"+id, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"id":"`+id+`","userName":"test.user@okta.local",
		"name":{"givenName":"Another","middleName":"Excited","familyName":"User"},"emails":[{"primary":true,"value":"test.user@okta.local","type":"work","display":"test.user@okta.local"}],
		"active":true,"groups":[],"meta":{"resourceType":"User"}}`),
		`{"id":"`+id+`","name":{"givenName":"Another","familyName":"User"},"externalId":"00ujl29u0le5T6Aj10h7","active":true}`)
	expect(f.ask(200, "PATCH", "/Users/"+id, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":false}}]}`),
		`{"id":"`+id+`","active":false,"name":{"givenName":"Another"}}`)

	// Groups.
	group := f.ask(201, "POST", "/Groups", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"Test SCIMv2","members":[]}`)
	expect(group, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"Test SCIMv2","members":[],"meta":{"resourceType":"Group"}}`)
	g := "/Groups/" + group["id"].(string)
	expect(f.ask(200, "GET", "/Groups?filter=displayName%20eq%20%22Test%20SCIMv2%22&startIndex=1&count=100", ""), list(1))
	expect(f.ask(200, "GET", g, ""), `{"displayName":"Test SCIMv2","members":[]}`)
	expect(f.ask(200, "PATCH", g, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"id":"`+group["id"].(string)+`","displayName":"Test SCIMv20"}}]}`),
		`{"displayName":"Test SCIMv20"}`)
	other := f.person("other", "other@okta.local")
	f.ask(200, "PATCH", g, `{"Operations":[{"op":"add","path":"members","value":[{"value":"`+other+`","display":"other"}]}]}`)
	expect(f.ask(200, "PATCH", g, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"remove","path":"members[value eq \"`+other+`\"]"},
		{"op":"add","path":"members","value":[{"value":"`+id+`","display":"test.user@okta.local"}]}]}`), `{"members":[{"value":"`+id+`"}]}`)
	expect(f.ask(200, "PATCH", g, `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"members","value":[{"value":"`+id+`"},{"value":"`+other+`"}]}]}`),
		`{"members":[{"value":"`+id+`"},{"value":"`+other+`"}]}`)
	expect(f.ask(200, "PUT", g, `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"Test SCIMv2","members":[{"value":"`+id+`","display":"test.user@okta.local"}]}`),
		`{"displayName":"Test SCIMv2","members":[{"value":"`+id+`"}]}`)
	f.ask(204, "DELETE", g, "")
	f.ask(404, "GET", g, "")
}

// dump is everything the directory and the audit log hold, as text.
func (f *fixture) dump() string {
	f.t.Helper()
	var out string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT coalesce((SELECT string_agg(p::text, E'\n') FROM scim_people p), '') || coalesce((SELECT string_agg(g::text, E'\n') FROM scim_groups g), '')
		|| coalesce((SELECT string_agg(e.what, E'\n') FROM scim_errors e), '') || coalesce((SELECT string_agg(a.details_json::text, E'\n') FROM audit_events a), '')`).Scan(&out); err != nil {
		f.t.Fatal(err)
	}
	return out
}

// What JumpCloud says it does when the integration is switched on: a person
// and a group are made, read, changed and deleted, and the same name comes
// again the next time (https://jumpcloud.com/support/integrate-with-custom-scim-server).
func TestJumpCloudsActivationTwice(t *testing.T) {
	f := newFixture(t)
	for range 2 {
		f.ask(200, "GET", "/Users", "")
		if got := f.ask(200, "GET", "/Users?filter=emails.value%20eq%20%22test@firm.example%22", ""); got["totalResults"] != 0.0 {
			t.Fatalf("found %v before the test user was made", got)
		}
		id := f.ask(201, "POST", "/Users", `{"userName":"test@firm.example","emails":[{"value":"test@firm.example","type":"work","primary":true}],"active":true}`)["id"].(string)
		if got := f.ask(200, "GET", "/Users?filter=emails.value%20eq%20%22test@firm.example%22", ""); got["totalResults"] != 1.0 {
			t.Fatalf("the test user is not found by email: %v", got)
		}
		f.ask(200, "GET", "/Users/"+id, "")
		f.ask(200, "PUT", "/Users/"+id, `{"userName":"test@firm.example","name":{"givenName":"Changed"},"active":true}`)
		g := f.group("Test group")
		f.ask(200, "GET", "/Groups/"+g, "")
		f.ask(200, "PATCH", "/Groups/"+g, `{"Operations":[{"op":"add","path":"members","value":[{"value":"`+id+`"}]}]}`)
		f.ask(204, "DELETE", "/Groups/"+g, "")
		f.ask(204, "DELETE", "/Users/"+id, "")
		f.ask(404, "GET", "/Users/"+id, "")
	}
}

func TestEveryWayToSayTheSameThing(t *testing.T) {
	f := newFixture(t)
	id := f.person("sub-1", "ann@firm.example")
	const ent = "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"
	for _, c := range []struct{ operations, want string }{
		{`{"op":"Replace","path":"active","value":"False"}`, `{"active":false}`},
		{`{"op":"replace","value":{"ACTIVE":"true"}}`, `{"active":true}`},
		{`{"op":"add","path":"name.givenName","value":"Ann"},{"op":"add","path":"name.familyName","value":"Ash"}`, `{"name":{"givenName":"Ann","familyName":"Ash"}}`},
		{`{"op":"replace","value":{"name.givenName":"Anna","title":"Analyst"}}`, `{"name":{"givenName":"Anna","familyName":"Ash"},"title":"Analyst"}`},
		{`{"op":"replace","path":"emails[type eq \"work\"].value","value":"ann@firm.example"}`, `{"emails":[{"value":"ann@firm.example"}]}`},
		{`{"op":"replace","path":"emails[type eq \"home\"].value","value":"ann@home.example"}`, `{"emails":[{"value":"ann@firm.example"}]}`},
		{`{"op":"replace","path":"emails","value":[{"value":"a@home.example","type":"home","primary":true},{"value":"b@firm.example","type":"work"}]}`, `{"emails":[{"value":"b@firm.example"}]}`},
		{`{"op":"add","path":"` + ent + `:department","value":"Research"}`, `{"` + ent + `":{"department":"Research"}}`},
		{`{"op":"replace","value":{"` + ent + `":{"costCenter":"CC-1","manager":{"value":"boss"}}}}`, `{"` + ent + `":{"department":"Research","costCenter":"CC-1","manager":{"value":"boss"}}}`},
		{`{"op":"replace","path":"` + ent + `:manager","value":"another"}`, `{"` + ent + `":{"manager":{"value":"another"}}}`},
		{`{"op":"replace","path":"nickName","value":"Annie"},{"op":"add","path":"password","value":"hunter2"}`, `{"userName":"ann@firm.example"}`},
	} {
		if got := f.ask(200, "PATCH", "/Users/"+id, `{"Operations":[`+c.operations+`]}`); !holds(got, object(t, c.want)) {
			t.Errorf("after %s\n%v\nwant %s", c.operations, got, c.want)
		}
	}
	got := f.ask(200, "PATCH", "/Users/"+id, `{"Operations":[{"op":"remove","path":"title"},{"op":"remove","path":"emails"},{"op":"remove","path":"`+ent+`:manager"}]}`)
	if got["title"] != nil || got["emails"] != nil || got[ent].(map[string]any)["manager"] != nil {
		t.Errorf("removed attributes are still there: %v", got)
	}
	// A full record clears what it leaves out, but for whose it is and whether they left.
	f.ask(200, "PATCH", "/Users/"+id, `{"Operations":[{"op":"replace","value":{"active":false}}]}`)
	if got := f.ask(200, "PUT", "/Users/"+id, `{"userName":"ann@firm.example"}`); got["active"] != false || got["externalId"] != "sub-1" || got[ent] != nil {
		t.Errorf("after a PUT of the user name alone: %v", got)
	}
}

func TestWhatIsRefused(t *testing.T) {
	f := newFixture(t)
	id := f.person("sub-1", "ann@firm.example")
	g := f.group("Analysts", id)
	inner := f.group("Inner")
	long := strings.Repeat("x", 256)
	for _, c := range []struct {
		status             int
		method, path, body string
		scimType           string
	}{
		{400, "POST", "/Users", `{"displayName":"No name"}`, "invalidValue"},
		{400, "POST", "/Users", `[]`, "invalidSyntax"},
		{400, "POST", "/Users", `{`, "invalidSyntax"},
		{400, "POST", "/Users", `{"userName":"` + long + `"}`, "invalidValue"},
		{400, "POST", "/Users", `{"userName":"a\u0000b"}`, "invalidValue"},
		{400, "POST", "/Users", `{"userName":7}`, "invalidValue"},
		{409, "POST", "/Users", `{"userName":"ANN@firm.example"}`, "uniqueness"},
		{409, "POST", "/Users", `{"userName":"other","externalId":"sub-1"}`, "uniqueness"},
		{400, "PATCH", "/Users/" + id, `{"Operations":[{"op":"replace","path":"active","value":"perhaps"}]}`, "invalidValue"},
		{400, "PATCH", "/Users/" + id, `{"Operations":[{"op":"remove"}]}`, "noTarget"},
		{400, "PATCH", "/Users/" + id, `{"Operations":[{"op":"replace","path":"userName","value":""}]}`, "invalidValue"},
		{400, "PATCH", "/Users/" + id, `{"Operations":[]}`, "invalidSyntax"},
		{400, "GET", "/Users?filter=userName%20sw%20%22a%22", "", "invalidFilter"},
		{400, "GET", "/Users?filter=password%20eq%20%22a%22", "", "invalidFilter"},
		{400, "GET", "/Users?count=many", "", "invalidValue"},
		{404, "GET", "/Users/not-an-id", "", ""},
		{404, "PATCH", "/Users/" + g, `{"Operations":[{"op":"replace","value":{"active":false}}]}`, ""},
		{404, "DELETE", "/Groups/" + id, "", ""},
		{404, "GET", "/Me", "", ""},
		{404, "POST", "/Bulk", `{}`, ""},
		{400, "POST", "/Groups", `{}`, "invalidValue"},
		{400, "PATCH", "/Groups/" + g, `{"Operations":[{"op":"add","path":"members","value":[{"value":"` + inner + `"}]}]}`, "invalidValue"},
		{400, "PATCH", "/Groups/" + g, `{"Operations":[{"op":"add","path":"members","value":[{"value":"` + inner + `","type":"Group"}]}]}`, "invalidValue"},
		{400, "PATCH", "/Groups/" + g, `{"Operations":[{"op":"add","path":"members","value":[{"value":"89bb1940-b905-4575-9e7f-6f887cfb368e"}]}]}`, "invalidValue"},
	} {
		got := f.ask(c.status, c.method, c.path, c.body)
		kind, _ := got["scimType"].(string)
		if kind != c.scimType || got["status"] != fmt.Sprint(c.status) || got["detail"] == "" {
			t.Errorf("%s %s %s = %v, want scimType %q", c.method, c.path, c.body, got, c.scimType)
		}
	}
	if got := f.ask(200, "GET", "/Groups/"+g, ""); len(got["members"].([]any)) != 1 {
		t.Errorf("a refused change left something behind: %v", got)
	}
	f.ask(413, "POST", "/Users", `{"userName":"big","nickName":"`+strings.Repeat("x", maxBody)+`"}`)

	health, err := f.Health(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(health.Errors) != 10 {
		t.Errorf("%d errors are kept, want the ten newest", len(health.Errors))
	}
	if text := f.dump(); strings.Contains(text, "perhaps") || strings.Contains(text, "hunter2") {
		t.Error("an error repeats what was sent")
	}
}

func TestPagesAreWholeAndInOneOrder(t *testing.T) {
	f := newFixture(t)
	want := []string{}
	for i := range 5 {
		want = append(want, f.person(fmt.Sprint("sub-", i), fmt.Sprintf("p%d@firm.example", i)))
	}
	slices.Sort(want)
	got := []string{}
	for start := 1; start <= 5; start += 2 {
		page := f.ask(200, "GET", fmt.Sprintf("/Users?startIndex=%d&count=2", start), "")
		if page["totalResults"] != 5.0 || page["startIndex"] != float64(start) {
			t.Fatalf("page = %v", page)
		}
		for _, r := range page["Resources"].([]any) {
			got = append(got, r.(map[string]any)["id"].(string))
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("pages held %v, want each of %v once", got, want)
	}
	if none := f.ask(200, "GET", "/Users?count=0", ""); none["totalResults"] != 5.0 || len(none["Resources"].([]any)) != 0 {
		t.Errorf("count=0 gave %v", none)
	}
	g := f.group("Everyone", want...)
	if got := f.ask(200, "GET", "/Groups/"+g+"?excludedAttributes=members", ""); got["members"] != nil {
		t.Errorf("members came although they were excluded: %v", got)
	}
}

func TestATokenOpensTheDirectoryAndNothingElseDoes(t *testing.T) {
	f := newFixture(t)
	f.ask(200, "GET", "/ServiceProviderConfig", "")
	f.ask(200, "GET", "/ResourceTypes", "")
	f.ask(200, "GET", "/Schemas", "")
	refused := func() {
		t.Helper()
		if got := f.ask(401, "GET", "/ServiceProviderConfig", ""); got["detail"] != nil {
			t.Errorf("a refused token is told why: %v", got)
		}
	}
	good := f.secret
	f.secret = "another"
	refused()
	f.secret = ""
	refused()

	// Two at a time, so that one can take the place of the other.
	f.secret = "second"
	second := f.token(f.secret, "198.51.100.4", "203.0.113.0/24")
	if !slices.Equal(second.Addresses, []string{"198.51.100.4/32", "203.0.113.0/24"}) {
		t.Errorf("addresses = %v", second.Addresses)
	}
	f.ask(200, "GET", "/Users", "")
	f.from = "::ffff:203.0.113.200"
	f.ask(200, "GET", "/Users", "")
	f.from = "192.0.2.1"
	refused()
	sum := sha256.Sum256([]byte("third"))
	if _, err := f.AddToken(t.Context(), f.admin, NewToken{Label: "third", SHA256: hex.EncodeToString(sum[:]), Days: 1}); err == nil {
		t.Error("a third token was made while two are good")
	}

	f.from, f.secret = "203.0.113.7", good
	tokens, err := f.Tokens(t.Context())
	if err != nil || len(tokens) != 2 || tokens[0].CreatedBy != "admin@firm.example" {
		t.Fatalf("tokens = %+v, %v", tokens, err)
	}
	for _, one := range tokens {
		if one.ID != second.ID {
			if label, err := f.RevokeToken(t.Context(), one.ID); err != nil || label != "Okta the-token" {
				t.Fatalf("revoke = %q, %v", label, err)
			}
			if _, err := f.RevokeToken(t.Context(), one.ID); err == nil {
				t.Error("a token was revoked twice")
			}
		}
	}
	refused()
	f.secret = "second"
	f.ask(200, "GET", "/Users", "")
	f.now = f.now.AddDate(0, 0, 365)
	refused()
	f.now = f.now.AddDate(0, 0, -365)

	// Another provider: this token was made for the one before.
	f.Issuer = func() string { return "https://other.example" }
	refused()
	f.Issuer = func() string { return issuer }
	f.setting("identity.scim_enabled", false)
	f.ask(404, "GET", "/Users", "")
}

func TestTokensThatCannotBeMade(t *testing.T) {
	f := newFixture(t)
	good := strings.Repeat("ab", 32)
	for _, n := range []NewToken{
		{Label: "a", SHA256: "ab", Days: 1}, {Label: "a", SHA256: strings.Repeat("zz", 32), Days: 1},
		{Label: " ", SHA256: good, Days: 1}, {Label: strings.Repeat("x", 101), SHA256: good, Days: 1},
		{Label: "a", SHA256: good, Days: 0}, {Label: "a", SHA256: good, Days: 366},
		{Label: "a", SHA256: good, Days: 1, Addresses: []string{"firm.example"}},
	} {
		if _, err := f.AddToken(t.Context(), f.admin, n); err == nil {
			t.Errorf("made a token of %+v", n)
		}
	}
	f.Issuer = func() string { return "" }
	if _, err := f.AddToken(t.Context(), f.admin, NewToken{Label: "a", SHA256: good, Days: 1}); err == nil {
		t.Error("made a token without a provider to make it for")
	}
}

func TestGroupsCountForTheAccountOfTheRecord(t *testing.T) {
	f := newFixture(t)
	f.signIn("sub-ann", "ann@firm.example")
	ann := f.person("sub-ann", "ann@firm.example")
	ben := f.person("sub-ben", "ben@firm.example") // has never signed in
	analysts := f.group("Analysts", ann, ben)
	if got := f.groupsOf("sub-ann"); !maps.Equal(got, map[string]string{analysts: "Analysts"}) {
		t.Fatalf("Ann's groups = %v", got)
	}
	// Ben gets his at his first sign-in.
	f.signIn("sub-ben", "ben@firm.example")
	if got := f.groupsOf("sub-ben"); !maps.Equal(got, map[string]string{analysts: "Analysts"}) {
		t.Fatalf("Ben's groups = %v", got)
	}
	// A renamed group stays the same one, and a new one with its old name is another (criterion 8).
	f.ask(200, "PATCH", "/Groups/"+analysts, `{"Operations":[{"op":"replace","value":{"displayName":"Research"}}]}`)
	second := f.group("Analysts", ann)
	if got := f.groupsOf("sub-ann"); !maps.Equal(got, map[string]string{analysts: "Research", second: "Analysts"}) || second == analysts {
		t.Fatalf("Ann's groups = %v", got)
	}
	// What the token says of groups does not count while they come from here.
	claims := profile("sub-ann", "ann@firm.example")
	claims.Groups = []identity.ExternalGroup{{ID: "admins", Name: "admins"}}
	if _, err := f.people.SignIn(t.Context(), claims, identity.Client{}); err != nil {
		t.Fatal(err)
	}
	if got := f.groupsOf("sub-ann"); len(got) != 2 {
		t.Fatalf("Ann's groups after a sign-in with others = %v", got)
	}
	f.ask(200, "PATCH", "/Groups/"+analysts, `{"Operations":[{"op":"remove","path":"members","value":[{"value":"`+ann+`"}]}]}`)
	f.ask(204, "DELETE", "/Groups/"+second, "")
	if got := f.groupsOf("sub-ann"); len(got) != 0 {
		t.Fatalf("Ann's groups after leaving them = %v", got)
	}
	// Somebody who is not active, or whom the provider deleted, holds none.
	f.ask(200, "PATCH", "/Users/"+ben, `{"Operations":[{"op":"replace","value":{"active":false}}]}`)
	if got := f.groupsOf("sub-ben"); len(got) != 0 {
		t.Fatalf("Ben's groups while he is not active = %v", got)
	}
	f.ask(200, "PATCH", "/Users/"+ben, `{"Operations":[{"op":"replace","value":{"active":true}}]}`)
	if got := f.groupsOf("sub-ben"); len(got) != 1 {
		t.Fatalf("Ben's groups once he is active again = %v", got)
	}
	f.ask(204, "DELETE", "/Users/"+ben, "")
	if got := f.groupsOf("sub-ben"); len(got) != 0 {
		t.Fatalf("Ben's groups after his record went = %v", got)
	}
}

func TestTheSourceOfGroupsCanChange(t *testing.T) {
	f := newFixture(t)
	f.setting("identity.oidc_groups_source", "claim")
	claims := profile("sub-ann", "ann@firm.example")
	claims.Groups = []identity.ExternalGroup{{ID: "Everyone", Name: "Everyone"}}
	if _, err := f.people.SignIn(t.Context(), claims, identity.Client{}); err != nil {
		t.Fatal(err)
	}
	ann := f.person("sub-ann", "ann@firm.example")
	analysts := f.group("Analysts", ann)
	if err := f.Tend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.groupsOf("sub-ann"); !maps.Equal(got, map[string]string{"Everyone": "Everyone"}) {
		t.Fatalf("groups while the token gives them = %v", got)
	}
	f.setting("identity.oidc_groups_source", "scim")
	if err := f.Tend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.groupsOf("sub-ann"); !maps.Equal(got, map[string]string{analysts: "Analysts"}) {
		t.Fatalf("groups while SCIM gives them = %v", got)
	}
}

// Nobody inherits an account (criterion 9), and a record goes with one account.
func TestARecordIsBoundForGood(t *testing.T) {
	f := newFixture(t)
	subject := func(record string) (s string) {
		t.Helper()
		if err := f.pool.QueryRow(t.Context(), `SELECT coalesce(subject, '') FROM scim_people WHERE id = $1`, record).Scan(&s); err != nil {
			t.Fatal(err)
		}
		_, sub := identity.SplitOIDCSubject(s)
		return sub
	}
	f.set["identity.scim_match"] = "user_name"
	f.signIn("sub-old", "j.smith")
	record := f.person("", "J.Smith")
	if got := subject(record); got != "" {
		t.Fatalf("a user name alone bound the record to %q, although nobody has just signed in", got)
	}
	f.signIn("sub-old", "j.smith")
	if got := subject(record); got != "sub-old" {
		t.Fatalf("the record is bound to %q", got)
	}
	// The user name moves on to somebody new: they get neither the record nor its account.
	f.signIn("sub-new", "j.smith")
	if got := subject(record); got != "sub-old" {
		t.Fatalf("a later account with the same name took the record: %q", got)
	}
	// The provider deletes the leaver's record and makes one for the new person.
	f.ask(204, "DELETE", "/Users/"+record, "")
	second := f.person("", "j.smith")
	if err := f.Tend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := subject(second); got != "" || second == record {
		t.Fatalf("the new record %s was bound to %q before its person signed in", second, got)
	}
	f.signIn("sub-new", "j.smith")
	if got := subject(second); got != "sub-new" {
		t.Fatalf("the new record is bound to %q", got)
	}

	// By external ID the same person gets the same record back.
	f.set["identity.scim_match"] = "external_id"
	f.signIn("sub-ann", "ann@firm.example")
	ann := f.person("sub-ann", "ann@firm.example")
	if got := subject(ann); got != "sub-ann" {
		t.Fatalf("Ann's record is bound to %q", got)
	}
	f.ask(204, "DELETE", "/Users/"+ann, "")
	if again := f.person("sub-ann", "ann.ash@firm.example"); again != ann {
		t.Errorf("Ann's record came back as %s, not %s", again, ann)
	}
	// An ID differs from another in upper and lower case.
	if got := subject(f.person("SUB-OLD", "case@firm.example")); got != "" {
		t.Errorf("SUB-OLD was bound to %q", got)
	}
}

func TestTheRecordSaysWhereSomebodyWorks(t *testing.T) {
	f := newFixture(t)
	claims := profile("sub-ann", "ann@firm.example")
	claims.Directory = &identity.Directory{Department: "From the token", JobTitle: "Token title"}
	if _, err := f.people.SignIn(t.Context(), claims, identity.Client{}); err != nil {
		t.Fatal(err)
	}
	place := func() (s string) {
		t.Helper()
		if err := f.pool.QueryRow(t.Context(), `SELECT concat_ws('/', department, job_title, cost_centre) FROM users u JOIN identities i ON i.user_id = u.id WHERE i.subject = $1`,
			identity.OIDCSubject(issuer, "sub-ann")).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	f.person("sub-ann", "ann@firm.example", `,"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User":{"department":"Research","costCenter":"CC-1"}`)
	if got := place(); got != "Research/Token title/CC-1" {
		t.Errorf("after the record came: %s", got)
	}
	if _, err := f.people.SignIn(t.Context(), claims, identity.Client{}); err != nil {
		t.Fatal(err)
	}
	if got := place(); got != "Research/Token title/CC-1" {
		t.Errorf("after the next sign-in: %s", got)
	}
	f.setting("identity.scim_enabled", false)
	if _, err := f.people.SignIn(t.Context(), claims, identity.Client{}); err != nil {
		t.Fatal(err)
	}
	if got := place(); got != "From the token/Token title" {
		t.Errorf("after a sign-in with SCIM off: %s", got)
	}
}

func TestRecordOfFindsWithoutBinding(t *testing.T) {
	f := newFixture(t)
	ann := f.person("sub-ann", "ann@firm.example")
	f.group("Analysts", ann)
	got, err := f.RecordOf(t.Context(), profile("sub-ann", "whoever"))
	if err != nil || got == nil || got.UserName != "ann@firm.example" || !got.Active || len(got.Groups) != 1 || got.Groups[0].Name != "Analysts" {
		t.Fatalf("record = %+v, %v", got, err)
	}
	if n := f.count(`SELECT count(*) FROM scim_people WHERE subject IS NOT NULL`); n != 0 {
		t.Error("a test sign-in bound the record")
	}
	if got, err := f.RecordOf(t.Context(), profile("sub-ben", "ann@firm.example")); err != nil || got != nil {
		t.Errorf("found %+v by the name, although the ID counts (%v)", got, err)
	}
	f.set["identity.scim_match"] = "user_name"
	if got, err := f.RecordOf(t.Context(), profile("sub-ben", "ANN@firm.example")); err != nil || got == nil {
		t.Errorf("found nothing by the name (%v)", err)
	}
}

func TestDeletedRecordsAreForgottenInTime(t *testing.T) {
	f := newFixture(t)
	f.ask(204, "DELETE", "/Users/"+f.person("sub-ann", "ann@firm.example"), "")
	f.now = f.now.AddDate(0, 0, 29)
	if err := f.Tend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT count(*) FROM scim_people`); n != 1 {
		t.Error("the record went early")
	}
	f.now = f.now.AddDate(0, 0, 2)
	if err := f.Tend(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT count(*) FROM scim_people`); n != 0 {
		t.Error("the record is still there")
	}
}

func TestAdminsHearOfSilenceAndOfAnOldToken(t *testing.T) {
	f := newFixture(t)
	f.Notices, f.Admins = notify.New(f.pool), func(context.Context) ([]string, error) { return []string{f.admin}, nil }
	heard := func(title string, want int) {
		t.Helper()
		for range 2 { // the pass runs every minute, and on every server
			if err := f.Tend(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if n := f.count(`SELECT count(*) FROM notifications WHERE title = $1`, title); n != want {
			t.Errorf("%q was sent %d times, want %d", title, n, want)
		}
	}
	const silence, expiry = "The identity provider sends nothing by SCIM", "A SCIM token expires soon"
	f.now = f.now.Add(71 * time.Hour)
	heard(silence, 0)
	f.ask(200, "GET", "/Users", "")
	f.now = f.now.Add(71 * time.Hour)
	heard(silence, 0)
	f.now = f.now.Add(2 * time.Hour)
	heard(silence, 1)
	if h, err := f.Health(t.Context()); err != nil || !h.Silent || h.LastRequest == nil {
		t.Errorf("health = %+v, %v", h, err)
	}
	f.ask(200, "GET", "/Users", "")
	f.now = f.now.Add(73 * time.Hour)
	heard(silence, 2)
	heard(expiry, 0)
	f.now = f.now.AddDate(0, 0, 330)
	heard(expiry, 1)
	f.setting("identity.scim_enabled", false)
	f.ask(404, "GET", "/Users", "")
	f.exec(`UPDATE scim_tokens SET last_used_at = $1`, f.now.Add(-100*time.Hour))
	heard(silence, 2)
}

func TestAnotherProviderStartsWithNothing(t *testing.T) {
	f := newFixture(t)
	f.group("Analysts", f.person("sub-ann", "ann@firm.example"))
	if other, _, err := f.Elsewhere(t.Context(), issuer); err != nil || other {
		t.Fatalf("elsewhere = %v, %v for the provider that is set", other, err)
	}
	other, records, err := f.Elsewhere(t.Context(), "https://other.example")
	if err != nil || !other || records != 2 {
		t.Fatalf("elsewhere = %v, %d, %v", other, records, err)
	}
	tx, err := f.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Forget(store.WithTx(t.Context(), tx)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.ask(401, "GET", "/Users", "")
	if n := f.count(`SELECT (SELECT count(*) FROM scim_people) + (SELECT count(*) FROM scim_groups) + (SELECT count(*) FROM scim_group_members) + (SELECT count(*) FROM scim_tokens)`); n != 0 {
		t.Errorf("%d rows of the old directory are left", n)
	}
}

// What changes is in the audit log, by ID and never with a person's name, and
// a push that says nothing new writes nothing.
func TestEveryChangeIsAudited(t *testing.T) {
	f := newFixture(t)
	f.signIn("sub-ann", "ann@firm.example")
	ann := f.person("sub-ann", "ann@firm.example", `,"displayName":"Ann Ash"`)
	g := f.group("Analysts", ann)
	f.ask(200, "PUT", "/Users/"+ann, `{"userName":"ann@firm.example","displayName":"Ann Ash","title":"Analyst"}`)
	f.ask(200, "PATCH", "/Groups/"+g, `{"Operations":[{"op":"replace","value":{"displayName":"Research"}}]}`)
	before := f.count(`SELECT count(*) FROM audit_events`)
	f.ask(200, "PUT", "/Users/"+ann, `{"userName":"ann@firm.example","displayName":"Ann Ash","title":"Analyst"}`)
	f.ask(200, "PUT", "/Groups/"+g, `{"displayName":"Research","members":[{"value":"`+ann+`"}]}`)
	if after := f.count(`SELECT count(*) FROM audit_events`); after != before {
		t.Errorf("a push without news wrote %d audit events", after-before)
	}
	f.ask(204, "DELETE", "/Groups/"+g, "")
	f.ask(204, "DELETE", "/Users/"+ann, "")
	rows, err := f.pool.Query(t.Context(), `SELECT action, target_id, details_json FROM audit_events WHERE action LIKE 'scim.%' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := []string{}
	for rows.Next() {
		var action, target string
		var details map[string]any
		if err := rows.Scan(&action, &target, &details); err != nil {
			t.Fatal(err)
		}
		got = append(got, action)
		if details["token_label"] != "Okta the-token" || details["from"] != "203.0.113.7" || target != ann && target != g {
			t.Errorf("%s %s: %v", action, target, details)
		}
	}
	want := []string{"scim.person.create", "scim.person.bind", "scim.group.create", "scim.person.change", "scim.group.change", "scim.group.delete", "scim.person.delete"}
	if !slices.Equal(got, want) {
		t.Errorf("audited %v, want %v", got, want)
	}
	if text := f.dump(); strings.Contains(strings.Split(text, "{")[1], "Ash") {
		t.Error("the audit log names the person")
	}
}

// The routes served are the ones api/openapi.yaml describes.
func TestRoutesMatchOpenAPI(t *testing.T) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	described := []string{}
	path := ""
	for line := range strings.Lines(string(raw)) {
		if m := regexp.MustCompile(`^  (/\S+):\s*$`).FindStringSubmatch(line); m != nil {
			path = m[1]
		}
		if m := regexp.MustCompile(`^    (get|put|post|patch|delete):\s*$`).FindStringSubmatch(line); m != nil && strings.HasPrefix(path, Prefix+"/") {
			described = append(described, strings.ToUpper(m[1])+" "+path)
		}
	}
	served := slices.Sorted(slices.Values(New(nil, nil, values{}).routes))
	slices.Sort(described)
	if !slices.Equal(served, described) {
		t.Errorf("served %v\ndescribed %v", served, described)
	}
}
