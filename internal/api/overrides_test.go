package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestUserOverridesAreReadAndChangedByThoseWhoMay(t *testing.T) {
	s, pool := authServer(t)
	erin := signIn(t, s, "microsoft", "erin")   // auditor: policies.read
	frank := signIn(t, s, "microsoft", "frank") // policy admin
	dave := signIn(t, s, "microsoft", "dave")
	ninaSession := signIn(t, s, "microsoft", "nina")
	nina := userID(t, pool, "Nina Nash")
	one := "/api/admin/overrides/" + nina
	end := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	body := fmt.Sprintf(`{"version":0,"reason":"Model training","expires_at":%q,"fields":{"igloos.cores":16}}`, end)

	if rec := send(s, http.MethodGet, "/api/admin/overrides", "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("list without a role = %d, want 403", rec.Code)
	}
	if rec := send(s, http.MethodPut, one, body, erin); rec.Code != http.StatusForbidden {
		t.Errorf("put with policies.read only = %d, want 403", rec.Code)
	}
	if rec := send(s, http.MethodGet, one, "", erin); rec.Code != http.StatusNotFound {
		t.Errorf("get before there is one = %d, want 404", rec.Code)
	}
	rec := send(s, http.MethodPut, one, body, frank)
	made := decode[UserOverride](t, rec)
	if rec.Code != http.StatusOK || made.User != "Nina Nash" || made.Fields["igloos.cores"] != 16.0 || !made.Active || made.UpdatedBy != "Frank Foster" ||
		made.ExpiresAt == nil || made.Version != 1 {
		t.Fatalf("put = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodGet, "/api/admin/overrides", "", erin)
	if got := decode[struct{ Overrides []UserOverride }](t, rec); rec.Code != http.StatusOK || len(got.Overrides) != 1 || got.Overrides[0].UserId != made.UserId {
		t.Errorf("list = %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct {
		name, method, path, body string
		status                   int
		code, field              string
	}{
		{"a second one", http.MethodPut, one, body, http.StatusConflict, "stale", ""},
		{"no reason", http.MethodPut, one, `{"version":1,"reason":"","fields":{"igloos.cores":2}}`, http.StatusUnprocessableEntity, "invalid", "reason"},
		{"a field an override cannot set", http.MethodPut, one, `{"version":1,"reason":"r","fields":{"identity.step_up_window":"5m"}}`, http.StatusUnprocessableEntity, "invalid_field", "identity.step_up_window"},
		{"nobody", http.MethodPut, "/api/admin/overrides/00000000-0000-4000-8000-000000000000", `{"version":0,"reason":"r","fields":{"igloos.cores":2}}`, http.StatusNotFound, "not_found", ""},
	} {
		rec := send(s, c.method, c.path, c.body, frank)
		e := decode[Error](t, rec)
		field := ""
		if e.Details != nil {
			field, _ = (*e.Details)["field"].(string)
		}
		if rec.Code != c.status || e.Error != c.code || field != c.field {
			t.Errorf("%s = %d %s, want %d %s on %q", c.name, rec.Code, rec.Body, c.status, c.code, c.field)
		}
	}
	// What Nina gets now comes from her override.
	rec = send(s, http.MethodGet, "/api/entitlements", "", ninaSession)
	found := false
	for _, f := range decode[Entitlements](t, rec).Fields {
		if f.Key == "igloos.cores" {
			found = true
			if last := f.Steps[len(f.Steps)-1]; f.Value != 16.0 || last.Layer != EntitlementStepLayerOverride || *last.Reason != "Model training" {
				t.Errorf("Nina's cores = %v from %+v, want 16 from her override", f.Value, last)
			}
		}
	}
	if !found {
		t.Error("no igloos.cores in Nina's entitlements")
	}
	if rec := send(s, http.MethodDelete, one, "", frank); rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, one, "", frank); rec.Code != http.StatusNotFound {
		t.Errorf("delete again = %d, want 404", rec.Code)
	}
}
