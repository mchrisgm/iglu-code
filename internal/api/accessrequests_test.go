package api

import (
	"net/http"
	"testing"
)

func TestAnAccessRequestIsMadeAndDecidedByWhoMay(t *testing.T) {
	s, pool := authServer(t)
	nina := signIn(t, s, "microsoft", "nina") // in no group: no owner can decide
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: access_requests.decide
	dave := signIn(t, s, "microsoft", "dave")
	hugo := signIn(t, s, "github", "hugo")

	for _, c := range []struct {
		name, body  string
		status      int
		code, field string
	}{
		{"a field no one can request", `{"field":"identity.step_up_window","value":"5m","justification":"j","days":3}`, http.StatusUnprocessableEntity, "invalid_field", "field"},
		{"no justification", `{"field":"igloos.cores","value":8,"justification":" ","days":3}`, http.StatusUnprocessableEntity, "invalid", "justification"},
		{"too many days", `{"field":"igloos.cores","value":8,"justification":"j","days":31}`, http.StatusUnprocessableEntity, "invalid", "days"},
	} {
		rec := send(s, http.MethodPost, "/api/me/access-requests", c.body, nina)
		e := decode[Error](t, rec)
		field := ""
		if e.Details != nil {
			field, _ = (*e.Details)["field"].(string)
		}
		if rec.Code != c.status || e.Error != c.code || field != c.field {
			t.Errorf("%s = %d %s, want %d %s on %q", c.name, rec.Code, rec.Body, c.status, c.code, c.field)
		}
	}
	rec := send(s, http.MethodPost, "/api/me/access-requests", `{"field":"igloos.cores","value":8,"justification":"Model training","days":3}`, nina)
	made := decode[AccessRequest](t, rec)
	if rec.Code != http.StatusCreated || made.Status != AccessRequestStatusPending || made.Value != 8.0 || made.Days != 3 {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/me/access-requests", `{"field":"igloos.cores","value":4,"justification":"again","days":1}`, nina); rec.Code != http.StatusConflict {
		t.Errorf("a second open request = %d, want 409", rec.Code)
	}
	queue := func(c *http.Cookie) []PendingAccessRequest {
		t.Helper()
		rec := send(s, http.MethodGet, "/api/access-requests", "", c)
		if rec.Code != http.StatusOK {
			t.Fatalf("queue = %d %s", rec.Code, rec.Body)
		}
		return decode[struct{ Requests []PendingAccessRequest }](t, rec).Requests
	}
	if got := queue(jane); len(got) != 1 || got[0].User != "Nina Nash" || !got[0].Escalated || got[0].Id != made.Id {
		t.Errorf("helpdesk queue = %+v", got)
	}
	for name, c := range map[string]*http.Cookie{"Dave": dave, "Nina": nina, "a GitHub session": hugo} {
		if got := queue(c); len(got) != 0 {
			t.Errorf("%s's queue = %+v, want empty", name, got)
		}
	}
	decision := "/api/access-requests/" + made.Id.String() + "/decision"
	for _, c := range []struct {
		name   string
		who    *http.Cookie
		status int
		code   string
	}{
		{"no role and no group", dave, http.StatusForbidden, "forbidden"},
		{"one's own request", nina, http.StatusForbidden, "own_request"},
	} {
		if rec := send(s, http.MethodPost, decision, `{"approve":true}`, c.who); rec.Code != c.status || decode[Error](t, rec).Error != c.code {
			t.Errorf("%s = %d %s, want %d %s", c.name, rec.Code, rec.Body, c.status, c.code)
		}
	}
	// A decision changes what someone may do, so it needs a recent sign-in.
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now() - interval '11 minutes'`); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, decision, `{"approve":true}`, jane); decode[Error](t, rec).Error != "step_up_required" {
		t.Errorf("with an old sign-in = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE sessions SET authenticated_at = now()`); err != nil {
		t.Fatal(err)
	}
	rec = send(s, http.MethodPost, decision, `{"approve":true,"note":"Until Friday"}`, jane)
	if got := decode[AccessRequest](t, rec); rec.Code != http.StatusOK || got.Status != AccessRequestStatusApproved || got.DecidedBy != "Jane Jones" ||
		got.GrantExpiresAt == nil || got.Note != "Until Friday" {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, decision, `{"approve":false}`, jane); rec.Code != http.StatusConflict {
		t.Errorf("decide again = %d, want 409", rec.Code)
	}
	// What Nina gets now comes from her temporary grant.
	rec = send(s, http.MethodGet, "/api/entitlements", "", nina)
	found := false
	for _, f := range decode[Entitlements](t, rec).Fields {
		if f.Key == "igloos.cores" {
			found = true
			if last := f.Steps[len(f.Steps)-1]; f.Value != 8.0 || last.Layer != EntitlementStepLayerTemporaryGrant || *last.Reason != "Model training" {
				t.Errorf("Nina's cores = %v from %+v, want 8 from her grant", f.Value, last)
			}
		}
	}
	if !found {
		t.Error("no igloos.cores in Nina's entitlements")
	}
	rec = send(s, http.MethodGet, "/api/me/access-requests", "", nina)
	if got := decode[struct{ Requests []AccessRequest }](t, rec).Requests; rec.Code != http.StatusOK || len(got) != 1 || got[0].Status != AccessRequestStatusApproved {
		t.Errorf("mine = %d %s", rec.Code, rec.Body)
	}
}

func TestAPersonWithdrawsTheirOwnOpenRequest(t *testing.T) {
	s, _ := authServer(t)
	nina := signIn(t, s, "microsoft", "nina")
	dave := signIn(t, s, "microsoft", "dave")
	made := decode[AccessRequest](t, send(s, http.MethodPost, "/api/me/access-requests", `{"field":"features.docker","value":true,"justification":"Builds","days":2}`, nina))
	path := "/api/me/access-requests/" + made.Id.String() + "/withdraw"
	if rec := send(s, http.MethodPost, path, "", dave); rec.Code != http.StatusNotFound {
		t.Errorf("someone else withdrew it: %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, path, "", nina); rec.Code != http.StatusNoContent {
		t.Errorf("withdraw = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, "/api/me/access-requests"); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session = %d, want 401", rec.Code)
	}
}

func TestThePersonSeesWhatTheyCanRequest(t *testing.T) {
	s, _ := authServer(t)
	nina := signIn(t, s, "microsoft", "nina")
	rec := send(s, http.MethodGet, "/api/me/access-requests/fields", "", nina)
	got := decode[struct {
		MaxDays int `json:"max_days"`
		Fields  []SettingDefinition
	}](t, rec)
	if rec.Code != http.StatusOK || got.MaxDays != 30 || len(got.Fields) == 0 {
		t.Fatalf("fields = %d %s", rec.Code, rec.Body)
	}
	keys := map[string]bool{}
	for _, f := range got.Fields {
		keys[f.Key] = true
	}
	if !keys["igloos.cores"] || keys["defaults.dialog"] || keys["identity.step_up_window"] {
		t.Errorf("keys = %v", keys)
	}
	if rec := call(s, http.MethodGet, "/api/me/access-requests/fields"); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session = %d", rec.Code)
	}
}
