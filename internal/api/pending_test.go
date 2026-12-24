package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// Spec §4.2: an admin sets people up by email before their first sign-in.
// Iglu looks each one up in the directory, refuses people who already use
// Iglu or are already invited, and a scoped admin invites only into the
// groups their role reaches.
func TestPeopleAreSetUpBeforeTheirFirstSignIn(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol") // admin
	erin := signIn(t, s, "microsoft", "erin")   // auditor
	dave := signIn(t, s, "microsoft", "dave")   // helpdesk for Analysts only, below
	carolID, daveID := userID(t, pool, "Carol Clark"), userID(t, pool, "Dave Diaz")
	const path = "/api/admin/pending-users"

	group := func(name string) string {
		rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":%q,"owners":[%q]}`, name, carolID), carol)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST group = %d %s", rec.Code, rec.Body)
		}
		return decode[Group](t, rec).Id.String()
	}
	analysts, trading := group("Analysts"), group("Trading")
	scoped := `{"role_id":"` + roleNamed(t, s, carol, "helpdesk").Id.String() + `","principal_type":"user","principal_id":"` + daveID +
		`","scope":{"type":"groups","group_ids":["` + analysts + `"]}}`
	if rec := send(s, http.MethodPost, "/api/admin/role-assignments", scoped, carol); rec.Code != http.StatusCreated {
		t.Fatalf("POST assignment = %d %s", rec.Code, rec.Body)
	}

	// Found in the directory: the record keeps who they are there.
	sam := fmt.Sprintf(`{"email":"Sam@Firm.Example","persona":"analyst","welcome_note":"Welcome, Sam.","groups":[{"group_id":%q}]}`, analysts)
	rec := send(s, http.MethodPost, path, sam, carol)
	got := decode[PendingUser](t, rec)
	if rec.Code != http.StatusCreated || got.Email != "sam@firm.example" || got.Lookup != PendingUserLookupFound || got.DisplayName != "Sam Singh" ||
		got.Status != PendingUserStatusPending || len(got.Groups) != 1 || *got.Groups[0].GroupName != "Analysts" || got.InvitedByName != "Carol Clark" {
		t.Fatalf("invite Sam = %d %s", rec.Code, rec.Body)
	}
	// Not in the directory yet: email only, looked up again later.
	rec = send(s, http.MethodPost, path, `{"email":"tess@firm.example","active_from":"2099-01-06"}`, carol)
	if got := decode[PendingUser](t, rec); rec.Code != http.StatusCreated || got.Lookup != PendingUserLookupNotFound || got.DisplayName != "" {
		t.Fatalf("invite Tess = %d %s", rec.Code, rec.Body)
	}

	for _, c := range []struct {
		name, body, code string
		status           int
		who              string
	}{
		{"someone already signed in", `{"email":"carol@firm.example"}`, "exists", http.StatusConflict, "carol"},
		{"someone already invited", sam, "taken", http.StatusConflict, "carol"},
		{"no email", `{"email":"sam"}`, "invalid", http.StatusUnprocessableEntity, "carol"},
		{"the built-in group", `{"email":"x@firm.example","groups":[{"group_id":"` + everyoneID(t, s, carol) + `"}]}`, "invalid", http.StatusUnprocessableEntity, "carol"},
		{"a group outside the role", `{"email":"x@firm.example","groups":[{"group_id":"` + trading + `"}]}`, "forbidden", http.StatusForbidden, "dave"},
		{"no group from a scoped role", `{"email":"x@firm.example"}`, "forbidden", http.StatusForbidden, "dave"},
		{"a role from a scoped role", `{"email":"x@firm.example","groups":[{"group_id":"` + analysts + `"}],"roles":[{"role_id":"` +
			roleNamed(t, s, carol, "viewer").Id.String() + `","scope":{"type":"global"}}]}`, "forbidden", http.StatusForbidden, "dave"},
	} {
		who := map[string]*http.Cookie{"carol": carol, "dave": dave}[c.who]
		if rec := send(s, http.MethodPost, path, c.body, who); rec.Code != c.status || decode[Error](t, rec).Error != c.code {
			t.Errorf("%s = %d %s", c.name, rec.Code, rec.Body)
		}
	}
	if rec := send(s, http.MethodPost, path, `{"email":"x@firm.example"}`, erin); rec.Code != http.StatusForbidden {
		t.Errorf("an auditor invites: %d", rec.Code)
	}

	// Dave invites into Analysts and sees only invitations there or his own.
	rec = send(s, http.MethodPost, path, fmt.Sprintf(`{"email":"wes@firm.example","groups":[{"group_id":%q}]}`, analysts), dave)
	wes := decode[PendingUser](t, rec)
	if rec.Code != http.StatusCreated {
		t.Fatalf("Dave invites Wes = %d %s", rec.Code, rec.Body)
	}
	var seen []string
	for _, p := range decode[ListPendingUsers200JSONResponse](t, call(s, http.MethodGet, path, dave)).PendingUsers {
		seen = append(seen, p.Email)
	}
	if len(seen) != 2 || seen[0] != "wes@firm.example" || seen[1] != "sam@firm.example" {
		t.Errorf("Dave sees %v", seen)
	}

	// Changing keeps the email and checks the version; revoking ends it.
	change := fmt.Sprintf(`{"email":"other@firm.example","persona":"developer","groups":[{"group_id":%q}],"version":%d}`, analysts, wes.Version)
	rec = send(s, http.MethodPatch, path+"/"+wes.Id.String(), change, dave)
	if got := decode[PendingUser](t, rec); rec.Code != http.StatusOK || got.Email != "wes@firm.example" || got.Persona != "developer" {
		t.Errorf("change = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPatch, path+"/"+wes.Id.String(), change, dave); rec.Code != http.StatusConflict {
		t.Errorf("a stale change = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, path+"/"+wes.Id.String()+"/lookup", "", dave); rec.Code != http.StatusOK || decode[PendingUser](t, rec).Lookup != PendingUserLookupFound {
		t.Errorf("look up again = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, path+"/"+wes.Id.String(), "", dave); rec.Code != http.StatusNoContent {
		t.Errorf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodDelete, path+"/"+wes.Id.String(), "", dave); rec.Code != http.StatusConflict {
		t.Errorf("revoke twice = %d %s", rec.Code, rec.Body)
	}
	if rec := call(s, http.MethodGet, path+"/"+got.Id.String(), signIn(t, s, "microsoft", "nina")); rec.Code != http.StatusForbidden {
		t.Errorf("someone with no role reads = %d", rec.Code)
	}

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action LIKE 'pending_user.%'`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "pending_user.invite,pending_user.invite,pending_user.invite,pending_user.change,pending_user.lookup,pending_user.revoke" {
		t.Errorf("audited %q", actions)
	}

	// Dave may see an invitation that also reaches past his groups, not change it.
	rec = send(s, http.MethodPost, path, fmt.Sprintf(`{"email":"both@firm.example","groups":[{"group_id":%q},{"group_id":%q}]}`, analysts, trading), carol)
	both := decode[PendingUser](t, rec)
	if rec.Code != http.StatusCreated || !both.CanChange {
		t.Fatalf("invite into both = %d %s", rec.Code, rec.Body)
	}
	both = decode[PendingUser](t, call(s, http.MethodGet, path+"/"+both.Id.String(), dave))
	if both.Email != "both@firm.example" || both.CanChange {
		t.Errorf("Dave reads %+v", both)
	}
	if rec := send(s, http.MethodDelete, path+"/"+both.Id.String(), "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("Dave revokes it = %d %s", rec.Code, rec.Body)
	}
}

// everyoneID is the built-in group's id.
func everyoneID(t *testing.T, s *Server, who *http.Cookie) string {
	t.Helper()
	for _, g := range decode[struct{ Groups []Group }](t, call(s, http.MethodGet, "/api/admin/groups", who)).Groups {
		if g.Builtin {
			return g.Id.String()
		}
	}
	t.Fatal("no built-in group")
	return ""
}

// An invitation that gives a role waits for a second admin, like any role
// assignment (spec §4.2, §13.1); one with only groups goes straight in.
func TestAnInvitationGivingARoleWaitsForApproval(t *testing.T) {
	s, _ := changeServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	signIn(t, s, "microsoft", "lucy") // a second approver: four-eyes
	role := `{"email":"adm-sam@firm.example","roles":[{"role_id":"` + roleNamed(t, s, carol, "viewer").Id.String() + `","scope":{"type":"global"}}]}`
	if rec := propose(s, http.MethodPost, "/api/admin/pending-users", role, "Sam joins the platform team", carol); rec.Code != http.StatusAccepted {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	if list, _ := s.pending.List(t.Context()); len(list) != 0 {
		t.Fatalf("the proposal stored %d invitations before approval", len(list))
	}
	csv := `{"csv":"email,roles\nadm-kim@firm.example,viewer\n","apply":true}`
	if rec := propose(s, http.MethodPost, "/api/admin/pending-users/import", csv, "Kim joins the platform team", carol); rec.Code != http.StatusAccepted {
		t.Errorf("an import that gives a role = %d %s", rec.Code, rec.Body)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/pending-users/import", strings.Replace(csv, "true", "false", 1), "", carol); rec.Code != http.StatusOK {
		t.Errorf("checking that import = %d %s", rec.Code, rec.Body)
	}
	if rec := propose(s, http.MethodPost, "/api/admin/pending-users", `{"email":"tess@firm.example"}`, "", carol); rec.Code != http.StatusCreated {
		t.Errorf("an invitation with no role = %d %s", rec.Code, rec.Body)
	}
}

// Spec §4.2: the first sign-in claims the invitation it matches, in the
// same transaction: by the directory account, by a member's email in the
// firm's domains, or by the GitHub login the admin entered. Someone who
// signs in before their start date gets their access when it comes.
func TestTheFirstSignInClaimsTheInvitation(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Analysts","owners":[%q]}`, userID(t, pool, "Carol Clark")), carol)
	analysts := decode[Group](t, rec).Id.String()
	invite := func(body string) PendingUser {
		t.Helper()
		rec := send(s, http.MethodPost, "/api/admin/pending-users", body, carol)
		if rec.Code != http.StatusCreated {
			t.Fatalf("invite %s = %d %s", body, rec.Code, rec.Body)
		}
		return decode[PendingUser](t, rec)
	}
	in := fmt.Sprintf(`"groups":[{"group_id":%q}]`, analysts)
	viewer := roleNamed(t, s, carol, "viewer").Id.String()
	sam := invite(`{"email":"sam@firm.example",` + in + `,"roles":[{"role_id":"` + viewer + `","scope":{"type":"global"}}]}`)
	wes := invite(`{"email":"wes@firm.example",` + in + `}`)
	nina := invite(`{"email":"nina@firm.example",` + in + `}`)
	hugo := invite(`{"email":"hugo@contractor.example","github_login":"Hugo-Hale",` + in + `}`)
	kim := invite(`{"email":"kim@firm.example","active_from":"2099-01-06","welcome_note":"See you in January.",` + in + `}`)
	// Wes and Nina were not in the directory when invited.
	if _, err := pool.Exec(t.Context(), `UPDATE pending_users SET resolved_oid = NULL, lookup_result = 'not_found' WHERE id IN ($1, $2)`, wes.Id, nina.Id); err != nil {
		t.Fatal(err)
	}
	state := func(p PendingUser) (status, method string) {
		t.Helper()
		var m *string
		if err := pool.QueryRow(t.Context(), `SELECT status, match_method FROM pending_users WHERE id = $1`, p.Id).Scan(&status, &m); err != nil {
			t.Fatal(err)
		}
		return status, deref(m)
	}
	member := func(name string) bool {
		t.Helper()
		var n int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM group_members m JOIN users u ON u.id = m.user_id WHERE u.display_name = $1 AND m.group_id = $2`, name, analysts).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	}

	signIn(t, s, "microsoft", "sam")
	if st, m := state(sam); st != "claimed" || m != "oid" || !member("Sam Singh") {
		t.Errorf("Sam: %s by %q, member %v", st, m, member("Sam Singh"))
	}
	var roles int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM role_assignments WHERE principal_id = $1 AND role_id = $2`, userID(t, pool, "Sam Singh"), viewer).Scan(&roles); err != nil || roles != 1 {
		t.Errorf("Sam's roles = %d %v", roles, err)
	}
	// An email matches only in the firm's domains.
	signIn(t, s, "microsoft", "wes")
	if st, _ := state(wes); st != "pending" || member("Wes Wong") {
		t.Errorf("Wes was claimed by email with no firm domains: %s", st)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO settings (key, value_json) VALUES ('identity.allowed_email_domains', '["firm.example"]')`); err != nil {
		t.Fatal(err)
	}
	if err := s.settings.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	signIn(t, s, "microsoft", "nina")
	if st, m := state(nina); st != "claimed" || m != "email" || !member("Nina Nash") {
		t.Errorf("Nina: %s by %q", st, m)
	}
	signIn(t, s, "github", "hugo")
	if st, m := state(hugo); st != "claimed" || m != "github_login" || !member("Hugo Hale") {
		t.Errorf("Hugo: %s by %q", st, m)
	}
	// Kim is early: claimed, with nothing yet but the start date.
	early := signIn(t, s, "microsoft", "kim")
	if st, _ := state(kim); st != "claimed" || member("Kim Khan") {
		t.Errorf("Kim before her start: %s, member %v", st, member("Kim Khan"))
	}
	me := decode[Me](t, call(s, http.MethodGet, "/api/me", early))
	if me.AccessStartsOn == nil || me.AccessStartsOn.String() != "2099-01-06" || deref(me.WelcomeNote) != "See you in January." {
		t.Errorf("Kim's me = %+v", me)
	}
	s.pending.Now = func() time.Time { return time.Date(2099, 1, 6, 8, 0, 0, 0, time.UTC) }
	if n, err := s.pending.ApplyDue(t.Context(), s.audit); err != nil || n != 1 || !member("Kim Khan") {
		t.Errorf("on her start date: %d %v", n, err)
	}
	if me := decode[Me](t, call(s, http.MethodGet, "/api/me", early)); me.AccessStartsOn != nil {
		t.Errorf("Kim still waits: %v", me.AccessStartsOn)
	}

	var actions string
	if err := pool.QueryRow(t.Context(), `SELECT string_agg(action, ',' ORDER BY id) FROM audit_events WHERE action IN ('pending_user.claim', 'pending_user.start')`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	if actions != "pending_user.claim,pending_user.claim,pending_user.claim,pending_user.claim,pending_user.start" {
		t.Errorf("audited %q", actions)
	}
}

// Spec §4.2: group owners invite people into their own group; pending
// members show among the group's members; an information barrier is
// checked over every group the invitation holds.
func TestGroupOwnersInviteIntoTheirGroup(t *testing.T) {
	s, pool := authServer(t)
	quinn := signIn(t, s, "microsoft", "quinn") // compliance
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave") // no role
	research, trading := twoGroups(t, pool)
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, research, userID(t, pool, "Dave Diaz")); err != nil {
		t.Fatal(err)
	}
	into := func(group string) string { return "/api/groups/" + group + "/pending-members" }

	rec := send(s, http.MethodPost, into(research), `{"email":"tess@firm.example","active_from":"2099-01-06"}`, dave)
	if got := decode[PendingUser](t, rec); rec.Code != http.StatusCreated || len(got.Groups) != 1 || got.Groups[0].GroupId.String() != research {
		t.Fatalf("Dave invites Tess = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, into(trading), `{"email":"x@firm.example"}`, dave); rec.Code != http.StatusForbidden {
		t.Errorf("into a group Dave does not own = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, into(research), `{"email":"carol@firm.example"}`, dave); rec.Code != http.StatusConflict {
		t.Errorf("someone already in Iglu = %d %s", rec.Code, rec.Body)
	}
	// Already invited elsewhere: the group joins the invitation.
	if rec := send(s, http.MethodPost, into(trading), `{"email":"sam@firm.example"}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("Carol invites Sam = %d %s", rec.Code, rec.Body)
	}
	rec = send(s, http.MethodPost, into(research), `{"email":"Sam@firm.example","expires_at":"2099-06-30T00:00:00Z"}`, dave)
	if got := decode[PendingUser](t, rec); rec.Code != http.StatusCreated || len(got.Groups) != 2 {
		t.Fatalf("Dave adds Research to Sam's invitation = %d %s", rec.Code, rec.Body)
	}
	members := decode[struct{ Pending []PendingMember }](t, call(s, http.MethodGet, "/api/admin/groups/"+research+"/members", dave))
	if len(members.Pending) != 2 || members.Pending[0].Email != "sam@firm.example" || members.Pending[0].DisplayName != "Sam Singh" ||
		members.Pending[0].ExpiresAt == nil || members.Pending[1].ActiveFrom == nil {
		t.Errorf("pending members %+v", members.Pending)
	}

	// With a barrier between the two groups, a third invitation into both is refused.
	barrier := `{"name":"Research and Trading","mode":"block","owner":"` + userID(t, pool, "Quinn Quist") + `","enabled":true,"side_a":["` + research + `"],"side_b":["` + trading + `"]}`
	if rec := send(s, http.MethodPost, "/api/admin/barriers", barrier, quinn); rec.Code != http.StatusCreated {
		t.Fatalf("barrier = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, into(trading), `{"email":"wes@firm.example"}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("Carol invites Wes = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, into(research), `{"email":"wes@firm.example"}`, dave); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "barrier" {
		t.Errorf("across the barrier = %d %s", rec.Code, rec.Body)
	}
	both := `{"email":"pete@firm.example","groups":[{"group_id":"` + research + `"},{"group_id":"` + trading + `"}]}`
	if rec := send(s, http.MethodPost, "/api/admin/pending-users", both, carol); rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "barrier" {
		t.Errorf("both sides at once = %d %s", rec.Code, rec.Body)
	}
}

// Spec §4.2: a CSV import is checked row by row first, and invites either
// everyone or nobody.
func TestInvitationsAreImportedFromCSV(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	if rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Analysts","owners":[%q]}`, userID(t, pool, "Carol Clark")), carol); rec.Code != http.StatusCreated {
		t.Fatal(rec.Body)
	}
	body := func(csv string, apply bool) string {
		b, _ := json.Marshal(map[string]any{"csv": csv, "apply": apply})
		return string(b)
	}
	const path = "/api/admin/pending-users/import"
	bad := "email,groups,roles,active_from\nsam@firm.example,analysts,,2099-01-06\ncarol@firm.example,,,\nx@firm.example,Nobody,,\ny@firm.example,,viewer,soon\nSAM@firm.example,,,\n"
	rec := send(s, http.MethodPost, path, body(bad, false), carol)
	rows := decode[ImportPendingUsers200JSONResponse](t, rec).Rows
	var got []string
	for _, r := range rows {
		got = append(got, fmt.Sprintf("%d %s %s", r.Line, r.Status, deref(r.Field)))
	}
	if want := []string{"2 ok ", "3 error email", "4 error groups", "5 error active_from", "6 error email"}; rec.Code != http.StatusOK || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("checked %v, want %v (%s)", got, want, rec.Body)
	}
	if rec := send(s, http.MethodPost, path, body(bad, true), carol); rec.Code != http.StatusUnprocessableEntity || decode[Error](t, rec).Error != "invalid_rows" {
		t.Errorf("apply with bad rows = %d %s", rec.Code, rec.Body)
	}
	if list, _ := s.pending.List(t.Context()); len(list) != 0 {
		t.Fatalf("a refused import invited %d", len(list))
	}
	if rec := send(s, http.MethodPost, path, body("name\nx", false), carol); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a broken file = %d %s", rec.Code, rec.Body)
	}
	good := "email,groups,persona,expires_at\nsam@firm.example,Analysts,analyst,2099-06-30\ntess@firm.example,,,\n"
	rec = send(s, http.MethodPost, path, body(good, true), carol)
	out := decode[ImportPendingUsers200JSONResponse](t, rec)
	if rec.Code != http.StatusOK || out.Invited != 2 || deref(out.Rows[0].Lookup) != "found" || deref(out.Rows[1].Lookup) != "not_found" {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body)
	}
	sam, _, _ := s.pending.OpenFor(t.Context(), "sam@firm.example")
	if sam.ExpiresAt == nil || sam.ExpiresAt.Format(time.RFC3339) != "2099-06-30T23:59:59Z" || len(sam.Groups) != 1 || sam.Persona != "analyst" {
		t.Errorf("Sam = %+v", sam)
	}
}

// Spec §4.2: a group's onboarding settings shape the first day, the
// invitation's persona wins over the group's default, and the preview shows
// what the person will see.
func TestTheFirstDayFollowsTheGroupsOnboarding(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Quant Research","owners":[%q],
		"onboarding":{"default_persona":"analyst","welcome_message":"Welcome to Quant Research.","tutorials":["jupyter-basics","jupyter-basics"],"tour_mandatory":true}}`,
		userID(t, pool, "Carol Clark")), carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	g := decode[Group](t, rec)
	if o := g.Onboarding; o.DefaultPersona != "analyst" || len(o.Tutorials) != 1 || !o.TourMandatory {
		t.Fatalf("onboarding = %+v", o)
	}
	if rec := send(s, http.MethodPatch, "/api/admin/groups/"+g.Id.String(), `{"version":1,"onboarding":{"default_persona":"","welcome_message":"","tutorials":["Bad Id"],"tour_mandatory":false}}`, carol); rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusBadRequest {
		t.Errorf("a bad tutorial id = %d %s", rec.Code, rec.Body)
	}
	in := fmt.Sprintf(`"groups":[{"group_id":%q}]`, g.Id)
	sam := send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"sam@firm.example","welcome_note":"Hi Sam.",`+in+`}`, carol)
	wes := send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"wes@firm.example","persona":"developer",`+in+`}`, carol)
	if sam.Code != http.StatusCreated || wes.Code != http.StatusCreated {
		t.Fatalf("invites = %d %s, %d %s", sam.Code, sam.Body, wes.Code, wes.Body)
	}
	preview := decode[FirstDay](t, call(s, http.MethodGet, "/api/admin/pending-users/"+decode[PendingUser](t, sam).Id.String()+"/first-day", carol))
	if preview.Persona != "analyst" || preview.PersonaFrom != "Quant Research" || preview.WelcomeNote != "Hi Sam." || len(preview.Welcome) != 1 ||
		!preview.TourMandatory || len(preview.Entitlements.Fields) == 0 {
		t.Errorf("Sam's preview = %+v", preview)
	}
	// The pinned id comes first; not being a tutorial, it is skipped (#307).
	if st := preview.Tutorials; len(st) < 2 || st[0].Id != "jupyter-basics" || st[0].Included || st[0].Reason != "Not in the tutorial library" || st[1].Id != "welcome" {
		t.Errorf("Sam's preview = %+v", preview)
	}
	if p := decode[FirstDay](t, call(s, http.MethodGet, "/api/admin/pending-users/"+decode[PendingUser](t, wes).Id.String()+"/first-day", carol)); p.Persona != "developer" || p.PersonaFrom != "invitation" {
		t.Errorf("Wes's preview = %s from %q", p.Persona, p.PersonaFrom)
	}

	// The persona sticks at the claim; the welcome screen reads the same day.
	session := signIn(t, s, "microsoft", "sam")
	mine := decode[FirstDay](t, call(s, http.MethodGet, "/api/me/first-day", session))
	if mine.Persona != "analyst" || mine.PersonaFrom != "user" || mine.WelcomeNote != "Hi Sam." || len(mine.Welcome) != 1 {
		t.Errorf("Sam's first day = %+v", mine)
	}
	// What the admin was shown is what Sam gets, step for step.
	if got, want := mustJSON(t, mine.Tutorials), mustJSON(t, preview.Tutorials); got != want {
		t.Errorf("Sam's steps = %s\nthe preview said %s", got, want)
	}
	values := func(e Entitlements) map[string]string {
		out := map[string]string{}
		for _, f := range e.Fields {
			out[f.Key] = mustJSON(t, f.Value)
		}
		return out
	}
	if got, want := values(mine.Entitlements), values(preview.Entitlements); !maps.Equal(got, want) {
		t.Errorf("Sam's entitlements = %v\nthe preview said %v", got, want)
	}
	if rec := call(s, http.MethodGet, "/api/admin/users/"+userID(t, pool, "Sam Singh")+"/first-day", carol); rec.Code != http.StatusOK {
		t.Errorf("user preview = %d %s", rec.Code, rec.Body)
	}
	dave := signIn(t, s, "microsoft", "dave")
	if rec := call(s, http.MethodGet, "/api/admin/users/"+userID(t, pool, "Sam Singh")+"/first-day", dave); rec.Code != http.StatusForbidden {
		t.Errorf("someone without users.read previews = %d", rec.Code)
	}
}

// Spec §4.1: an invitation into a group that holds a role gives the role at
// first sign-in, so it needs what adding a member by hand needs.
func TestInvitingIntoAGroupThatHoldsARoleNeedsRolesAssign(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: users.preprovision, no roles.assign
	rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Desk","owners":[%q]}`, userID(t, pool, "Carol Clark")), carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST group = %d %s", rec.Code, rec.Body)
	}
	desk := decode[Group](t, rec).Id.String()
	give := `{"role_id":"` + roleNamed(t, s, carol, "admin").Id.String() + `","principal_type":"iglu_group","principal_id":"` + desk + `","scope":{"type":"global"}}`
	if rec := send(s, http.MethodPost, "/api/admin/role-assignments", give, carol); rec.Code != http.StatusCreated {
		t.Fatalf("give role = %d %s", rec.Code, rec.Body)
	}
	research, _ := twoGroups(t, pool)
	invite := func(group, email string) int {
		return send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"`+email+`","groups":[{"group_id":"`+group+`"}]}`, jane).Code
	}
	if code := invite(desk, "sam@firm.example"); code != http.StatusForbidden {
		t.Errorf("invite into a group that holds a role = %d, want 403", code)
	}
	if code := invite(research, "tess@firm.example"); code != http.StatusCreated {
		t.Errorf("invite into a plain group = %d, want 201", code)
	}
}

// Changing or revoking replaces or ends the whole invitation, so a helper for
// some groups may not when it also holds a group or a role beyond them.
func TestAScopedHelperCannotUndoWhatTheyDoNotReach(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave")
	const path = "/api/admin/pending-users"
	group := func(name string) string {
		rec := send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":%q,"owners":[%q]}`, name, userID(t, pool, "Carol Clark")), carol)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST group = %d %s", rec.Code, rec.Body)
		}
		return decode[Group](t, rec).Id.String()
	}
	analysts, trading := group("Analysts"), group("Trading")
	scoped := `{"role_id":"` + roleNamed(t, s, carol, "helpdesk").Id.String() + `","principal_type":"user","principal_id":"` + userID(t, pool, "Dave Diaz") +
		`","scope":{"type":"groups","group_ids":["` + analysts + `"]}}`
	if rec := send(s, http.MethodPost, "/api/admin/role-assignments", scoped, carol); rec.Code != http.StatusCreated {
		t.Fatalf("POST assignment = %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct{ name, body string }{
		{"another group", fmt.Sprintf(`{"email":"sam@firm.example","groups":[{"group_id":%q},{"group_id":%q}]}`, analysts, trading)},
		{"a role", fmt.Sprintf(`{"email":"tess@firm.example","groups":[{"group_id":%q}],"roles":[{"role_id":%q,"scope":{"type":"global"}}]}`,
			analysts, roleNamed(t, s, carol, "viewer").Id.String())},
	} {
		rec := send(s, http.MethodPost, path, c.body, carol)
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s: invite = %d %s", c.name, rec.Code, rec.Body)
		}
		p := decode[PendingUser](t, rec)
		one := path + "/" + p.Id.String()
		change := fmt.Sprintf(`{"email":%q,"groups":[{"group_id":%q}],"version":%d}`, p.Email, analysts, p.Version)
		if rec := send(s, http.MethodPatch, one, change, dave); rec.Code != http.StatusForbidden {
			t.Errorf("%s: change = %d %s", c.name, rec.Code, rec.Body)
		}
		if rec := send(s, http.MethodDelete, one, "", dave); rec.Code != http.StatusForbidden {
			t.Errorf("%s: revoke = %d %s", c.name, rec.Code, rec.Body)
		}
		got := decode[PendingUser](t, call(s, http.MethodGet, one, carol))
		if got.Status != PendingUserStatusPending || got.Version != p.Version || len(got.Groups) != len(p.Groups) || len(got.Roles) != len(p.Roles) {
			t.Errorf("%s: afterwards %+v, was %+v", c.name, got, p)
		}
	}
}

// Spec §4.2, §5.1: Add people on a group takes the emails of people who have
// not signed in yet and makes them pending members, under the invite's checks.
func TestAddPeopleInvitesThoseWhoHaveNotSignedIn(t *testing.T) {
	s, pool := authServer(t)
	quinn := signIn(t, s, "microsoft", "quinn") // compliance
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave") // no role
	research, trading := twoGroups(t, pool)
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, research, userID(t, pool, "Dave Diaz")); err != nil {
		t.Fatal(err)
	}
	barrier := `{"name":"Research and Trading","mode":"block","owner":"` + userID(t, pool, "Quinn Quist") + `","enabled":true,"side_a":["` + research + `"],"side_b":["` + trading + `"]}`
	if rec := send(s, http.MethodPost, "/api/admin/barriers", barrier, quinn); rec.Code != http.StatusCreated {
		t.Fatalf("barrier = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/groups/"+trading+"/pending-members", `{"email":"wes@firm.example"}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("Carol invites Wes = %d %s", rec.Code, rec.Body)
	}
	add := func(apply bool) (GroupImport, []string) {
		body, _ := json.Marshal(map[string]any{"format": "list", "apply": apply, "expires_at": "2099-06-30T23:59:59Z",
			"text": "Sam@firm.example, sam@firm.example, wes@firm.example, carol@firm.example, nobody"})
		rec := send(s, http.MethodPost, "/api/admin/groups/"+research+"/members/import", string(body), dave)
		if rec.Code != http.StatusOK {
			t.Fatalf("import = %d %s", rec.Code, rec.Body)
		}
		out := decode[GroupImport](t, rec)
		var got []string
		for _, r := range out.Rows {
			got = append(got, string(r.Status))
		}
		return out, got
	}
	want := "[will_invite duplicate cannot_invite ok not_found]"
	if out, got := add(false); fmt.Sprint(got) != want || out.Invited != 0 || deref(out.Rows[2].Message) == "" {
		t.Errorf("preview %v, invited %d, message %q", got, out.Invited, deref(out.Rows[2].Message))
	}
	if list, _ := s.pending.List(t.Context()); len(list) != 1 {
		t.Fatalf("a preview invited: %d", len(list))
	}
	if out, got := add(true); fmt.Sprint(got) != want || out.Invited != 1 || out.Added != 1 {
		t.Fatalf("apply %v, invited %d, added %d", got, out.Invited, out.Added)
	}
	sam, open, err := s.pending.OpenFor(t.Context(), "sam@firm.example")
	if err != nil || !open || len(sam.Groups) != 1 || sam.Groups[0].GroupID != research || sam.Groups[0].ExpiresAt == nil || sam.DisplayName != "Sam Singh" {
		t.Errorf("Sam = %+v (%v)", sam, err)
	}
	if wes, _, _ := s.pending.OpenFor(t.Context(), "wes@firm.example"); len(wes.Groups) != 1 {
		t.Errorf("the barrier was crossed: %+v", wes.Groups)
	}
}

// Spec §4.2: before the start date the Learn list, the path, the welcome and
// the practice-igloo offer follow the invited groups, although the person has
// only Everyone's access until then.
func TestAWaitingJoinerLearnsWhatTheirGroupsWillGive(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	group := decode[Group](t, send(s, http.MethodPost, "/api/admin/groups", fmt.Sprintf(`{"name":"Quant","owners":[%q],
		"onboarding":{"default_persona":"analyst","welcome_message":"Welcome to Quant.","tutorials":[],"tour_mandatory":true}}`,
		userID(t, pool, "Carol Clark")), carol)).Id.String()
	if _, err := pool.Exec(ctx, `
		INSERT INTO templates (id, version, name, flavour, status, vmid, apps) VALUES ('base', '1', 'Base', 'base', 'current', 9000, '{jupyterlab}');`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Quant', 'grant',
			'{"igloos.max_igloos": 1, "workspace.apps": ["jupyterlab"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT $1, p.id FROM p`, group); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"sam@firm.example","active_from":"2099-01-06","groups":[{"group_id":"`+group+`"}]}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	sam := signIn(t, s, "microsoft", "sam")
	if list := call(s, http.MethodGet, "/api/tutorials", sam).Body.String(); !strings.Contains(list, `"first-igloo"`) || !strings.Contains(list, `"notebook-basics"`) {
		t.Errorf("Learn list: %s", list)
	}
	day := decode[FirstDay](t, call(s, http.MethodGet, "/api/me/first-day", sam))
	if len(day.Welcome) != 1 || !day.TourMandatory || !slices.ContainsFunc(day.Tutorials, func(x FirstDayStep) bool { return x.Id == "first-igloo" && x.Included }) {
		t.Errorf("first day = %+v", day)
	}
	welcome := decode[Onboarding](t, call(s, http.MethodGet, "/api/me/onboarding", sam))
	if len(welcome.GroupWelcomes) != 1 || !slices.ContainsFunc(welcome.Path, func(x PathTutorial) bool { return x.Id == "first-igloo" }) {
		t.Errorf("welcome = %+v", welcome)
	}
	if err := s.settings.Set(ctx, "learning.practice_before_start", json.RawMessage(`true`)); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/practice-igloo", `{"tutorial_id":"notebook-basics"}`, sam)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("practice igloo = %d %s", rec.Code, rec.Body)
	}
	if apps, _ := decode[Igloo](t, rec).Settings["workspace.apps"].([]any); len(apps) != 1 || apps[0] != "jupyterlab" {
		t.Errorf("apps = %v", apps)
	}
	// Nothing else is theirs until the date: no membership, no quota.
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM group_members WHERE group_id = $1`, group).Scan(&n); err != nil || n != 0 {
		t.Errorf("members before the start date = %d (%v)", n, err)
	}
}

// Spec §4.2: the preview of an invitation shows the tutorials their roles and
// their groups' data sources will give, and so does a waiting joiner's path.
func TestThePreviewCountsInvitedRolesAndDataSources(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	frank := signIn(t, s, "microsoft", "frank") // manages the data catalogue
	group, _ := twoGroups(t, pool)
	src := fmt.Sprintf(`{"slug":"research","name":"Research share","type":"nfs","environment":"uat","classification":"internal",
		"owners":[%q],"config":{"server":"files.firm.example","export":"/exports/research"},"auth_modes":["anonymous"]}`, userID(t, pool, "Carol Clark"))
	if rec := send(s, http.MethodPost, "/api/admin/data-sources", src, frank); rec.Code != http.StatusCreated {
		t.Fatalf("source = %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('Share', 'grant',
			'{"data.data_access": [{"source": "env:uat", "mode": "read"}]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT $1, p.id FROM p`, group); err != nil {
		t.Fatal(err)
	}
	included := func(day FirstDay, id string) bool {
		return slices.ContainsFunc(day.Tutorials, func(x FirstDayStep) bool { return x.Id == id && x.Included })
	}
	rec := send(s, http.MethodPost, "/api/admin/pending-users", fmt.Sprintf(`{"email":"sam@firm.example","active_from":"2099-01-06","persona":"analyst",
		"groups":[{"group_id":%q}],"roles":[{"role_id":%q,"scope":{"type":"global"}}]}`, group, roleNamed(t, s, carol, "helpdesk").Id.String()), carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	preview := decode[FirstDay](t, call(s, http.MethodGet, "/api/admin/pending-users/"+decode[PendingUser](t, rec).Id.String()+"/first-day", carol))
	if !included(preview, "live-console") || !included(preview, "open-network-drive") {
		t.Errorf("preview = %+v", preview.Tutorials)
	}
	sam := signIn(t, s, "microsoft", "sam")
	if day := decode[FirstDay](t, call(s, http.MethodGet, "/api/me/first-day", sam)); !included(day, "open-network-drive") || included(day, "live-console") {
		t.Errorf("waiting = %+v", day.Tutorials)
	}
}

// Spec §4.2: the preview names each tutorial, shows each step as included or
// skipped with the reason, and when required training is due.
func TestThePreviewShowsEachStepAndTheDueDays(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	group, _ := twoGroups(t, pool)
	if _, err := pool.Exec(t.Context(), `
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('CLI', 'grant',
			'{"learning.required_tutorials": [{"id": "cli-localhost", "due_days": 14}], "sync.local_ide": "ssh_gateway", "hosting.local_forward": false, "features.file_upload": "on", "features.file_download": "on"}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT $1, p.id FROM p`, group); err != nil {
		t.Fatal(err)
	}
	rec := send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"sam@firm.example","groups":[{"group_id":"`+group+`"}]}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	day := decode[FirstDay](t, call(s, http.MethodGet, "/api/admin/pending-users/"+decode[PendingUser](t, rec).Id.String()+"/first-day", carol))
	got := day.Tutorials[0]
	var steps []string
	for _, st := range got.Steps {
		steps = append(steps, fmt.Sprintf("%s|%t|%s", st.Title, st.Included, st.Reason))
	}
	want := []string{"Install the CLI|true|", "Connect|true|", ".localhost names|false|Needs access this person does not have"}
	if got.Id != "cli-localhost" || got.Title != "Use the CLI and .localhost names" || deref(got.DueDays) != 14 || !slices.Equal(steps, want) {
		t.Errorf("%s %q due %d: %q", got.Id, got.Title, deref(got.DueDays), steps)
	}
}

// Spec §4.2: the import's preview says which emails the directory knows,
// which it does not yet, and which conflict, and invites nobody.
func TestTheImportPreviewLooksEachRowUp(t *testing.T) {
	s, _ := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	body := `{"csv":"email\nsam@firm.example\ntess@firm.example\ncarol@firm.example\n","apply":false}`
	rec := send(s, http.MethodPost, "/api/admin/pending-users/import", body, carol)
	var got []string
	for _, r := range decode[ImportPendingUsers200JSONResponse](t, rec).Rows {
		got = append(got, fmt.Sprintf("%s %s %q", r.Status, deref(r.Lookup), deref(r.DisplayName)))
	}
	if want := []string{`ok found "Sam Singh"`, `ok not_found ""`, `error  ""`}; !slices.Equal(got, want) {
		t.Errorf("preview %q, want %q", got, want)
	}
	if list, _ := s.pending.List(t.Context()); len(list) != 0 {
		t.Errorf("the preview invited %d", len(list))
	}
}

// Spec §4.2: a group's owner takes a pending member out of their own group;
// the invitation ends only when nothing else is left in it.
func TestGroupOwnersRemoveAPendingMember(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	dave := signIn(t, s, "microsoft", "dave") // owns Research, no role
	research, trading := twoGroups(t, pool)
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_owners (group_id, user_id) VALUES ($1, $2)`, research, userID(t, pool, "Dave Diaz")); err != nil {
		t.Fatal(err)
	}
	invite := func(email, groups, roles string) PendingUser {
		rec := send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"`+email+`","groups":[`+groups+`],"roles":[`+roles+`]}`, carol)
		if rec.Code != http.StatusCreated {
			t.Fatalf("invite %s = %d %s", email, rec.Code, rec.Body)
		}
		return decode[PendingUser](t, rec)
	}
	in := func(g string) string { return `{"group_id":"` + g + `"}` }
	only := invite("sam@firm.example", in(research), "")
	both := invite("tess@firm.example", in(research)+","+in(trading), "")
	role := invite("wes@firm.example", in(research), `{"role_id":"`+roleNamed(t, s, carol, "viewer").Id.String()+`","scope":{"type":"global"}}`)
	remove := func(group string, p PendingUser) int {
		return send(s, http.MethodDelete, "/api/groups/"+group+"/pending-members/"+p.Id.String(), "", dave).Code
	}
	if code := remove(trading, both); code != http.StatusForbidden {
		t.Errorf("from a group Dave does not own = %d", code)
	}
	for _, p := range []PendingUser{only, both, role} {
		if code := remove(research, p); code != http.StatusNoContent {
			t.Fatalf("remove %s = %d", p.Email, code)
		}
	}
	if code := remove(research, both); code != http.StatusNotFound {
		t.Errorf("twice = %d", code)
	}
	for _, c := range []struct {
		p      PendingUser
		status string
		groups int
	}{{only, "revoked", 0}, {both, "pending", 1}, {role, "pending", 0}} {
		got, err := s.pending.Get(t.Context(), c.p.Id.String())
		if err != nil || got.Status != c.status || len(got.Groups) != c.groups || len(got.Roles) != len(c.p.Roles) {
			t.Errorf("%s = %+v (%v)", c.p.Email, got, err)
		}
		if c.status == "pending" && got.Version == c.p.Version {
			t.Errorf("%s: a stale edit could put the group back", c.p.Email)
		}
	}
	var audited int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM audit_events WHERE action IN ('pending_user.change', 'pending_user.revoke')`).Scan(&audited); err != nil || audited != 3 {
		t.Errorf("audited %d (%v)", audited, err)
	}
}

// Spec §4.2: pending members count toward a group's member number, which the
// groups list shows as the member list counts it.
func TestTheGroupsListCountsPendingMembers(t *testing.T) {
	s, pool := authServer(t)
	carol := signIn(t, s, "microsoft", "carol")
	research, trading := twoGroups(t, pool)
	signIn(t, s, "microsoft", "dave")
	daveID := userID(t, pool, "Dave Diaz")
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_parents (group_id, parent_group_id) VALUES ($1, $2)`, trading, research); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO group_members (group_id, user_id) VALUES ($1, $3), ($2, $3)`, research, trading, daveID); err != nil {
		t.Fatal(err)
	}
	if rec := send(s, http.MethodPost, "/api/groups/"+research+"/pending-members", `{"email":"sam@firm.example"}`, carol); rec.Code != http.StatusCreated {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	got := map[string]string{}
	for _, g := range decode[struct{ Groups []Group }](t, call(s, http.MethodGet, "/api/admin/groups", carol)).Groups {
		got[g.Id.String()] = fmt.Sprintf("%d/%d builtin=%t", deref(g.MemberCount), deref(g.PendingCount), g.Builtin)
	}
	if got[research] != "2/1 builtin=false" || got[trading] != "1/0 builtin=false" {
		t.Errorf("counts %v", got)
	}
}

// Extension spec §36.6: the message names the provider that the person signs in with.
func TestAnInvitationNamesTheFirmsOwnProvider(t *testing.T) {
	s, pool := authServer(t)
	oidcCompany(t, s, pool)
	if _, err := pool.Exec(t.Context(), `INSERT INTO role_assignments (role_id, principal_type, principal_id) SELECT id, 'oidc_group', 'iglu-admin' FROM roles WHERE name = 'admin'`); err != nil {
		t.Fatal(err)
	}
	carol := signIn(t, s, "oidc", "carol")
	rec := send(s, http.MethodPost, "/api/admin/pending-users", `{"email":"sam@firm.example"}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("the invitation = %d %s", rec.Code, rec.Body)
	}
	got := decode[PendingUser](t, call(s, http.MethodGet, "/api/admin/pending-users/"+decode[PendingUser](t, rec).Id.String(), carol))
	if want := "Sign in with your firm " + s.providerName("oidc") + " account, sam@firm.example."; !strings.Contains(deref(got.InviteMessage), want) || strings.Contains(*got.InviteMessage, "Microsoft") {
		t.Errorf("the message = %q, want %q in it", deref(got.InviteMessage), want)
	}
}
