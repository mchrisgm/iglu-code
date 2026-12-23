package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// everyAsk is one request of Bob's of nearly every kind, and a change Frank
// proposed, each waiting for its approvers.
type everyAsk struct {
	igloo, name                                             string
	frank, bob, pete, erin, dave, jane, fiona, quinn, carol *http.Cookie
}

func askEverything(t *testing.T, s *Server, pool *pgxpool.Pool) everyAsk {
	t.Helper()
	frank := signIn(t, s, "microsoft", "frank") // policy admin: catalogue and policies
	bob := signIn(t, s, "microsoft", "bob")
	pete := signIn(t, s, "microsoft", "pete")
	erin := signIn(t, s, "microsoft", "erin") // owns the data source
	dave := signIn(t, s, "microsoft", "dave") // Bob's manager
	jane := signIn(t, s, "microsoft", "jane") // helpdesk
	fiona := signIn(t, s, "microsoft", "fiona")
	quinn := signIn(t, s, "microsoft", "quinn") // compliance
	carol := signIn(t, s, "microsoft", "carol") // the second approver that ends bootstrap mode
	bobID, peteID := userID(t, pool, "Bob Brown"), userID(t, pool, "Pete Park")
	igloo, _ := downloadIgloo(t, s, pool, "approval", approvalRules)
	var name string
	if err := pool.QueryRow(t.Context(), `SELECT name FROM igloos WHERE id = $1`, igloo).Scan(&name); err != nil {
		t.Fatal(err)
	}
	research, trading := twoGroups(t, pool)
	for q, args := range map[string][]any{
		`INSERT INTO settings (key, value_json) VALUES ('admins.require_four_eyes', 'false')`:                     nil,
		`UPDATE users SET manager_user_id = (SELECT id FROM users WHERE display_name LIKE 'Dave%') WHERE id = $1`: {bobID},
		`INSERT INTO group_members (group_id, user_id) VALUES ($1, $2), ($3, $4)`:                                 {research, bobID, trading, peteID},
		`WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('UAT data', 'grant',
			'{"data.data_access": [{"source": "env:uat", "mode": "read", "requires_approval": "owner", "max_grant_days": 30}]}') RETURNING id)
		 INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`: nil,
	} {
		if _, err := pool.Exec(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	made := func(method, path, body string, who *http.Cookie) {
		t.Helper()
		if rec := send(s, method, path, body, who); rec.Code != http.StatusCreated {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
		}
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	made(http.MethodPost, "/api/admin/data-sources", fmt.Sprintf(`{"slug":"trades-uat","name":"Trades UAT","type":"postgres","environment":"uat","classification":"confidential",
		"owners":[%q],"config":{"host":"trades-uat.db.firm.example","database":"trades"},"auth_modes":["service"],"secrets":{"read":"trades-uat-ro"}}`,
		userID(t, pool, "Erin Evans")), frank)
	made(http.MethodPost, "/api/admin/barriers", `{"name":"Research and Trading","mode":"crossing_required","owner":"`+userID(t, pool, "Quinn Quist")+
		`","enabled":true,"side_a":["`+research+`"],"side_b":["`+trading+`"]}`, quinn)
	if _, err := pool.Exec(t.Context(), `UPDATE settings SET value_json = 'true' WHERE key = 'admins.require_four_eyes'`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}

	made(http.MethodPost, "/api/me/access-requests", `{"field":"igloos.cores","value":8,"justification":"Model training","days":3}`, bob)
	made(http.MethodPost, "/api/data-access-requests", `{"source":"trades-uat","mode":"read","justification":"Reconcile the November trades"}`, bob)
	made(http.MethodPost, "/api/igloos/"+igloo+"/downloads", `{"paths":["notes.md"],"justification":"Board pack"}`, bob)
	made(http.MethodPost, "/api/me/barrier-crossings", `{"counterpart":"pete@firm.example","reason":"Joint review of the model","days":7}`, bob)
	if rec := propose(s, http.MethodPost, "/api/admin/policies", `{"name":"Developers","kind":"grant","fields":{"igloos.cores":8}}`, "Bigger igloos", frank); rec.Code != http.StatusAccepted {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	return everyAsk{igloo, name, frank, bob, pete, erin, dave, jane, fiona, quinn, carol}
}

// One list holds every kind of request, for the people who may decide it and
// for nobody else, the person who asked included (spec §16.2, §28).
func TestMyApprovalsListsWhatEachPersonMayDecide(t *testing.T) {
	s, pool := changeServer(t)
	a := askEverything(t, s, pool)
	frank, bob, pete, erin, dave, jane, fiona, quinn, name := a.frank, a.bob, a.pete, a.erin, a.dave, a.jane, a.fiona, a.quinn, a.name

	for _, c := range []struct {
		name string
		who  *http.Cookie
		want []string
	}{
		{"Bob, who asked", bob, nil},
		{"Pete, the other side of the crossing", pete, nil},
		{"Erin, who owns the source", erin, []string{"data Bob Brown: Trades UAT (Reconcile the November trades)"}},
		{"Dave, Bob's manager", dave, []string{"download Bob Brown: 1 from " + name + " (Board pack)"}},
		{"Quinn in compliance", quinn, []string{"crossing Bob Brown: Research and Trading (Joint review of the model)"}},
		{"Fiona, an approver", fiona, []string{"change Frank Foster: createPolicy (Bigger igloos)"}},
		{"Frank, who proposed the change", frank, nil},
	} {
		rec := call(s, http.MethodGet, "/api/approvals", c.who)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
		var got []string
		for _, a := range decode[ListApprovals200JSONResponse](t, rec).Approvals {
			got = append(got, fmt.Sprintf("%s %s: %s (%s)", a.Kind, a.Requester, a.Subject, a.Reason))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s sees %q, want %q", c.name, got, c.want)
		}
		if me := decode[Me](t, call(s, http.MethodGet, "/api/me", c.who)); me.Approvals != len(c.want) {
			t.Errorf("%s: the badge says %d, want %d", c.name, me.Approvals, len(c.want))
		}
	}
	// The help desk decides access requests and may stand in for downloads.
	kinds := []ApprovalKind{}
	for _, a := range decode[ListApprovals200JSONResponse](t, call(s, http.MethodGet, "/api/approvals", jane)).Approvals {
		kinds = append(kinds, a.Kind)
	}
	if !slices.Equal(kinds, []ApprovalKind{ApprovalKindAccess, ApprovalKindDownload}) {
		t.Errorf("the help desk sees %q", kinds)
	}
	if rec := call(s, http.MethodGet, "/api/approvals"); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
}
