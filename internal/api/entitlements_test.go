package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestEveryoneSignedInReadsTheirOwnEntitlements(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave") // no role: entitlements need none
	if rec := send(s, http.MethodGet, "/api/entitlements", ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d, want 401", rec.Code)
	}
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant', '{"igloos.cores": 8}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Small', 'grant', '{"igloos.cores": 4}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodGet, "/api/entitlements", "", dave)
	got := decode[Entitlements](t, rec)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body)
	}
	var cores *Entitlement
	for i, f := range got.Fields {
		if i > 0 && got.Fields[i-1].Key >= f.Key {
			t.Errorf("fields not in key order: %s before %s", got.Fields[i-1].Key, f.Key)
		}
		if f.Key == "igloos.cores" {
			cores = &got.Fields[i]
		}
	}
	if cores == nil || cores.Value != 8.0 {
		t.Fatalf("igloos.cores = %+v, want 8", cores)
	}
	small := cores.Steps[len(cores.Steps)-1]
	if *small.Policy != "Small" || small.Changed || small.Value != 4.0 {
		t.Errorf("last step = %+v, want Small offering 4 and changing nothing", small)
	}
	last := cores.Steps[len(cores.Steps)-2]
	if last.Layer != EntitlementStepLayerGrant || !last.Changed || *last.Policy != "Developers" || *last.Group != "Everyone" || *last.Version != 1 || last.PolicyId == nil || last.GroupId == nil {
		t.Errorf("deciding step = %+v, want the Developers grant through Everyone, version 1", last)
	}
	if first := cores.Steps[0]; first.Layer != EntitlementStepLayerDefault || first.Policy != nil {
		t.Errorf("first step = %+v, want the default, naming no policy", first)
	}
}

func TestTheDialogChecksSettingsAgainstTheEntitlement(t *testing.T) {
	s, pool := authServer(t)
	dave := signIn(t, s, "microsoft", "dave")
	const path = "/api/igloos/validate-settings"
	if rec := send(s, http.MethodPost, path, `{"settings":{}}`); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d, want 401", rec.Code)
	}
	if rec := send(s, http.MethodPost, path, `{}`, dave); rec.Code != http.StatusBadRequest {
		t.Errorf("no settings = %d %s, want 400", rec.Code, rec.Body)
	}
	many := make([]string, 201)
	for i := range many {
		many[i] = fmt.Sprintf(`"k%d": 1`, i)
	}
	if rec := send(s, http.MethodPost, path, `{"settings":{`+strings.Join(many, ",")+`}}`, dave); rec.Code != http.StatusBadRequest {
		t.Errorf("201 settings = %d, want 400", rec.Code)
	}
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Developers', 'grant', '{"igloos.cores": 4}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, path, `{"settings":{"igloos.cores": 8, "nope": true}}`, dave)
	got := decode[SettingsChecked](t, rec)
	if rec.Code != http.StatusOK || got.Settings["igloos.cores"] != 4.0 || got.Settings["igloos.memory_mb"] != 0.0 {
		t.Fatalf("POST = %d %s, want cores held to 4 and memory, left out, at its entitlement 0", rec.Code, rec.Body)
	}
	if len(got.Violations) != 2 || got.Violations[0].Field != "igloos.cores" || got.Violations[0].Code != NotEntitled || got.Violations[0].Allowed != 4.0 ||
		got.Violations[1].Field != "nope" || got.Violations[1].Code != Unknown || got.Violations[1].Allowed != nil {
		t.Errorf("violations = %+v, want cores not entitled (allowed 4) and nope unknown", got.Violations)
	}
	if _, ok := got.Settings["nope"]; ok {
		t.Error("an unknown setting came back")
	}
}
