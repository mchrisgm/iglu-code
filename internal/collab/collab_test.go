package collab

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/sharing"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// world is an owner, two people of their team and one outside it, and a
// running igloo.
type world struct {
	t                     *testing.T
	pool                  *pgxpool.Pool
	svc                   *Service
	alice, bob, bea, carl string
	igloo                 store.Igloo
	ents                  map[string]string // Alice's
	barred                map[string]bool   // guests, from Alice; or two people's ids, from each other
	made, decides         bool
	stopped, audited      []string
	now                   time.Time
	server                string // the collaboration server's address
}

func newWorld(t *testing.T) *world {
	t.Helper()
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, pool: pool, now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC), barred: map[string]bool{},
		ents: map[string]string{"collab.collaboration": `"pair"`, "collab.audience": `"same_group"`, "collab.pair_terminal": `true`, "collab.max_minutes": `240`}}
	for name, id := range map[string]*string{"Alice": &w.alice, "Bob": &w.bob, "Bea": &w.bea, "Carl": &w.carl} {
		*id = w.one(`INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name)
	}
	w.read(w.one(`INSERT INTO igloos (owner_id, name, status, settings_json) VALUES ($1, 'risk', 'running',
		'{"network.network_mode": "allowlist", "features.terminal": true}') RETURNING id::text`, w.alice))
	w.server = "http://127.0.0.1:8100"
	w.svc = New(pool)
	w.svc.Now = func() time.Time { return w.now }
	w.svc.Entitlements = func(context.Context, string) (map[string]json.RawMessage, error) {
		out := map[string]json.RawMessage{}
		for k, v := range w.ents {
			out[k] = json.RawMessage(v)
		}
		return out, nil
	}
	w.svc.InScope = func(_ context.Context, scope, _, user string) (bool, error) {
		return scope == "any_user" || user != w.carl, nil
	}
	w.svc.Barred = func(_ context.Context, other, guest, _ string) (bool, error) {
		return w.barred[guest] && other == w.alice || w.barred[other+guest] || w.barred[guest+other], nil
	}
	w.svc.People = func(_ context.Context, _ store.Igloo, scope, _ string) (out []sharing.Person, _ error) {
		for _, id := range []string{w.bea, w.bob, w.carl} {
			if (id != w.carl || scope == "any_user") && !w.barred[id] {
				out = append(out, sharing.Person{ID: id, Name: w.name(id)})
			}
		}
		return out, nil
	}
	w.svc.Blocked = func(_ context.Context, actor, other, purpose string) {
		w.stopped = append(w.stopped, w.name(actor)+" "+w.name(other)+" "+purpose)
	}
	w.svc.Tickets = func(context.Context) (bool, bool, error) { return w.made, w.decides, nil }
	w.svc.Host = func() (Host, error) { return Host{URL: w.server, Key: []byte("0123456789abcdef0123456789abcdef")}, nil }
	w.svc.Hidden = func() ([]string, error) { return []string{"*.pem"}, nil }
	w.svc.Audit = func(_ context.Context, e audit.Event) error {
		what := e.Action + " " + e.Details["reason"].(string)
		if id, ok := e.Details["user_id"].(string); ok {
			what += " " + w.name(id)
		}
		w.audited = append(w.audited, what)
		return nil
	}
	return w
}

func (w *world) one(sql string, args ...any) (out string) {
	w.t.Helper()
	if err := w.pool.QueryRow(w.t.Context(), sql, args...).Scan(&out); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	return out
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if _, err := w.pool.Exec(w.t.Context(), sql, args...); err != nil {
		w.t.Fatalf("%s: %v", sql, err)
	}
	w.read(w.igloo.ID.String())
}

func (w *world) read(id string) {
	w.t.Helper()
	ig, err := store.New(w.pool).IglooByID(w.t.Context(), uuid(id))
	if err != nil {
		w.t.Fatal(err)
	}
	w.igloo = ig
}

func (w *world) name(id string) string {
	return w.one(`SELECT display_name FROM users WHERE id = $1`, id)
}

func (w *world) invite(role string, minutes int, who ...string) Invited {
	w.t.Helper()
	in, err := w.svc.Invite(w.t.Context(), w.igloo, Invitation{People: who, Role: role, Minutes: minutes})
	if err != nil {
		w.t.Fatal(err)
	}
	return in
}

func (w *world) join(who, session string) Session {
	w.t.Helper()
	x, _, err := w.svc.Join(w.t.Context(), who, session)
	if err != nil {
		w.t.Fatalf("%s cannot join: %v", w.name(who), err)
	}
	return x
}

// may says what a person may do in the igloo now.
func (w *world) may(who string) string {
	w.t.Helper()
	a, ok, err := w.svc.Guest(w.t.Context(), who, w.igloo.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	if !ok {
		return "nothing"
	}
	if slices.Contains(a.Apps, "terminal") {
		return a.Role + " with terminals"
	}
	return a.Role
}

func (w *world) sweep(want ...string) {
	w.t.Helper()
	w.audited = nil
	if err := w.svc.Sweep(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
	slices.Sort(w.audited)
	if !slices.Equal(w.audited, want) {
		w.t.Errorf("the sweep recorded %q, want %q", w.audited, want)
	}
}

func TestAGuestHoldsTheirRoleOnlyWhileTheyAreIn(t *testing.T) {
	w := newWorld(t)
	in := w.invite(Pair, 60, w.bob)
	if len(in.Guests) != 1 || in.Guests[0].Name != "Bob" || !in.Guests[0].EndsAt.Equal(w.now.Add(time.Hour)) || len(in.Waiting) != 0 {
		t.Fatalf("the invitation came out as %+v", in)
	}
	if got := w.may(w.bob); got != "nothing" {
		t.Errorf("before joining Bob may %s", got)
	}
	x := w.join(w.bob, in.Session)
	if g, _ := x.Guest(w.bob); !g.Here() {
		t.Errorf("Bob joined and is not here: %+v", g)
	}
	if got := w.may(w.bob); got != "pair with terminals" {
		t.Errorf("Bob may %s", got)
	}
	if got := w.may(w.bea); got != "nothing" {
		t.Errorf("Bea was not invited and may %s", got)
	}
	if _, fresh, err := w.svc.Join(t.Context(), w.bob, in.Session); err != nil || fresh {
		t.Errorf("joining twice: %v, fresh %v", err, fresh)
	}
	if _, _, err := w.svc.Leave(t.Context(), w.bob, in.Session); err != nil {
		t.Fatal(err)
	}
	if got := w.may(w.bob); got != "nothing" {
		t.Errorf("after leaving Bob may %s", got)
	}
	w.join(w.bob, in.Session) // they may come back
	w.now = w.now.Add(time.Hour)
	if got := w.may(w.bob); got != "nothing" {
		t.Errorf("after their time Bob may %s", got)
	}
	w.sweep("collab.end empty", "collab.leave expired Bob")
	if x, err := w.svc.Of(t.Context(), w.igloo.ID); err != nil || x != nil {
		t.Errorf("the session is still there: %+v, %v", x, err)
	}
}

func TestTheOwnersPoliciesHoldAtEveryCheck(t *testing.T) {
	w := newWorld(t)
	in := w.invite(Pair, 60, w.bob, w.bea)
	w.join(w.bob, in.Session)
	for _, c := range []struct{ key, value, want string }{
		{"collab.pair_terminal", `false`, "pair"},
		{"collab.collaboration", `"watch"`, "watch"},
		{"collab.collaboration", `"off"`, "nothing"},
	} {
		was := w.ents[c.key]
		w.ents[c.key] = c.value
		if got := w.may(w.bob); got != c.want {
			t.Errorf("with %s %s Bob may %s, want %s", c.key, c.value, got, c.want)
		}
		w.ents[c.key] = was
	}
	w.exec(`UPDATE igloos SET settings_json = settings_json || '{"collab.collaboration": "watch"}' WHERE id = $1`, w.igloo.ID)
	if got := w.may(w.bob); got != "watch" {
		t.Errorf("in an igloo set to watch Bob may %s", got)
	}
	w.exec(`UPDATE igloos SET settings_json = settings_json - 'collab.collaboration' WHERE id = $1`, w.igloo.ID)
	w.barred[w.bob], w.barred[w.bea] = true, true
	if got := w.may(w.bob); got != "nothing" {
		t.Errorf("across a barrier Bob may %s", got)
	}
	if _, _, err := w.svc.Join(t.Context(), w.bea, in.Session); !errors.Is(err, ErrNotFound) {
		t.Errorf("Bea joins across a barrier: %v", err)
	}
	if got := strings.Join(w.stopped, "; "); got != "Bea Alice collaborate" {
		t.Errorf("the barrier recorded %q", got)
	}
	if all, err := w.svc.With(t.Context(), w.bob); err != nil || len(all) != 0 {
		t.Errorf("Bob still sees %d sessions, %v", len(all), err)
	}
	w.sweep("collab.leave access Bob")
	w.ents["collab.collaboration"] = `"off"`
	w.sweep("collab.end policy")
}

func TestWhoMayNotBeInvited(t *testing.T) {
	w := newWorld(t)
	gone := w.one(`INSERT INTO users (display_name, status, suspended_reason) VALUES ('Gone', 'suspended', 'manual') RETURNING id::text`)
	try := func(name, field, says string, in Invitation, change func()) {
		t.Helper()
		ents, ig := w.ents, w.igloo
		w.ents = map[string]string{}
		for k, v := range ents {
			w.ents[k] = v
		}
		if change != nil {
			change()
		}
		_, err := w.svc.Invite(t.Context(), w.igloo, in)
		if no, ok := errors.AsType[*Problem](err); !ok || no.Field != field || !strings.Contains(no.Message, says) {
			t.Errorf("%s: %v, want %q on %q", name, err, says, field)
		}
		w.ents, w.igloo = ents, ig
	}
	ok := Invitation{People: []string{w.bob}, Role: Watch, Minutes: 30}
	with := func(f func(*Invitation)) Invitation { in := ok; f(&in); return in }
	try("policy off", "", "policies do not let you", ok, func() { w.ents["collab.collaboration"] = `"off"` })
	try("no policy", "", "policies do not let you", ok, func() { delete(w.ents, "collab.collaboration") })
	try("no time", "", "no time", ok, func() { w.ents["collab.max_minutes"] = `0` })
	try("off here", "", "this igloo's settings", ok, func() { w.igloo.SettingsJson = []byte(`{"collab.collaboration": "off"}`) })
	try("saved", "", "Start it first", ok, func() { w.igloo.Status = "saved" })
	try("cut off", "", "Start it first", ok, func() { w.igloo.NetworkCutAt = at(w.now) })
	try("more than watching", "role", "let others watch", with(func(in *Invitation) { in.Role = Pair }), func() { w.ents["collab.collaboration"] = `"watch"` })
	try("unknown role", "role", "watch or work", with(func(in *Invitation) { in.Role = "own" }), nil)
	try("too long", "minutes", "240 minutes", with(func(in *Invitation) { in.Minutes = 241 }), nil)
	try("no time asked", "minutes", "240 minutes", with(func(in *Invitation) { in.Minutes = 0 }), nil)
	try("nobody", "user_ids", "Choose who", with(func(in *Invitation) { in.People = nil }), nil)
	for name, who := range map[string]string{"the owner": w.alice, "another team": w.carl, "suspended": gone, "no such person": "x"} {
		try(name, "user_ids", "cannot invite", with(func(in *Invitation) { in.People = []string{w.bob, who} }), nil)
	}
	w.barred[w.bob] = true
	try("across a barrier", "user_ids", "cannot invite", ok, nil)
	if got := strings.Join(w.stopped, "; "); got != "Alice Bob collaborate" {
		t.Errorf("the barrier recorded %q", got)
	}
	if n := w.one(`SELECT count(*)::text FROM collab_sessions`); n != "0" {
		t.Errorf("refusals opened %s sessions", n)
	}
}

func TestASessionHasRoomForTenGuests(t *testing.T) {
	w := newWorld(t)
	var many []string
	for range MaxGuests {
		many = append(many, w.one(`INSERT INTO users (display_name) VALUES ('Guest') RETURNING id::text`))
	}
	w.invite(Watch, 30, many...)
	if _, err := w.svc.Invite(t.Context(), w.igloo, Invitation{People: []string{w.bob}, Role: Watch, Minutes: 30}); err == nil || !strings.Contains(err.Error(), "room for 10") {
		t.Errorf("an eleventh guest: %v", err)
	}
	w.invite(Watch, 60, many[0]) // more time for one who is in it takes no room
}

func TestASessionLastsNoLongerThanThePolicyLets(t *testing.T) {
	w := newWorld(t)
	w.ents["collab.max_minutes"] = `60`
	w.invite(Watch, 60, w.bob)
	start := w.now
	w.now = w.now.Add(45 * time.Minute)
	in := w.invite(Watch, 60, w.bea)
	if !in.Guests[0].EndsAt.Equal(start.Add(time.Hour)) {
		t.Errorf("Bea may stay until %v, past the session's end", in.Guests[0].EndsAt)
	}
	w.now = start.Add(time.Hour)
	w.sweep("collab.end expired")
	w.invite(Watch, 60, w.bea) // a new session can start
}

func TestAnInvitationOutsideTheGroupsWaitsForItsTicket(t *testing.T) {
	w := newWorld(t)
	w.ents["collab.audience"] = `"any_user"`
	outside := Invitation{People: []string{w.bob, w.carl}, Role: Pair, Minutes: 60}
	w.invite(Pair, 60, w.carl) // no tickets: it goes out at once, with no request
	if n := w.one(`SELECT count(*)::text FROM collab_requests`); n != "0" {
		t.Errorf("%s requests without tickets", n)
	}
	w.made = true
	w.invite(Pair, 60, w.carl)
	if got := w.one(`SELECT outcome || ' ' || open || ' ' || settled || ' ' || (detail ->> 'to') FROM ticket_requests WHERE kind = 'collab_invite'`); got != "sent false true Carl" {
		t.Errorf("a ticket would be about %q", got)
	}
	x, err := w.svc.Of(t.Context(), w.igloo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.svc.End(t.Context(), *x); err != nil {
		t.Fatal(err)
	}

	w.decides = true
	if _, err := w.svc.Invite(t.Context(), w.igloo, outside); err == nil || !strings.Contains(err.Error(), "Say why") {
		t.Errorf("without a reason: %v", err)
	}
	outside.Reason = "He knows the model."
	in, err := w.svc.Invite(t.Context(), w.igloo, outside)
	if err != nil || len(in.Guests) != 1 || in.Guests[0].Name != "Bob" || len(in.Waiting) != 1 || in.Waiting[0].Name != "Carl" {
		t.Fatalf("the invitation came out as %+v, %v", in, err)
	}
	if _, _, err := w.svc.Join(t.Context(), w.carl, in.Session); !errors.Is(err, ErrNotFound) {
		t.Errorf("Carl joins before the ticket's decision: %v", err)
	}
	if _, err := w.svc.Decide(t.Context(), in.Waiting[0].ID, w.bea, true); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.Decide(t.Context(), in.Waiting[0].ID, w.bea, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("decided twice: %v", err)
	}
	more := Invitation{People: []string{w.carl}, Role: Pair, Minutes: 61, Reason: "More time."}
	if in, err := w.svc.Invite(t.Context(), w.igloo, more); err != nil || len(in.Waiting) != 1 {
		t.Errorf("more than the ticket allowed: %+v, %v", in, err)
	}
	w.invite(Watch, 60, w.carl)
	x, _ = w.svc.Of(t.Context(), w.igloo.ID)
	if _, err := w.svc.SetRole(t.Context(), *x, w.carl, Pair); err != nil {
		t.Errorf("the ticket allowed pairing: %v", err)
	}
	w.now = w.now.Add(approvedFor + time.Second)
	if in, err := w.svc.Invite(t.Context(), w.igloo, Invitation{People: []string{w.carl}, Role: Watch, Minutes: 60, Reason: "Again."}); err == nil && len(in.Guests) > 0 {
		t.Errorf("an old approval still counts: %+v", in)
	}
}

func TestRaisingARoleNeedsTheTicketToo(t *testing.T) {
	w := newWorld(t)
	w.ents["collab.audience"], w.made, w.decides = `"any_user"`, true, true
	in, err := w.svc.Invite(t.Context(), w.igloo, Invitation{People: []string{w.carl}, Role: Watch, Minutes: 60, Reason: "A review."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.Decide(t.Context(), in.Waiting[0].ID, "", true); err != nil {
		t.Fatal(err)
	}
	w.invite(Watch, 60, w.carl)
	w.invite(Watch, 60, w.bob)
	x, err := w.svc.Of(t.Context(), w.igloo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.SetRole(t.Context(), *x, w.carl, Pair); err == nil || !strings.Contains(err.Error(), "needs approval") {
		t.Errorf("Carl was approved to watch and now pairs: %v", err)
	}
	if _, err := w.svc.SetRole(t.Context(), *x, w.bob, Pair); err != nil {
		t.Errorf("Bob is in the team: %v", err)
	}
	w.join(w.bob, x.ID)
	if got := w.may(w.bob); got != "pair with terminals" {
		t.Errorf("Bob may %s", got)
	}
	w.ents["collab.collaboration"] = `"watch"`
	x, _ = w.svc.Of(t.Context(), w.igloo.ID)
	if _, err := w.svc.SetRole(t.Context(), *x, w.bob, Pair); err == nil {
		t.Error("a role above the policy was given")
	}
}

func TestTheOwnerEndsWhatTheyStarted(t *testing.T) {
	w := newWorld(t)
	in := w.invite(Pair, 60, w.bob, w.bea)
	w.join(w.bob, in.Session)
	x := w.join(w.bea, in.Session)
	if was, err := w.svc.Remove(t.Context(), x, w.bob); err != nil || was.Name != "Bob" || w.may(w.bob) != "nothing" {
		t.Errorf("removing Bob: %+v, %v, he may %s", was, err, w.may(w.bob))
	}
	if _, _, err := w.svc.Join(t.Context(), w.bob, in.Session); !errors.Is(err, ErrNotFound) {
		t.Errorf("someone who was removed comes back: %v", err)
	}
	if err := w.svc.End(t.Context(), x); err != nil || w.may(w.bea) != "nothing" {
		t.Errorf("ending: %v, Bea may %s", err, w.may(w.bea))
	}
	if err := w.svc.End(t.Context(), x); !errors.Is(err, ErrNotFound) {
		t.Errorf("ending twice: %v", err)
	}
	in = w.invite(Pair, 60, w.bob)
	if _, _, err := w.svc.Leave(t.Context(), w.bob, in.Session); err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.svc.Join(t.Context(), w.bob, in.Session); !errors.Is(err, ErrNotFound) {
		t.Errorf("an invitation that was turned down still stands: %v", err)
	}
}

func TestSweepEndsWhatIsOver(t *testing.T) {
	w := newWorld(t)
	in := w.invite(Pair, 60, w.bob, w.bea)
	w.join(w.bob, in.Session)
	w.join(w.bea, in.Session)
	w.sweep()
	w.now = w.now.Add(6 * time.Minute)
	if got := w.may(w.bob); got != "pair with terminals" { // which says he is here
		t.Fatalf("Bob may %s", got)
	}
	w.now = w.now.Add(6 * time.Minute)
	w.sweep("collab.leave away Bea")
	w.join(w.bea, in.Session)
	w.exec(`UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1`, w.bea)
	w.sweep("collab.leave suspended Bea")
	w.exec(`UPDATE igloos SET status = 'stopping' WHERE id = $1`, w.igloo.ID)
	w.sweep("collab.end stopped")
}

// Spec §5.9: a barrier keeps two guests apart as it keeps a guest and the owner
// apart, and the one who was there first stays.
func TestABarrierBetweenTwoGuestsKeepsTheSecondOut(t *testing.T) {
	w := newWorld(t)
	names := func() string {
		t.Helper()
		all, err := w.svc.Candidates(t.Context(), w.igloo, "")
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range all {
			out = append(out, c.Name)
		}
		return strings.Join(out, " ")
	}
	in := w.invite(Pair, 60, w.bob)
	w.join(w.bob, in.Session)
	if got := names(); got != "Bea Bob" {
		t.Errorf("before the barrier Alice may invite %q", got)
	}
	w.barred[w.bob+w.bea] = true
	if got := names(); got != "Bob" {
		t.Errorf("Alice may invite %q", got)
	}
	_, err := w.svc.Invite(t.Context(), w.igloo, Invitation{People: []string{w.bea}, Role: Watch, Minutes: 30})
	if no, ok := errors.AsType[*Problem](err); !ok || no.Field != "user_ids" || len(w.stopped) != 0 {
		t.Errorf("Bea is invited beside Bob: %v, recorded %v", err, w.stopped)
	}

	delete(w.barred, w.bob+w.bea)
	w.now = w.now.Add(time.Minute)
	w.join(w.bea, w.invite(Watch, 30, w.bea).Session)
	w.barred[w.bob+w.bea] = true
	if bob, bea := w.may(w.bob), w.may(w.bea); bob != "pair with terminals" || bea != "nothing" {
		t.Errorf("with a new barrier Bob may %q and Bea %q", bob, bea)
	}
}
