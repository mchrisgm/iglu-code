package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/identity"
)

// Every operation is offered, or kept from assistants for a reason, and one
// that is offered can be described.
func TestEveryOperationIsOfferedToAssistantsOrKept(t *testing.T) {
	offered := map[string]bool{}
	for _, op := range mcpOperations() {
		if offered[op.id] = true; keptOperations[op.id] != "" {
			continue
		}
		got, err := describeOperationTool(nil, t.Context(), identity.Session{AuthProvider: "microsoft"}, operationArgument{Operation: op.id})
		if err != nil {
			t.Fatalf("%s: %v", op.id, err)
		}
		text, err := json.Marshal(got)
		if err != nil || len(text) > maxOperationAnswer || op.summary == "" {
			t.Errorf("%s takes %d bytes to describe, %v", op.id, len(text), err)
		}
	}
	for id := range keptOperations {
		if !offered[id] {
			t.Errorf("%s is kept back, but is no operation that would be offered", id)
		}
	}
	for _, id := range []string{"createIgloo", "deleteIgloo", "duplicateIgloo", "shareIgloo", "offerTransfer", "acceptTransfer", "publishSite", "publishTemplate", "createIglooJob", "createAccessRequest", "changeSettings", "createGroup", "listAuditEvents"} {
		if !offered[id] {
			t.Errorf("%s is not offered", id)
		}
	}
	areas := map[string]bool{}
	for _, item := range apiSpec()["paths"].(map[string]any) {
		for _, o := range item.(map[string]any) {
			if op, is := o.(map[string]any); is && op["tags"] != nil {
				areas[op["tags"].([]any)[0].(string)] = true
			}
		}
	}
	for _, area := range keptAreas {
		if !areas[area] {
			t.Errorf("no operation is in %s", area)
		}
	}
}

func TestAnAssistantUsesTheRestOfIgluAsItsPerson(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	id := hostingIgloo(t, s, pool)
	everyone(t, s, pool, map[string]string{"ai.mcp": `"full"`, "ai.mcp_calls_per_minute": "600"})
	c := assistant(t, s, alice, "mcp", "mcp:work")

	type found struct {
		Areas      map[string]int
		Operations []struct{ Operation, Method string }
		Note       string
	}
	if got := did[found](t, c, "find_operations", nil); got.Areas["igloos"] == 0 || got.Areas["admin"] != 0 || got.Note == "" {
		t.Errorf("areas = %+v", got)
	}
	if got := did[found](t, c, "find_operations", map[string]any{"query": "transfer an igloo"}); !slices.ContainsFunc(got.Operations[:5], func(o struct{ Operation, Method string }) bool { return o.Operation == "offerTransfer" }) {
		t.Errorf("found = %+v", got.Operations)
	}
	about := did[struct {
		Path, Body, Answer map[string]any
		Changes            bool `json:"changes_something"`
	}](t, c, "describe_operation", map[string]any{"operation": "createIglooSite"})
	if fields, _ := about.Body["properties"].(map[string]any); fields["exposure"] == nil || about.Path["id"] == nil || !about.Changes || about.Answer == nil {
		t.Errorf("described = %+v", about)
	}

	// A read answers at once, and a change after its preview.
	type answered struct {
		Status int
		Answer Igloo
	}
	one := map[string]any{"operation": "getIgloo", "path": map[string]any{"id": id}}
	if got := did[answered](t, c, "call_operation", one); got.Status != http.StatusOK || got.Answer.Name != "risk" {
		t.Errorf("read = %+v", got)
	}
	site := map[string]any{"name": "curves", "type": "live_port", "port": 8501, "exposure": "iglu_users"}
	change := map[string]any{"operation": "createIglooSite", "path": map[string]any{"id": id}, "body": site}
	sites := func() int {
		return len(did[struct{ Own []any }](t, c, "list_sites", nil).Own)
	}
	preview := did[struct {
		Preview struct {
			Does  string
			About map[string]string
		}
		Token string `json:"preview_token"`
	}](t, c, "call_operation", change)
	if preview.Token == "" || preview.Preview.About["name"] != "risk" || sites() != 0 {
		t.Fatalf("preview = %+v", preview)
	}
	change["confirm"], change["preview_token"] = true, preview.Token
	if got := did[struct {
		Status int
		Answer Site
	}](t, c, "call_operation", change); got.Answer.Address != "https://curves.apps.firm.internal/" || sites() != 1 {
		t.Errorf("published = %+v", got)
	}

	// What it asked for wrongly it can put right.
	not(t, c, "call_operation", map[string]any{"operation": "getIgloo"}, "needs id in path")
	not(t, c, "call_operation", map[string]any{"operation": "getIgloo", "path": map[string]any{"id": id, "x": 1}}, "takes no x in path")
	not(t, c, "call_operation", map[string]any{"operation": "getIgloo", "path": map[string]any{"id": ".."}}, "cannot be the id")
	not(t, c, "call_operation", map[string]any{"operation": "getIgloo", "path": map[string]any{"id": id}, "body": map[string]any{}}, "takes no body")
	not(t, c, "call_operation", map[string]any{"operation": "dropEverything"}, "no operation")
	// What people do themselves, and what this assistant was not given.
	not(t, c, "call_operation", map[string]any{"operation": "createAssistantKey", "body": map[string]any{}}, "the person does it themselves")
	not(t, c, "call_operation", map[string]any{"operation": "listGroups"}, "administration")
	// Somebody else's igloo is not there.
	bob := assistant(t, s, signIn(t, s, "microsoft", "bob"), "mcp", "mcp:work")
	not(t, bob, "call_operation", one, "")

	var kept string
	if err := pool.QueryRow(t.Context(), "SELECT string_agg(details_json::text, ' ') FROM audit_events WHERE action = 'mcp.call'").Scan(&kept); err != nil || strings.Contains(kept, "iglu_users") || !strings.Contains(kept, `"body": "(72 bytes)"`) {
		t.Errorf("audited %s, %v", kept, err)
	}
	calls := decode[ListMyMcpCalls200JSONResponse](t, call(s, http.MethodGet, "/api/me/mcp-calls", alice)).Calls
	for _, one := range calls {
		if want := one.Tool == "call_operation" && one.Arguments["operation"] == "createIglooSite" && one.Result != "preview"; one.Action != want {
			t.Errorf("%s %v is shown as an action: %v", one.Tool, one.Arguments, one.Action)
		}
	}
	// The change itself is the person's.
	var by string
	if err := pool.QueryRow(t.Context(), "SELECT u.display_name || ' by ' || (e.details_json->>'client') FROM audit_events e JOIN users u ON u.id = e.actor_user_id WHERE e.action = 'site.create'").Scan(&by); err != nil || by != "Alice Adams by mcp" {
		t.Errorf("changed by %q, %v", by, err)
	}
}

func TestAnAssistantAdministersWithItsPersonsAccess(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	everyone(t, s, pool, map[string]string{"ai.mcp": `"full"`, "ai.mcp_calls_per_minute": "600"})
	c := assistant(t, s, carol, "mcp", "mcp:work", "mcp:admin")
	if got := did[struct{ Areas map[string]int }](t, c, "find_operations", nil); got.Areas["admin"] == 0 {
		t.Errorf("areas = %+v", got)
	}
	var owner string
	if err := pool.QueryRow(t.Context(), "SELECT id::text FROM users WHERE display_name = 'Carol Clark'").Scan(&owner); err != nil {
		t.Fatal(err)
	}
	made := func(name string) map[string]any {
		return map[string]any{"operation": "createGroup", "body": map[string]any{"name": name, "owners": []string{owner}}}
	}
	confirmed := func(args map[string]any) map[string]any {
		token := did[toolPreview](t, c, "call_operation", args).Token
		out := maps.Clone(args)
		out["confirm"], out["preview_token"] = true, token
		return out
	}
	if got := did[struct {
		Status int
		Answer Group
	}](t, c, "call_operation", confirmed(made("Assistants"))); got.Status != http.StatusCreated || got.Answer.Name != "Assistants" {
		t.Errorf("made = %+v", got)
	}
	not(t, c, "call_operation", confirmed(made("Assistants")), "name")
	// Iglu asks an admin to show who they are before a change like this.
	if _, err := pool.Exec(t.Context(), "UPDATE cli_tokens SET authenticated_at = now() - interval '1 hour'"); err != nil {
		t.Fatal(err)
	}
	not(t, c, "call_operation", confirmed(made("Later")), "choose Confirm admin access")
	if _, failed := used(t, c, "call_operation", map[string]any{"operation": "listGroups"}); failed {
		t.Error("reading as an admin needs a sign-in from the last minutes")
	}
}
