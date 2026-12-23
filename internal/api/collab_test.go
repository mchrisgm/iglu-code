package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/collab"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// collabIgloo is Alice's running igloo on a server whose policies let her work
// with anyone there. ents are her policies, to change.
func collabIgloo(t *testing.T, s *Server, pool *pgxpool.Pool) (id string, ents map[string]string, wall *bool) {
	t.Helper()
	id, _, wall = sharedIgloo(t, s, pool)
	ents = map[string]string{"collab.collaboration": `"pair"`, "collab.audience": `"any_user"`, "collab.pair_terminal": `true`, "collab.max_minutes": `240`}
	s.collab = collab.New(pool)
	s.collab.Host = func() (collab.Host, error) { return collab.Host{URL: "http://127.0.0.1:8100"}, nil }
	s.collab.Entitlements = func(context.Context, string) (map[string]json.RawMessage, error) {
		out := map[string]json.RawMessage{}
		for k, v := range ents {
			out[k] = json.RawMessage(v)
		}
		return out, nil
	}
	s.collab.InScope, s.collab.People = s.sharing.InScope, s.sharing.People
	s.collab.Barred = func(context.Context, string, string, string) (bool, error) { return *wall, nil }
	s.collab.Blocked = func(context.Context, string, string, string) {}
	s.collab.Tickets = func(context.Context) (bool, bool, error) { return false, false, nil }
	return id, ents, wall
}

// guestsOf says who is in a session, as "Bob Brown pair joined".
func guestsOf(x *CollabSession) string {
	if x == nil {
		return "no session"
	}
	out := []string{}
	for _, g := range x.Guests {
		in := " invited"
		if g.Joined {
			in = " joined"
		}
		out = append(out, g.Name+" "+string(g.Role)+in)
	}
	return strings.Join(out, ", ")
}

// Spec §12.19: the owner invites, a guest joins and leaves, the owner changes
// what they may do, takes them out and ends it, and each is audited.
func TestAGuestJoinsAnIgloo(t *testing.T) {
	s, pool := authServer(t)
	alice, bob, carol := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "carol")
	id, _, wall := collabIgloo(t, s, pool)
	bobID, carolID := userID(t, pool, "Bob Brown"), userID(t, pool, "Carol Clark")
	path := "/api/igloos/" + id + "/collab-sessions"
	invite := `{"user_ids":["` + bobID + `"],"role":"pair","minutes":60}`

	for name, who := range map[string]*http.Cookie{"another person": bob, "an admin": carol} {
		for what, got := range map[string]int{"state": call(s, http.MethodGet, path, who).Code, "people": call(s, http.MethodGet, path+"/people?q=bob", who).Code, "invite": send(s, http.MethodPost, path, invite, who).Code} {
			if got != http.StatusNotFound {
				t.Errorf("%s of Alice's igloo for %s = %d, want 404", what, name, got)
			}
		}
	}
	state := decode[IglooCollab](t, call(s, http.MethodGet, path, alice))
	if state.Mode != "pair" || !state.Terminals || state.MaxMinutes != 240 || state.MaxGuests != collab.MaxGuests || state.Session != nil || len(state.LockedTutorials)+len(state.Requests) != 0 || state.Approval {
		t.Fatalf("before anyone is invited: %+v", state)
	}
	people := decode[ListCollabPeople200JSONResponse](t, call(s, http.MethodGet, path+"/people?q=bob", alice)).People
	if len(people) != 1 || people[0].Name != "Bob Brown" || !people[0].Outside {
		t.Fatalf("people = %+v", people)
	}
	for name, tt := range map[string]struct {
		body string
		want int
	}{
		"nobody":   {`{"user_ids":[],"role":"pair","minutes":60}`, http.StatusUnprocessableEntity},
		"no role":  {strings.Replace(invite, `"pair"`, `"owner"`, 1), http.StatusUnprocessableEntity},
		"too long": {strings.Replace(invite, `:60}`, `:241}`, 1), http.StatusUnprocessableEntity},
	} {
		if rec := send(s, http.MethodPost, path, tt.body, alice); rec.Code != tt.want {
			t.Errorf("%s = %d %s, want %d", name, rec.Code, rec.Body, tt.want)
		}
	}

	rec := send(s, http.MethodPost, path, invite, alice)
	if state = decode[IglooCollab](t, rec); rec.Code != http.StatusCreated || guestsOf(state.Session) != "Bob Brown pair invited" || !state.Session.Mine {
		t.Fatalf("invite = %d %s", rec.Code, rec.Body)
	}
	session := state.Session.Id.String()
	told := notices(t, s, bob, "")
	if told.Unread != 1 || told.Notifications[0].Kind != "collab.invited" || told.Notifications[0].Title != "Alice Adams invited you to work in the igloo risk" ||
		told.Notifications[0].Link != "/sessions/"+session || told.Notifications[0].Body != "You can join for 1 hour." {
		t.Fatalf("Bob's notices = %+v", told)
	}
	one := "/api/collab-sessions/" + session
	if got := decode[ListCollabSessions200JSONResponse](t, call(s, http.MethodGet, "/api/collab-sessions", bob)).Sessions; len(got) != 1 || got[0].Owner.Name != "Alice Adams" || got[0].You == nil || got[0].You.Joined || got[0].Mine {
		t.Fatalf("Bob's sessions = %+v", got)
	}
	for what, got := range map[string]int{"sees": call(s, http.MethodGet, one, carol).Code, "joins": send(s, http.MethodPost, one+"/join", "", carol).Code, "ends": send(s, http.MethodPost, one+"/end", "", carol).Code} {
		if got != http.StatusNotFound {
			t.Errorf("Carol, who is not invited, %s it: %d", what, got)
		}
	}

	in := decode[CollabSession](t, send(s, http.MethodPost, one+"/join", "", bob))
	if in.You == nil || !in.You.Joined || !in.You.Terminal || guestsOf(&in) != "Bob Brown pair joined" {
		t.Fatalf("Bob joined = %+v", in)
	}
	send(s, http.MethodPost, one+"/join", "", bob) // again, which is no news
	for what, got := range map[string]int{
		"makes himself a watcher": send(s, http.MethodPut, one+"/participants/"+bobID, `{"role":"watch"}`, bob).Code, "ends it": send(s, http.MethodPost, one+"/end", "", bob).Code,
		"takes Carol out": call(s, http.MethodDelete, one+"/participants/"+carolID, bob).Code,
	} {
		if got != http.StatusForbidden {
			t.Errorf("Bob %s: %d, want 403", what, got)
		}
	}
	if got := decode[CollabSession](t, send(s, http.MethodPut, one+"/participants/"+bobID, `{"role":"watch"}`, alice)); guestsOf(&got) != "Bob Brown watch joined" || got.Guests[0].Terminal {
		t.Errorf("as a watcher: %+v", got.Guests)
	}
	if got := call(s, http.MethodDelete, one+"/participants/"+bobID, bob).Code; got != http.StatusNoContent {
		t.Fatalf("Bob leaves = %d", got)
	}
	send(s, http.MethodPost, one+"/join", "", bob)

	// A barrier that comes between them closes it to him, and Alice sees why.
	*wall = true
	if got := call(s, http.MethodGet, one, bob).Code; got != http.StatusNotFound {
		t.Errorf("Bob across a barrier = %d", got)
	}
	if got := decode[IglooCollab](t, call(s, http.MethodGet, path, alice)).Session; got == nil || !got.Guests[0].Blocked {
		t.Errorf("Alice sees %+v", got)
	}
	*wall = false

	if got := call(s, http.MethodDelete, one+"/participants/"+bobID, alice).Code; got != http.StatusNoContent {
		t.Fatalf("Alice takes him out = %d", got)
	}
	if got := send(s, http.MethodPost, one+"/join", "", bob).Code; got != http.StatusNotFound {
		t.Errorf("Bob comes back after that = %d", got)
	}
	send(s, http.MethodPost, path, strings.Replace(strings.Replace(invite, bobID, carolID, 1), "pair", "watch", 1), alice)
	if got := call(s, http.MethodDelete, one+"/participants/"+carolID, carol).Code; got != http.StatusNoContent {
		t.Errorf("Carol says no = %d", got)
	}
	if got := send(s, http.MethodPost, one+"/end", "", alice).Code; got != http.StatusNoContent {
		t.Errorf("Alice ends it = %d", got)
	}
	if got := send(s, http.MethodPost, one+"/end", "", alice).Code; got != http.StatusNotFound {
		t.Errorf("Alice ends it twice = %d", got)
	}
	want := []string{"collab.invite pair", "collab.join pair", "collab.role watch", "collab.leave watch", "collab.join watch", "collab.remove watch", "collab.invite watch", "collab.leave watch", "collab.end "}
	if got := auditedAs(t, pool, "collab.", "role"); !slices.Equal(got, want) {
		t.Errorf("audited %q, want %q", got, want)
	}
	if got := auditedAs(t, pool, "collab.leave", "reason"); !slices.Equal(got, []string{"collab.leave left", "collab.leave declined"}) {
		t.Errorf("left as %q", got)
	}
}

// Spec §19.5: the live console lists the guests who are in an igloo, and
// whoever controls the owner's igloos takes one out there.
func TestTheConsoleTakesAGuestOut(t *testing.T) {
	s, pool := authServer(t)
	alice, bob, carol, dave := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "carol"), signIn(t, s, "microsoft", "dave")
	id, _, _ := collabIgloo(t, s, pool)
	bobID := userID(t, pool, "Bob Brown")
	state := decode[IglooCollab](t, send(s, http.MethodPost, "/api/igloos/"+id+"/collab-sessions", `{"user_ids":["`+bobID+`"],"role":"pair","minutes":60}`, alice))
	one := "/api/collab-sessions/" + state.Session.Id.String()
	shown := func() string {
		t.Helper()
		rows, err := store.New(pool).LiveIgloos(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if r.ID.String() == id {
				return string(r.Guests)
			}
		}
		return "no igloo"
	}
	if got := shown(); got != "[]" {
		t.Errorf("before Bob joins the console shows %s", got)
	}
	send(s, http.MethodPost, one+"/join", "", bob)
	for _, want := range []string{`"kind": "collaboration"`, `"app": "pair"`, `"user": "Bob Brown"`, state.Session.Id.String()} {
		if got := shown(); !strings.Contains(got, want) {
			t.Errorf("the console shows %s, without %s", got, want)
		}
	}
	if got := call(s, http.MethodDelete, one+"/participants/"+bobID, dave).Code; got != http.StatusNotFound {
		t.Errorf("Dave, who controls nothing, takes him out = %d", got)
	}
	if got := call(s, http.MethodDelete, one+"/participants/"+bobID, carol).Code; got != http.StatusNoContent {
		t.Fatalf("Carol takes him out = %d", got)
	}
	if got := call(s, http.MethodGet, one, bob).Code; got != http.StatusNotFound {
		t.Errorf("Bob still sees the session: %d", got)
	}
	if got := auditedAs(t, pool, "collab.remove", "owner"); !slices.Equal(got, []string{"collab.remove " + userID(t, pool, "Alice Adams")}) {
		t.Errorf("audited %q", got)
	}
}

// Spec §12.19: a guest sees the igloo's files read only while they are in it,
// with the same names hidden as in a share, and so does whoever watches RStudio.
func TestAGuestReadsTheFiles(t *testing.T) {
	s, pool := authServer(t)
	alice, bob, carol := signIn(t, s, "microsoft", "alice"), signIn(t, s, "microsoft", "bob"), signIn(t, s, "microsoft", "carol")
	id, _, wall := collabIgloo(t, s, pool)
	bobID := userID(t, pool, "Bob Brown")
	state := decode[IglooCollab](t, send(s, http.MethodPost, "/api/igloos/"+id+"/collab-sessions", `{"user_ids":["`+bobID+`"],"role":"watch","minutes":60}`, alice))
	one, view := "/api/collab-sessions/"+state.Session.Id.String(), "/api/shared-with-me/"+state.Session.Id.String()

	for name, who := range map[string]*http.Cookie{"Bob, who has not joined": bob, "Carol, who is not invited": carol, "Alice, whose igloo it is": alice} {
		if got := call(s, http.MethodGet, view+"/files", who).Code; got != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", name, got)
		}
	}
	in := decode[CollabSession](t, send(s, http.MethodPost, one+"/join", "", bob))
	if in.Apps == nil || !slices.Contains(*in.Apps, CollabSessionAppsFiles) || slices.Contains(*in.Apps, CollabSessionAppsTerminal) {
		t.Errorf("a watcher may open %v", in.Apps)
	}
	if v := decode[SharedView](t, call(s, http.MethodGet, view, bob)); v.Kind != "guest" || v.IglooName != "risk" || v.State != "ready" || v.Opens || v.IglooId != nil {
		t.Errorf("Bob's view = %+v", v)
	}
	if got := decode[ListSharedWithMe200JSONResponse](t, call(s, http.MethodGet, "/api/shared-with-me", bob)).Views; len(got) != 0 {
		t.Errorf("a live session is listed with the shares: %+v", got)
	}
	if got := entryNames(t, decode[ListSharedFiles200JSONResponse](t, call(s, http.MethodGet, view+"/files?path=config", bob))); len(got) != 0 {
		t.Errorf("hidden names are listed: %v", got)
	}
	if got := call(s, http.MethodGet, view+"/file?path=config/.env", bob).Code; got != http.StatusNotFound {
		t.Errorf("a hidden file = %d", got)
	}
	if got := call(s, http.MethodGet, view+"/file?path=notes.md", bob).Code; got != http.StatusOK {
		t.Errorf("a file = %d", got)
	}
	if got := auditedAs(t, pool, "collab.view", "path"); !slices.Equal(got, []string{"collab.view notes.md"}) {
		t.Errorf("audited %q", got)
	}
	*wall = true
	if got := call(s, http.MethodGet, view+"/file?path=notes.md", bob).Code; got != http.StatusNotFound {
		t.Errorf("across a barrier = %d", got)
	}
	*wall = false
	call(s, http.MethodDelete, one+"/participants/"+bobID, alice)
	if got := call(s, http.MethodGet, view+"/file?path=notes.md", bob).Code; got != http.StatusNotFound {
		t.Errorf("after Alice took him out = %d", got)
	}
}

// Spec §29.3: tutorials can unlock inviting others.
func TestTutorialsUnlockInvitingOthers(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "bob")
	id, ents, _ := collabIgloo(t, s, pool)
	ents["collab.require_tutorials"] = `["handling-firm-data"]`
	path := "/api/igloos/" + id + "/collab-sessions"
	state := decode[IglooCollab](t, call(s, http.MethodGet, path, alice))
	if len(state.LockedTutorials) != 1 || state.LockedTutorials[0].Title != "Handling firm data in Iglu" {
		t.Fatalf("locked by %+v", state.LockedTutorials)
	}
	rec := send(s, http.MethodPost, path, `{"user_ids":["`+userID(t, pool, "Bob Brown")+`"],"role":"pair","minutes":60}`, alice)
	if rec.Code != http.StatusForbidden || decode[Error](t, rec).Error != "tutorials" {
		t.Errorf("invited anyway: %d %s", rec.Code, rec.Body)
	}
}

// Spec §13.5: an invitation to someone in none of the owner's groups waits for
// its ticket. Approved, it goes out by itself.
func TestATicketDecidesAnInvitationOutsideTheOwnersGroups(t *testing.T) {
	s, fake, pool := ticketServer(t)
	clock := ticketClock(s)
	carol := signIn(t, s, "microsoft", "carol")
	ticketsFor(t, s, carol, "collab_invite", "ticket")
	alice := signIn(t, s, "microsoft", "alice")
	signIn(t, s, "microsoft", "bob")
	signIn(t, s, "microsoft", "dave")
	signIn(t, s, "microsoft", "erin")
	id, ents, _ := collabIgloo(t, s, pool)
	s.collab.Tickets = s.tickets.For(ticketing.CollabInvite)
	run(t, pool, `WITH g AS (INSERT INTO groups (name) VALUES ('Desk') RETURNING id) INSERT INTO group_members (group_id, user_id) SELECT g.id, u.id FROM g, users u WHERE u.display_name IN ('Alice Adams', 'Bob Brown')`)
	path := "/api/igloos/" + id + "/collab-sessions"
	ask := func(who, reason string) *IglooCollab {
		t.Helper()
		rec := send(s, http.MethodPost, path, `{"user_ids":["`+userID(t, pool, who)+`"],"role":"pair","minutes":60,"reason":"`+reason+`"}`, alice)
		if rec.Code == http.StatusUnprocessableEntity {
			return nil
		}
		return new(decode[IglooCollab](t, rec))
	}
	if got := ask("Dave Diaz", ""); got != nil {
		t.Errorf("without a reason: %+v", got)
	}
	got := ask("Dave Diaz", "He wrote the pricing library")
	if got == nil || !got.Approval || got.Session != nil || len(got.Requests) != 1 || got.Requests[0].Status != "pending" || got.Requests[0].Name != "Dave Diaz" {
		t.Fatalf("asked for Dave: %+v", got)
	}
	if got := ask("Bob Brown", ""); got == nil || guestsOf(got.Session) != "Bob Brown pair invited" {
		t.Errorf("Bob, of her own group: %+v", got)
	}
	ask("Erin Evans", "She checks the numbers")
	clock.pass(t, 0)
	of := func(who string) string {
		return ticketOf(t, pool, one(t, pool, `SELECT q.id::text FROM collab_requests q JOIN users u ON u.id = q.user_id WHERE u.display_name = $1 ORDER BY q.created_at DESC LIMIT 1`, who))
	}
	got = new(decode[IglooCollab](t, call(s, http.MethodGet, path, alice)))
	if len(got.Requests) != 2 || got.Requests[1].Ticket == nil || !got.Requests[1].Ticket.Decides || *got.Requests[1].Ticket.Number != of("Dave Diaz") {
		t.Errorf("Alice sees %+v", got.Requests)
	}
	if d, ok := fake.Tickets()[0].Fields["short_description"].(string); !ok || !strings.Contains(d, "to work in risk, for 60 minutes") {
		t.Errorf("a ticket says %q", d)
	}
	by := ticketing.Person{Name: "Alex Smith", Logins: []string{"alex@partner.example"}}
	for who, decision := range map[string]string{"Dave Diaz": "approved", "Erin Evans": "rejected"} {
		if err := fake.Decide(of(who), by, decision); err != nil {
			t.Fatal(err)
		}
	}
	clock.pass(t, 3*time.Minute)
	got = new(decode[IglooCollab](t, call(s, http.MethodGet, path, alice)))
	if guestsOf(got.Session) != "Bob Brown pair invited, Dave Diaz pair invited" {
		t.Errorf("after the decisions: %s", guestsOf(got.Session))
	}
	told := []string{}
	for _, n := range notices(t, s, alice, "").Notifications {
		told = append(told, n.Title)
	}
	slices.Sort(told)
	if !slices.Equal(told, []string{"Dave Diaz is invited into risk", "You may not invite Erin Evans into risk"}) {
		t.Errorf("Alice was told %q", told)
	}
	if got := auditedAs(t, pool, "collab.approve", "ticket"); !slices.Equal(got, []string{"collab.approve " + of("Dave Diaz")}) {
		t.Errorf("audited %q", got)
	}

	// A tutorial that her policies ask for since then comes first.
	ask("Erin Evans", "The numbers are ready")
	clock.pass(t, 6*time.Minute)
	ents["collab.require_tutorials"] = `["handling-firm-data"]`
	if err := fake.Decide(of("Erin Evans"), by, "approved"); err != nil {
		t.Fatal(err)
	}
	clock.pass(t, 9*time.Minute)
	got = new(decode[IglooCollab](t, call(s, http.MethodGet, path, alice)))
	if guests := guestsOf(got.Session); strings.Contains(guests, "Erin") || len(got.Requests) != 2 || got.Requests[0].Name != "Erin Evans" || got.Requests[0].Status != "approved" {
		t.Errorf("past the tutorials: %s, %+v", guests, got.Requests)
	}
	if n := notices(t, s, alice, "").Notifications[0]; n.Title != "You may invite Erin Evans into risk" || !strings.Contains(n.Body, "Pass the tutorials") {
		t.Errorf("Alice was told %q: %q", n.Title, n.Body)
	}
}
