package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/sharing"
)

// shareSettings is a settings store with sharing's two settings.
type shareSettings map[string]string

func (v shareSettings) Decode(key string, into any) error {
	return json.Unmarshal([]byte(v[key]), into)
}

// sharedIgloo is Alice's running igloo with the mock agent, on a server whose
// policies let her share with anyone.
func sharedIgloo(t *testing.T, s *Server, pool *pgxpool.Pool) (id string, config shareSettings, wall *bool) {
	t.Helper()
	ctx := t.Context()
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return agentapi.Fake{} }
	config, wall = shareSettings{"sharing.deny_globs": `["*.env", ".env"]`, "sharing.share_starts_igloo": `false`}, new(bool)
	s.sharing = sharing.New(pool, config, groups.New(pool))
	s.sharing.Entitlements = func(context.Context, string) (map[string]json.RawMessage, error) {
		return map[string]json.RawMessage{"sharing.share_view": json.RawMessage(`true`), "sharing.share_scope": json.RawMessage(`"any_user"`), "sharing.share_max_days": json.RawMessage(`30`)}, nil
	}
	s.sharing.Barred = func(context.Context, string, string, string) (bool, error) { return *wall, nil }
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, ip)
		SELECT id, 'risk', 'running', '10.77.0.9' FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	sealed, err := keys.Seal([]byte("control"), []byte("igloos.agent_control_sealed:"+id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET agent_control_sealed = $2 WHERE id = $1", id, sealed); err != nil {
		t.Fatal(err)
	}
	return id, config, wall
}

// auditedAs are the actions about an igloo, each with one of its details.
func auditedAs(t *testing.T, pool *pgxpool.Pool, prefix, detail string) (out []string) {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT action || ' ' || coalesce(details_json->>$2, '') FROM audit_events WHERE action LIKE $1 || '%' ORDER BY id`, prefix, detail)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func entryNames(t *testing.T, l ListSharedFiles200JSONResponse) (out []string) {
	t.Helper()
	for _, e := range l.Entries {
		out = append(out, e.Name)
	}
	return out
}

// Spec §12.14: the owner shares, the other person reads and nothing more,
// secrets stay hidden, and every file they open is audited.
func TestAnIglooIsSharedReadOnly(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	bob := signIn(t, s, "microsoft", "bob")
	carol := signIn(t, s, "microsoft", "carol") // an admin, who shares nobody's igloo
	id, _, wall := sharedIgloo(t, s, pool)
	shares := "/api/igloos/" + id + "/shares"
	body := `{"user_id":"` + userID(t, pool, "Bob Brown") + `","days":3,"message":"The curve is in results"}`

	for name, who := range map[string]*http.Cookie{"another person": bob, "an admin": carol} {
		for _, rec := range []int{call(s, http.MethodGet, shares, who).Code, call(s, http.MethodGet, shares+"/people?q=bob", who).Code, send(s, http.MethodPost, shares, body, who).Code} {
			if rec != http.StatusNotFound {
				t.Errorf("%s on Alice's shares = %d, want 404", name, rec)
			}
		}
	}
	people := decode[ListSharePeople200JSONResponse](t, call(s, http.MethodGet, shares+"/people?q=bob", alice)).People
	if len(people) != 1 || people[0].Name != "Bob Brown" {
		t.Fatalf("people = %+v", people)
	}
	for _, c := range []struct {
		name, body string
		want       int
	}{
		{"no days", `{"user_id":"` + people[0].Id.String() + `","days":0}`, http.StatusBadRequest},
		{"too long", `{"user_id":"` + people[0].Id.String() + `","days":31}`, http.StatusUnprocessableEntity},
		{"herself", `{"user_id":"` + userID(t, pool, "Alice Adams") + `"}`, http.StatusUnprocessableEntity},
		{"nobody", `{"user_id":"00000000-0000-4000-8000-000000000000"}`, http.StatusUnprocessableEntity},
	} {
		if rec := send(s, http.MethodPost, shares, c.body, alice); rec.Code != c.want {
			t.Errorf("%s = %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	rec := send(s, http.MethodPost, shares, body, alice)
	if rec.Code != http.StatusCreated {
		t.Fatalf("share = %d %s", rec.Code, rec.Body)
	}
	share := decode[IglooShare](t, rec)
	if left := time.Until(share.ExpiresAt); share.UserName != "Bob Brown" || left < 71*time.Hour || left > 72*time.Hour {
		t.Errorf("share = %+v", share)
	}
	told := notices(t, s, bob, "")
	if told.Unread != 1 || told.Notifications[0].Kind != "igloo.shared" || told.Notifications[0].Title != "Alice Adams shared the igloo risk with you" ||
		told.Notifications[0].Link != "/shared/"+share.Id.String() || !strings.Contains(told.Notifications[0].Body, "The curve is in results") {
		t.Fatalf("Bob's notices = %+v", told)
	}

	mine := decode[ListSharedWithMe200JSONResponse](t, call(s, http.MethodGet, "/api/shared-with-me", bob)).Views
	if len(mine) != 1 || mine[0].Kind != "share" || mine[0].IglooName != "risk" || mine[0].OwnerName != "Alice Adams" || mine[0].State != "ready" || mine[0].IglooId != nil {
		t.Fatalf("shared with Bob = %+v", mine)
	}
	view := "/api/shared-with-me/" + mine[0].Id.String()
	root := decode[ListSharedFiles200JSONResponse](t, call(s, http.MethodGet, view+"/files", bob))
	if got := entryNames(t, root); !slices.Equal(got, []string{"config", "notebooks", "notes.md", "results"}) {
		t.Errorf("files = %v", got)
	}
	config := decode[ListSharedFiles200JSONResponse](t, call(s, http.MethodGet, view+"/files?path=config", bob))
	if len(config.Entries) != 0 {
		t.Errorf("a hidden name is listed: %+v", config.Entries)
	}
	hidden, missing := call(s, http.MethodGet, view+"/file?path=config/.env", bob), call(s, http.MethodGet, view+"/file?path=config/none", bob)
	if hidden.Code != http.StatusNotFound || missing.Code != http.StatusNotFound || hidden.Body.String() != missing.Body.String() {
		t.Errorf("hidden = %d %s, missing = %d %s: want the same 404", hidden.Code, hidden.Body, missing.Code, missing.Body)
	}
	if rec := call(s, http.MethodGet, view+"/file?path=x/../config/./.env", bob); rec.Code != http.StatusNotFound {
		t.Errorf("a hidden name by another path = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, view+"/file?path=results/summary.csv", bob); rec.Code != http.StatusOK || !strings.Contains(decode[ReadSharedFile200JSONResponse](t, rec).Text, "Rates,412") {
		t.Errorf("file = %d %s", rec.Code, rec.Body)
	}
	log := decode[ListSharedCommits200JSONResponse](t, call(s, http.MethodGet, view+"/log?path=results/plots", bob))
	if len(log.Commits) != 3 || log.Commits[0].Subject != "Add the FX desk to the summary" {
		t.Errorf("commits = %+v", log.Commits)
	}
	if got := auditedAs(t, pool, "share.", "path"); !slices.Equal(got, []string{"share.create ", "share.view results/summary.csv"}) {
		t.Errorf("audited = %q", got)
	}
	if seen := decode[ListIglooShares200JSONResponse](t, call(s, http.MethodGet, shares, alice)); len(seen.Shares) != 1 || seen.Shares[0].LastViewedAt == nil || seen.MaxDays != 30 || seen.DefaultDays != 7 {
		t.Errorf("Alice's shares = %+v", seen)
	}

	// Nobody else's, and nothing else of the igloo's.
	if rec := call(s, http.MethodGet, view+"/files", carol); rec.Code != http.StatusNotFound {
		t.Errorf("Carol in Bob's view = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, "/api/igloos/"+id, bob); rec.Code != http.StatusNotFound {
		t.Errorf("Bob on the igloo itself = %d", rec.Code)
	}
	if rec := send(s, http.MethodDelete, view, "", bob); rec.Code != http.StatusNotFound {
		t.Errorf("Bob ends a share as if it were support = %d", rec.Code)
	}

	// The agent is asked for nothing while the igloo is off.
	run := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	run("UPDATE igloos SET status = 'saved'")
	if rec := call(s, http.MethodGet, view+"/files", bob); rec.Code != http.StatusConflict || decode[Error](t, rec).Message != "The owner must start the igloo to share files." {
		t.Errorf("a saved igloo = %d %s", rec.Code, rec.Body)
	}
	if v := decode[SharedView](t, send(s, http.MethodPost, view+"/open", "", bob)); v.Starts || v.State != "saved" {
		t.Errorf("opening started it without the setting: %+v", v)
	}
	run("UPDATE igloos SET status = 'running'")

	*wall = true
	tries := 0
	s.sharing.Blocked = func(context.Context, string, string, string) { tries++ }
	if rec := call(s, http.MethodGet, view, bob); rec.Code != http.StatusNotFound || tries != 0 {
		t.Errorf("an open page asking again across a barrier = %d, %d attempts recorded", rec.Code, tries)
	}
	if rec := call(s, http.MethodGet, view+"/file?path=notes.md", bob); rec.Code != http.StatusNotFound || tries != 1 {
		t.Errorf("a file across a barrier = %d, %d attempts recorded", rec.Code, tries)
	}
	*wall = false
	if rec := send(s, http.MethodDelete, shares+"/"+share.Id.String(), "", bob); rec.Code != http.StatusNotFound {
		t.Errorf("Bob ends Alice's share = %d", rec.Code)
	}
	if rec := send(s, http.MethodDelete, shares+"/"+share.Id.String(), "", alice); rec.Code != http.StatusNoContent {
		t.Fatalf("stop sharing = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, view+"/file?path=notes.md", bob); rec.Code != http.StatusNotFound {
		t.Errorf("after the share ended = %d", rec.Code)
	}
	if got := auditedAs(t, pool, "share.revoke", "reason"); !slices.Equal(got, []string{"share.revoke owner"}) {
		t.Errorf("audited = %q", got)
	}
}

// Spec §12.14: an admin may let opening a share start the owner's igloo.
func TestOpeningAShareStartsTheIglooWhereAllowed(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	bob := signIn(t, s, "microsoft", "bob")
	id, config, _ := sharedIgloo(t, s, pool)
	share := decode[IglooShare](t, send(s, http.MethodPost, "/api/igloos/"+id+"/shares", `{"user_id":"`+userID(t, pool, "Bob Brown")+`"}`, alice))
	if _, err := pool.Exec(t.Context(), "UPDATE igloos SET status = 'saved'"); err != nil {
		t.Fatal(err)
	}
	config["sharing.share_starts_igloo"] = `true`
	view := "/api/shared-with-me/" + share.Id.String()
	if v := decode[SharedView](t, call(s, http.MethodGet, view, bob)); !v.Starts || v.State != "saved" {
		t.Fatalf("before = %+v", v)
	}
	// Alice may run none now: her own limits hold, and Bob is not told why.
	rec := send(s, http.MethodPost, view+"/open", "", bob)
	if rec.Code != http.StatusConflict || decode[Error](t, rec).Message != "The igloo cannot start just now. Ask Alice Adams to start it." {
		t.Fatalf("open past her limit = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant', '{"igloos.max_igloos": 5, "igloos.max_running_igloos": 5, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone'`); err != nil {
		t.Fatal(err)
	}
	rec = send(s, http.MethodPost, view+"/open", "", bob)
	if rec.Code != http.StatusOK || decode[SharedView](t, rec).State != "starting" {
		t.Fatalf("open = %d %s", rec.Code, rec.Body)
	}
	if got := auditedAs(t, pool, "igloo.start", "reason"); !slices.Equal(got, []string{"igloo.start share_opened"}) {
		t.Errorf("audited = %q", got)
	}
}

// Spec §20: support looks into an igloo for a while, with a reason, and the
// owner is told unless security investigates.
func TestSupportAccessToFilesIsTimedAndTold(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk
	harry := signIn(t, s, "microsoft", "harry") // security
	dave := signIn(t, s, "microsoft", "dave")   // no role
	id, _, _ := sharedIgloo(t, s, pool)
	path := "/api/admin/igloos/" + id + "/support-access"
	const ok = `{"level":"view","reason":"Alice cannot find a file","minutes":30}`
	for _, c := range []struct {
		name, body string
		who        *http.Cookie
		want       int
	}{
		{"no role", ok, dave, http.StatusForbidden},
		{"the owner", ok, alice, http.StatusForbidden},
		{"a short reason", `{"level":"view","reason":"help","minutes":30}`, jane, http.StatusUnprocessableEntity},
		{"too long", `{"level":"view","reason":"Alice cannot find a file","minutes":121}`, jane, http.StatusUnprocessableEntity},
		{"another level", `{"level":"root","reason":"Alice cannot find a file","minutes":30}`, jane, http.StatusBadRequest},
		{"secretly, by helpdesk", `{"level":"view","reason":"Alice cannot find a file","minutes":30,"security_investigation":true}`, jane, http.StatusForbidden},
		{"the workspace, by helpdesk", `{"level":"workspace","reason":"Alice cannot find a file","minutes":30}`, jane, http.StatusForbidden},
	} {
		if rec := send(s, http.MethodPost, path, c.body, c.who); rec.Code != c.want {
			t.Errorf("%s = %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	rec := send(s, http.MethodPost, path, ok, jane)
	if rec.Code != http.StatusCreated {
		t.Fatalf("support = %d %s", rec.Code, rec.Body)
	}
	v := decode[SharedView](t, rec)
	if v.Kind != "support" || v.Level != "view" || v.IglooId == nil || v.IglooId.String() != id || v.Note != "Alice cannot find a file" || time.Until(v.ExpiresAt) > 30*time.Minute {
		t.Errorf("support view = %+v", v)
	}
	told := notices(t, s, alice, "")
	if told.Unread != 1 || told.Notifications[0].Title != "Jane Jones can look at the files of risk for 30 minutes" || !strings.Contains(told.Notifications[0].Body, "Alice cannot find a file") {
		t.Fatalf("Alice's notices = %+v", told)
	}
	view := "/api/shared-with-me/" + v.Id.String()
	if rec := call(s, http.MethodGet, view+"/file?path=notes.md", jane); rec.Code != http.StatusOK {
		t.Errorf("file = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, view+"/file?path=config/.env", jane); rec.Code != http.StatusNotFound {
		t.Errorf("a hidden name = %d", rec.Code)
	}

	// It lasts only while Jane may still give support.
	role := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	role(`UPDATE role_assignments SET scope_json = '{"type":"cost_centres","values":["CC-1"]}' WHERE role_id = (SELECT id FROM roles WHERE name = 'helpdesk')`)
	if rec := call(s, http.MethodGet, view+"/file?path=notes.md", jane); rec.Code != http.StatusNotFound {
		t.Errorf("a file with the role taken away = %d", rec.Code)
	}
	if mine := decode[ListSharedWithMe200JSONResponse](t, call(s, http.MethodGet, "/api/shared-with-me", jane)).Views; len(mine) != 0 {
		t.Errorf("listed with the role taken away: %+v", mine)
	}
	role(`UPDATE role_assignments SET scope_json = '{"type":"global"}' WHERE role_id = (SELECT id FROM roles WHERE name = 'helpdesk')`)

	// Nor across a barrier that is new since. Only opening a file is an attempt.
	a, b := twoGroups(t, pool)
	role(`INSERT INTO group_members (group_id, user_id) VALUES ('` + a + `', '` + userID(t, pool, "Jane Jones") + `'), ('` + b + `', '` + userID(t, pool, "Alice Adams") + `')`)
	role(`WITH b AS (INSERT INTO barriers (name, mode, enabled) VALUES ('Wall', 'block', true) RETURNING id)
		INSERT INTO barrier_sides (barrier_id, group_id, side) SELECT id, '` + a + `'::uuid, 'a' FROM b UNION ALL SELECT id, '` + b + `'::uuid, 'b' FROM b`)
	stopped := func() int { return len(auditedAs(t, pool, "barrier.blocked", "")) }
	if mine := decode[ListSharedWithMe200JSONResponse](t, call(s, http.MethodGet, "/api/shared-with-me", jane)).Views; len(mine) != 0 {
		t.Errorf("listed across a barrier: %+v", mine)
	}
	if rec := call(s, http.MethodGet, view, jane); rec.Code != http.StatusNotFound || stopped() != 0 {
		t.Errorf("an open page across a barrier = %d, %d attempts recorded", rec.Code, stopped())
	}
	if rec := call(s, http.MethodGet, view+"/file?path=notes.md", jane); rec.Code != http.StatusNotFound || stopped() != 1 {
		t.Errorf("a file across a barrier = %d, %d attempts recorded", rec.Code, stopped())
	}
	role(`UPDATE barriers SET enabled = false`)
	if rec := send(s, http.MethodDelete, view, "", harry); rec.Code != http.StatusNotFound {
		t.Errorf("Harry ends Jane's access = %d", rec.Code)
	}
	if rec := send(s, http.MethodDelete, view, "", jane); rec.Code != http.StatusNoContent {
		t.Fatalf("end = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, view+"/file?path=notes.md", jane); rec.Code != http.StatusNotFound {
		t.Errorf("after the end = %d", rec.Code)
	}

	// Security, without telling her.
	rec = send(s, http.MethodPost, path, `{"level":"view","reason":"A reported data leak","minutes":60,"security_investigation":true}`, harry)
	if rec.Code != http.StatusCreated {
		t.Fatalf("investigation = %d %s", rec.Code, rec.Body)
	}
	if told := notices(t, s, alice, ""); told.Unread != 1 {
		t.Errorf("Alice was told of an investigation: %+v", told)
	}
	if got := auditedAs(t, pool, "support_access.", "owner_told"); !slices.Equal(got, []string{"support_access.start true", "support_access.view ", "support_access.end ", "support_access.start false"}) {
		t.Errorf("audited = %q", got)
	}
}

// Spec §20: an admin opens someone's workspace once a second one agrees.
func TestSupportAccessToAWorkspaceNeedsASecondAdmin(t *testing.T) {
	s, pool := changeServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	carol := signIn(t, s, "microsoft", "carol") // admin
	fiona := signIn(t, s, "microsoft", "fiona") // approver
	id, _, _ := sharedIgloo(t, s, pool)
	path := "/api/admin/igloos/" + id + "/support-access"
	const ask = `{"level":"workspace","reason":"Her editor will not start","minutes":60}`
	sessions := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM support_sessions").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	rec := propose(s, http.MethodPost, path, ask, "Her editor will not start", carol)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("ask = %d %s", rec.Code, rec.Body)
	}
	if told := notices(t, s, alice, ""); sessions() != 0 || told.Unread != 0 || len(auditedAs(t, pool, "support_access.", "")) != 0 {
		t.Fatalf("the proposal already gave access: %d sessions, notices %+v", sessions(), told)
	}
	var igloo pgtype.UUID
	_ = igloo.Scan(id)
	asCarol := identity.Session{UserID: userID(t, pool, "Carol Clark"), AuthProvider: identity.Microsoft, Company: true}
	if may, err := s.SupportsWorkspace(t.Context(), asCarol, igloo); err != nil || may {
		t.Fatalf("before approval = %v, %v", may, err)
	}
	approve(t, s, decode[proposed](t, rec).ChangeRequest, fiona)
	if may, err := s.SupportsWorkspace(t.Context(), asCarol, igloo); err != nil || !may {
		t.Fatalf("after approval = %v, %v", may, err)
	}
	if may, err := s.SupportsWorkspace(t.Context(), identity.Session{UserID: userID(t, pool, "Fiona Fox"), AuthProvider: identity.Microsoft, Company: true}, igloo); err != nil || may {
		t.Fatalf("for the approver = %v, %v", may, err)
	}
	github := asCarol // where roles do not count
	github.AuthProvider, github.Company = identity.GitHub, false
	if may, err := s.SupportsWorkspace(t.Context(), github, igloo); err != nil || may {
		t.Fatalf("signed in without roles = %v, %v", may, err)
	}
	if told := notices(t, s, alice, ""); told.Unread != 1 || told.Notifications[0].Title != "Carol Clark can open the workspace of risk for 1 hour" {
		t.Errorf("Alice's notices = %+v", told)
	}
	for status, want := range map[string]bool{"saving": false, "running": true} {
		if _, err := pool.Exec(t.Context(), "UPDATE igloos SET status = $1", status); err != nil {
			t.Fatal(err)
		}
		if mine := decode[ListSharedWithMe200JSONResponse](t, call(s, http.MethodGet, "/api/shared-with-me", carol)).Views; len(mine) != 1 || mine[0].State != "ready" || mine[0].Opens != want {
			t.Errorf("while %s = %+v, want opens %v", status, mine, want)
		}
	}
	if _, err := pool.Exec(t.Context(), "UPDATE igloos SET status = 'running'"); err != nil { // the map has no order
		t.Fatal(err)
	}
	// An investigation asks for approval too, which an owner who may switch on
	// a role that reads change requests could find.
	approver := roleNamed(t, s, carol, "approver")
	given := propose(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+approver.Id.String()+`","principal_type":"user","principal_id":"`+userID(t, pool, "Alice Adams")+
		`","scope":{"type":"global"},"eligible":true,"max_activation_hours":2}`, "She stands in for Fiona", carol)
	if given.Code != http.StatusAccepted {
		t.Fatalf("giving an eligible role = %d %s", given.Code, given.Body)
	}
	approve(t, s, decode[proposed](t, given).ChangeRequest, fiona)
	if rec := propose(s, http.MethodPost, path, `{"level":"workspace","reason":"A reported data leak","minutes":60,"security_investigation":true}`, "A reported data leak", carol); rec.Code != http.StatusConflict || decode[Error](t, rec).Error != "owner_would_know" {
		t.Errorf("an investigation the owner could find = %d %s", rec.Code, rec.Body)
	}
	// Files alone need no second person.
	if rec := send(s, http.MethodPost, path, `{"level":"view","reason":"Her editor will not start","minutes":60}`, carol); rec.Code != http.StatusCreated {
		t.Errorf("files = %d %s", rec.Code, rec.Body)
	}
}
