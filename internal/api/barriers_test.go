package api

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// twoGroups makes the Research and Trading groups of the demo barrier.
func twoGroups(t *testing.T, pool *pgxpool.Pool) (research, trading string) {
	t.Helper()
	for name, id := range map[string]*string{"Research": &research, "Trading Desk": &trading} {
		if err := pool.QueryRow(t.Context(), `INSERT INTO groups (name) VALUES ($1) RETURNING id::text`, name).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	return research, trading
}

func TestComplianceKeepsInformationBarriers(t *testing.T) {
	s, pool := authServer(t)
	quinn := signIn(t, s, "microsoft", "quinn") // compliance
	carol := signIn(t, s, "microsoft", "carol") // admin: holds no barrier permission
	research, trading := twoGroups(t, pool)
	quinnID := userID(t, pool, "Quinn Quist")
	const path = "/api/admin/barriers"
	draft := `{"name":"Research and Trading","mode":"crossing_required","owner":"` + quinnID + `","enabled":true,"side_a":["` + research + `"],"side_b":["` + trading + `"]}`

	expect := func(what, method, p, body string, who *http.Cookie, status int, code string) {
		t.Helper()
		rec := send(s, method, p, body, who)
		if rec.Code != status || (code != "" && decode[Error](t, rec).Error != code) {
			t.Errorf("%s: %s %s = %d %s, want %d %s", what, method, p, rec.Code, rec.Body, status, code)
		}
	}
	expect("an admin without barriers.manage", http.MethodGet, path, "", carol, http.StatusForbidden, "forbidden")
	expect("a group on both sides", http.MethodPost, path, `{"name":"X","mode":"block","owner":"`+quinnID+`","enabled":true,"side_a":["`+research+`"],"side_b":["`+research+`"]}`, quinn, http.StatusUnprocessableEntity, "invalid")
	expect("an empty side", http.MethodPost, path, `{"name":"X","mode":"block","owner":"`+quinnID+`","enabled":true,"side_a":["`+research+`"],"side_b":[]}`, quinn, http.StatusUnprocessableEntity, "invalid")

	rec := send(s, http.MethodPost, path, draft, quinn)
	b := decode[Barrier](t, rec)
	if rec.Code != http.StatusCreated || b.Version != 1 || len(b.SideA) != 1 || b.SideA[0].Name != "Research" || b.SideB[0].Name != "Trading Desk" ||
		b.Owner == nil || b.Owner.Name != "Quinn Quist" {
		t.Fatalf("POST = %d %s", rec.Code, rec.Body)
	}
	expect("the same name", http.MethodPost, path, draft, quinn, http.StatusConflict, "name_taken")

	one := path + "/" + b.Id.String()
	change := `{"name":"Research and Trading","mode":"block","owner":"` + quinnID + `","enabled":false,"side_a":["` + research + `"],"side_b":["` + trading + `"],"version":1}`
	rec = send(s, http.MethodPatch, one, change, quinn)
	if got := decode[Barrier](t, rec); rec.Code != http.StatusOK || got.Version != 2 || got.Mode != BarrierModeBlock || got.Enabled {
		t.Fatalf("PATCH = %d %s", rec.Code, rec.Body)
	}
	expect("a stale version", http.MethodPatch, one, change, quinn, http.StatusConflict, "stale")
	if list := decode[ListBarriers200JSONResponse](t, send(s, http.MethodGet, path, "", quinn)); len(list.Barriers) != 1 {
		t.Errorf("list = %+v", list)
	}

	// A group on a side cannot be deleted from under the barrier.
	expect("deleting a group a barrier names", http.MethodDelete, "/api/admin/groups/"+trading, "", carol, http.StatusConflict, "in_barrier")

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE target_type = 'barrier'`).Scan(&actions); err != nil || actions != "barrier.create,barrier.change" {
		t.Errorf("audit = %q, %v", actions, err)
	}
}
