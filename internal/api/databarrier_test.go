package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/configio"
)

func TestABarrierKeepsTheOtherSideFromASidedDataSource(t *testing.T) {
	s, pool := changeServer(t)
	frank := signIn(t, s, "microsoft", "frank") // manages the catalogue
	dave := signIn(t, s, "microsoft", "dave")   // trading: the other side
	erin := signIn(t, s, "microsoft", "erin")   // research: the source's side
	carol := signIn(t, s, "microsoft", "carol") // owner, on no side
	quinn := signIn(t, s, "microsoft", "quinn") // compliance: barriers.exempt
	signIn(t, s, "microsoft", "fiona")
	research, trading := twoGroups(t, pool)
	daveID, erinID := userID(t, pool, "Dave Diaz"), userID(t, pool, "Erin Evans")
	quinnID, carolID := userID(t, pool, "Quinn Quist"), userID(t, pool, "Carol Clark")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	var desk string // a group below Research is on Research's side
	if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ('Equity Research') RETURNING id::text`).Scan(&desk); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`, desk, research)
	exec(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`, research, erinID, trading, quinnID)
	exec(`INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`)
	exec(`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('UAT data', 'grant',
			'{"data.data_access": [{"source": "slug:notes", "mode": "read", "auth_mode": "user_password"},
				{"source": "slug:desk", "mode": "read", "auth_mode": "user_password"},
				{"source": "slug:asked", "mode": "read", "auth_mode": "user_password", "requires_approval": "owner"}]}') RETURNING id)
		 INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`)
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	for slug, side := range map[string]string{"notes": research, "desk": desk, "asked": research} {
		expect("source "+slug, http.MethodPost, "/api/admin/data-sources", fmt.Sprintf(`{"slug":%q,"name":%q,"type":"postgres","environment":"uat",
			"classification":"internal","owner_can_grant":true,"owners":[%q],"barrier_side":%q,
			"config":{"host":"db.firm.example","database":"x"},"auth_modes":["user_password"]}`, slug, slug, carolID, side), frank, http.StatusCreated, "")
	}
	expect("a side that is not a group", http.MethodPost, "/api/admin/data-sources", fmt.Sprintf(`{"slug":"text","name":"text","type":"postgres",
		"environment":"uat","classification":"internal","owners":[%q],"barrier_side":"Research",
		"config":{"host":"db.firm.example","database":"x"},"auth_modes":["user_password"]}`, carolID), frank, http.StatusUnprocessableEntity, "invalid")
	listed := func(path string, who *http.Cookie) []string {
		t.Helper()
		var out []string
		rec := send(s, http.MethodGet, path, "", who)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
		}
		for _, x := range decode[struct{ Sources []struct{ Slug string } }](t, rec).Sources {
			out = append(out, x.Slug)
		}
		return out
	}
	holders := func(slug string) []string {
		t.Helper()
		var out []string
		for _, p := range decode[GetDataSourceAccess200JSONResponse](t, send(s, http.MethodGet, "/api/data-sources/"+slug+"/access", "", carol)).People {
			out = append(out, p.Person.Name)
		}
		return out
	}
	all := []string{"asked", "desk", "notes"}
	const ask = `{"source":"asked","mode":"read","justification":"Reconcile"}`

	// Before the barrier, and before Dave joins a side: everyone alike. His
	// request waits for the owner.
	rec := send(s, http.MethodPost, "/api/data-access-requests", ask, dave)
	if rec.Code != http.StatusCreated {
		t.Fatalf("asking before = %d %s", rec.Code, rec.Body)
	}
	decision := "/api/data-access-requests/" + decode[DataAccessRequest](t, rec).Id.String() + "/decision"
	rec = send(s, http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"crossing_required","owner":"`+quinnID+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn)
	if rec.Code != http.StatusCreated {
		t.Fatalf("barrier = %d %s", rec.Code, rec.Body)
	}
	barrier := decode[Barrier](t, rec).Id.String()
	exec(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, trading, daveID)

	for who, c := range map[string]*http.Cookie{"the other side": dave, "compliance, exempt": quinn} {
		for _, path := range []string{"/api/data-sources", "/api/me/data-credentials"} {
			if got := listed(path, c); len(got) != 0 {
				t.Errorf("%s: %s lists %v", who, path, got)
			}
		}
		rec := send(s, http.MethodPost, "/api/data-access-requests", strings.Replace(ask, "asked", "notes", 1), c)
		if got := decode[Error](t, rec); rec.Code != http.StatusForbidden || got.Error != "barred" || got.Message != "This data source is on the other side of an information barrier." {
			t.Errorf("%s: request = %d %s", who, rec.Code, rec.Body)
		}
		expect(who+": credential", http.MethodPut, "/api/me/data-credentials/notes", `{"username":"u","password":"p"}`, c, http.StatusNotFound, "not_found")
	}
	for who, c := range map[string]*http.Cookie{"the source's side": erin, "no side": carol} {
		got := listed("/api/data-sources", c)
		slices.Sort(got)
		if !slices.Equal(got, all) {
			t.Errorf("%s: lists %v", who, got)
		}
	}
	if got := holders("notes"); slices.Contains(got, "Dave Diaz") || slices.Contains(got, "Quinn Quist") || !slices.Contains(got, "Erin Evans") {
		t.Errorf("who has access: %v", got)
	}

	expect("approving a requester now across", http.MethodPost, decision, `{"approve":true}`, carol, http.StatusForbidden, "barred")
	grant := fmt.Sprintf(`{"user_id":%q,"mode":"read","days":5,"reason":"Quarter end"}`, daveID)
	expect("an owner's grant across", http.MethodPost, "/api/data-sources/notes/grants", grant, carol, http.StatusForbidden, "barred")

	// An approved crossing with the owner changes nothing.
	exec(`INSERT INTO barrier_crossings (barrier_id, user_id, counterpart_json, reason, days, status, expires_at)
		VALUES ($1, $2, jsonb_build_object('type', 'user', 'id', $3::text), 'joint project', 5, 'approved', now() + interval '5 days')`, barrier, daveID, carolID)
	if got := listed("/api/data-sources", dave); len(got) != 0 {
		t.Errorf("with a crossing: lists %v", got)
	}
	expect("approving with a crossing", http.MethodPost, decision, `{"approve":true}`, carol, http.StatusForbidden, "barred")

	// A disabled barrier does not bite.
	exec(`UPDATE barriers SET enabled = false`)
	if got := listed("/api/data-sources", dave); len(got) != 3 {
		t.Errorf("disabled barrier: lists %v", got)
	}
	expect("approving once disabled", http.MethodPost, decision, `{"approve":true}`, carol, http.StatusOK, "")
	expect("a grant once disabled", http.MethodPost, "/api/data-sources/notes/grants", grant, carol, http.StatusCreated, "")

	// The grants give nothing once the barrier is back.
	exec(`UPDATE barriers SET enabled = true`)
	if got := listed("/api/data-sources", dave); len(got) != 0 {
		t.Errorf("a grant across the barrier: lists %v", got)
	}
	if got := holders("notes"); slices.Contains(got, "Dave Diaz") {
		t.Errorf("a grant across the barrier: who has access %v", got)
	}

	// Someone on both sides is refused too.
	exec(`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, trading, erinID)
	if got := listed("/api/data-sources", erin); len(got) != 0 {
		t.Errorf("on both sides: lists %v", got)
	}
}

// A side the import cannot map to a group must reach the catalogue's check,
// which refuses it, not arrive as no side.
func TestAnImportKeepsABarrierSideItCannotMap(t *testing.T) {
	body := (&importer{}).catalogueBody(configio.Object{Value: &configio.DataSourceFile{BarrierSide: "gone"}})
	if got := body.(map[string]any)["barrier_side"]; got != "gone" {
		t.Errorf("barrier_side = %q, want the slug as written", got)
	}
}
