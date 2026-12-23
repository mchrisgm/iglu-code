package sharing

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// values is a settings store for tests: JSON by key.
type values map[string]string

func (v values) Decode(key string, into any) error { return json.Unmarshal([]byte(v[key]), into) }

// world is three people and an igloo: Alice owns it, Bob is in her team, and
// Carl is only in Everyone.
type world struct {
	t                *testing.T
	pool             *pgxpool.Pool
	svc              *Service
	alice, bob, carl string
	igloo            store.Igloo
	ents             map[string]string // Alice's
	barred           bool
	stopped, audited []string
	now              time.Time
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
	w := &world{t: t, pool: pool, now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC),
		ents: map[string]string{"sharing.share_view": `true`, "sharing.share_scope": `"same_group"`, "sharing.share_max_days": `0`}}
	w.alice = w.one(`INSERT INTO users (display_name) VALUES ('Alice') RETURNING id::text`)
	w.bob = w.one(`INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	w.carl = w.one(`INSERT INTO users (display_name) VALUES ('Carl') RETURNING id::text`)
	g := groups.New(pool)
	team, err := g.Create(ctx, groups.Draft{Name: "Risk", Owners: []string{w.alice}})
	if err != nil {
		t.Fatal(err)
	}
	if err := g.AddMembers(ctx, team.ID, w.alice, []string{w.alice, w.bob}, nil); err != nil {
		t.Fatal(err)
	}
	id := w.one(`INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'risk', 'running') RETURNING id::text`, w.alice)
	var key pgtype.UUID
	_ = key.Scan(id)
	if w.igloo, err = store.New(pool).IglooByID(ctx, key); err != nil {
		t.Fatal(err)
	}
	w.svc = New(pool, values{"sharing.deny_globs": `["*.pem", "data/private", "ID_rsa*", "keys/", "/a/b/"]`, "sharing.share_starts_igloo": `false`}, g)
	w.svc.Now = func() time.Time { return w.now }
	w.svc.Entitlements = func(context.Context, string) (map[string]json.RawMessage, error) {
		out := map[string]json.RawMessage{}
		for k, v := range w.ents {
			out[k] = json.RawMessage(v)
		}
		return out, nil
	}
	w.svc.Barred = func(context.Context, string, string, string) (bool, error) { return w.barred, nil }
	w.svc.Blocked = func(_ context.Context, actor, other, purpose string) {
		w.stopped = append(w.stopped, w.name(actor)+" "+w.name(other)+" "+purpose)
	}
	w.svc.Audit = func(_ context.Context, e audit.Event) error {
		w.audited = append(w.audited, e.Action+" "+e.Details["reason"].(string))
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

func (w *world) name(id string) string {
	return w.one(`SELECT display_name FROM users WHERE id = $1`, id)
}

func (w *world) share(with string, days int) Share {
	w.t.Helper()
	sh, err := w.svc.Create(w.t.Context(), w.igloo, with, days, " look at the model ")
	if err != nil {
		w.t.Fatal(err)
	}
	return sh
}

// sees lists what someone may look into, as "kind:igloo:state".
func (w *world) sees(user string) string {
	w.t.Helper()
	views, err := w.svc.Views(w.t.Context(), user)
	if err != nil {
		w.t.Fatal(err)
	}
	out := []string{}
	for _, v := range views {
		out = append(out, v.Kind+":"+v.Igloo.Name+":"+string(v.State()))
	}
	return strings.Join(out, " ")
}

func field(err error) string {
	if p, ok := errors.AsType[*Problem](err); ok {
		return "refused " + p.Field
	}
	if err != nil {
		return err.Error()
	}
	return "ok"
}

func TestCreate(t *testing.T) {
	w := newWorld(t)
	sh := w.share(w.bob, 0)
	if sh.Name != "Bob" || sh.Message != "look at the model" || !sh.ExpiresAt.Equal(w.now.AddDate(0, 0, 7)) {
		t.Errorf("share = %+v, want Bob, the message without spaces around it, 7 days", sh)
	}
	for _, c := range []struct {
		what   string
		with   string
		days   int
		ents   map[string]string
		barred bool
		want   string
	}{
		{"with oneself", w.alice, 0, nil, false, "refused user_id"},
		{"with nobody", "x", 0, nil, false, "refused user_id"},
		{"with a stranger", "00000000-0000-0000-0000-000000000001", 0, nil, false, "refused user_id"},
		{"outside the group", w.carl, 0, nil, false, "refused user_id"},
		{"anyone, when the policy says so", w.carl, 0, map[string]string{"sharing.share_scope": `"any_user"`}, false, "ok"},
		{"across a barrier", w.bob, 0, nil, true, "refused user_id"},
		{"longer than the default without a policy", w.bob, 8, nil, false, "refused days"},
		{"longer when the policy allows it", w.bob, 30, map[string]string{"sharing.share_max_days": `30`}, false, "ok"},
		{"past the policy's most", w.bob, 31, map[string]string{"sharing.share_max_days": `30`}, false, "refused days"},
		{"the default within a shorter most", w.bob, 0, map[string]string{"sharing.share_max_days": `2`}, false, "ok"},
		{"negative days", w.bob, -1, nil, false, "refused days"},
		{"not allowed to share", w.bob, 0, map[string]string{"sharing.share_view": `false`}, false, "refused "},
	} {
		before := w.ents
		w.ents = map[string]string{"sharing.share_view": `true`, "sharing.share_scope": `"same_group"`}
		for k, v := range c.ents {
			w.ents[k] = v
		}
		w.barred = c.barred
		got, err := w.svc.Create(t.Context(), w.igloo, c.with, c.days, "")
		if field(err) != c.want {
			t.Errorf("%s: %s, want %s", c.what, field(err), c.want)
		}
		if c.what == "the default within a shorter most" && !got.ExpiresAt.Equal(w.now.AddDate(0, 0, 2)) {
			t.Errorf("%s: ends %v", c.what, got.ExpiresAt)
		}
		w.ents, w.barred = before, false
	}
	if !slices.Equal(w.stopped, []string{"Alice Bob share"}) {
		t.Errorf("recorded attempts = %q, want the one a barrier stopped", w.stopped)
	}
	if _, err := w.svc.Create(t.Context(), w.igloo, w.bob, 0, strings.Repeat("a", 501)); field(err) != "refused message" {
		t.Errorf("a long message: %v", err)
	}
	if all, err := w.svc.Of(t.Context(), w.igloo.ID); err != nil || len(all) != 2 {
		t.Errorf("shares = %v %v, want one each for Bob and Carl", all, err)
	}
	w.igloo.Status = "quarantined"
	if _, err := w.svc.Create(t.Context(), w.igloo, w.bob, 0, ""); field(err) != "refused " {
		t.Errorf("a quarantined igloo: %v", err)
	}
}

func TestAShareHoldsToTheRulesOfToday(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	sh := w.share(w.bob, 3)
	if got := w.sees(w.bob); got != "share:risk:ready" {
		t.Fatalf("Bob sees %q", got)
	}
	if got := w.sees(w.carl) + w.sees(w.alice); got != "" {
		t.Errorf("others see %q", got)
	}
	if _, err := w.svc.View(ctx, w.carl, sh.ID, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("Carl opens Bob's share: %v", err)
	}
	for what, change := range map[string]func() func(){
		"sharing is no longer allowed": func() func() {
			w.ents["sharing.share_view"] = `false`
			return func() { w.ents["sharing.share_view"] = `true` }
		},
		"a barrier stands between them": func() func() { w.barred = true; return func() { w.barred = false } },
		"the owner is suspended": func() func() {
			w.one(`UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1 RETURNING id::text`, w.alice)
			return func() {
				w.one(`UPDATE users SET status = 'active', suspended_reason = NULL WHERE id = $1 RETURNING id::text`, w.alice)
			}
		},
		"it ended": func() func() { then := w.now; w.now = then.AddDate(0, 0, 3); return func() { w.now = then } },
		"Bob left the group": func() func() {
			w.one(`DELETE FROM group_members WHERE user_id = $1 RETURNING user_id::text`, w.bob)
			return func() {
				g := w.one(`SELECT id::text FROM groups WHERE name = 'Risk'`)
				if err := w.svc.groups.AddMembers(ctx, g, w.alice, []string{w.bob}, nil); err != nil {
					t.Fatal(err)
				}
			}
		},
	} {
		undo := change()
		if got := w.sees(w.bob); got != "" {
			t.Errorf("%s: Bob still sees %q", what, got)
		}
		if _, err := w.svc.View(ctx, w.bob, sh.ID, true); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: Bob opens it: %v", what, err)
		}
		undo()
		if got := w.sees(w.bob); got != "share:risk:ready" {
			t.Fatalf("%s: not undone, Bob sees %q", what, got)
		}
	}
	if !slices.Equal(w.stopped, []string{"Bob Alice share_view"}) {
		t.Errorf("recorded attempts = %q, want the opening a barrier stopped, not the list", w.stopped)
	}
	v, err := w.svc.View(ctx, w.bob, sh.ID, true)
	if err != nil || v.Owner != "Alice" || v.Note != "look at the model" {
		t.Fatalf("view = %+v %v", v, err)
	}
	if err := w.svc.Viewed(ctx, v); err != nil {
		t.Fatal(err)
	}
	if all, _ := w.svc.Of(ctx, w.igloo.ID); len(all) != 1 || all[0].LastViewed == nil || !all[0].LastViewed.Equal(w.now) {
		t.Errorf("Alice sees %+v, want when Bob looked", all)
	}
	var other pgtype.UUID
	_ = other.Scan("00000000-0000-0000-0000-000000000001")
	if _, err := w.svc.Revoke(ctx, other, sh.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked through another igloo: %v", err)
	}
	if with, err := w.svc.Revoke(ctx, w.igloo.ID, sh.ID); err != nil || with != w.bob {
		t.Errorf("revoke = %q %v", with, err)
	}
	if got := w.sees(w.bob); got != "" {
		t.Errorf("after it was revoked Bob sees %q", got)
	}
}

func TestState(t *testing.T) {
	for status, want := range map[string]State{"running": Ready, "saving": Ready, "starting": Starting, "waiting": Starting, "moving": Starting,
		"saved": Saved, "stopped": Saved, "archived": Saved, "stopping": Saved, "quarantined": Unavailable, "error": Unavailable} {
		if got := (View{Igloo: store.Igloo{Status: status}}).State(); got != want {
			t.Errorf("%s is %s, want %s", status, got, want)
		}
	}
	cut := store.Igloo{Status: "running", NetworkCutAt: pgtype.Timestamptz{Valid: true}}
	if got := (View{Igloo: cut}).State(); got != Unavailable {
		t.Errorf("cut off is %s", got)
	}
	waits := store.Igloo{Status: "saved", WaitAction: pgtype.Text{String: "start", Valid: true}}
	if got := (View{Igloo: waits}).State(); got != Starting {
		t.Errorf("waiting for room is %s", got)
	}
}

func TestCandidates(t *testing.T) {
	w := newWorld(t)
	w.one(`INSERT INTO users (display_name, status, suspended_reason) VALUES ('Bobby', 'suspended', 'manual') RETURNING id::text`)
	find := func(q string) string {
		people, err := w.svc.Candidates(t.Context(), w.igloo, q)
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, p := range people {
			names = append(names, p.Name)
		}
		return strings.Join(names, " ")
	}
	if got := find(""); got != "Bob" {
		t.Errorf("in the group: %q, want Bob and neither Alice nor Carl", got)
	}
	w.ents["sharing.share_scope"] = `"any_user"`
	if got := find(""); got != "Bob Carl" {
		t.Errorf("anyone: %q", got)
	}
	if got := find("car"); got != "Carl" {
		t.Errorf("by name: %q", got)
	}
	w.barred = true
	if got := find(""); got != "" || len(w.stopped) > 0 {
		t.Errorf("across a barrier: %q, recorded %q", got, w.stopped)
	}
	w.barred = false
	w.ents["sharing.share_view"] = `false`
	if got := find(""); got != "" {
		t.Errorf("without the right to share: %q", got)
	}
}

func TestSupportSessions(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	ask := Support{Igloo: w.igloo.ID, User: w.carl, Level: LevelView, Reason: "Looking at a failing build", For: time.Hour}
	v, err := w.svc.StartSupport(ctx, ask)
	if err != nil {
		t.Fatal(err)
	}
	if got := w.sees(w.carl); got != "support:risk:ready" {
		t.Errorf("Carl sees %q", got)
	}
	open := func(user string) bool {
		on, err := w.svc.Workspace(ctx, user, w.igloo.ID)
		if err != nil {
			t.Fatal(err)
		}
		return on
	}
	if open(w.carl) {
		t.Error("a session that shows files opens the workspace")
	}
	ask.Level = LevelWorkspace
	if _, err := w.svc.StartSupport(ctx, ask); err != nil {
		t.Fatal(err)
	}
	if !open(w.carl) || open(w.bob) {
		t.Error("the workspace is open to someone else, or not to Carl")
	}
	for _, d := range []time.Duration{0, MaxSupport + time.Second} {
		ask.For = d
		if _, err := w.svc.StartSupport(ctx, ask); field(err) != "refused minutes" {
			t.Errorf("for %v: %v", d, err)
		}
	}
	if _, err := w.svc.EndSupport(ctx, w.bob, v.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Bob ends Carl's session: %v", err)
	}
	if igloo, err := w.svc.EndSupport(ctx, w.carl, v.ID); err != nil || igloo != w.igloo.ID.String() {
		t.Errorf("end = %q %v", igloo, err)
	}
	w.now = w.now.Add(time.Hour)
	if open(w.carl) || w.sees(w.carl) != "" {
		t.Error("a session outlives its hour")
	}
}

func TestSweep(t *testing.T) {
	w := newWorld(t)
	ctx := t.Context()
	w.share(w.bob, 1)
	if _, err := w.svc.StartSupport(ctx, Support{Igloo: w.igloo.ID, User: w.carl, Level: LevelView, Reason: "Looking", For: time.Hour}); err != nil {
		t.Fatal(err)
	}
	sweep := func() string {
		w.audited = nil
		if err := w.svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		return strings.Join(w.audited, ", ")
	}
	if got := sweep(); got != "" {
		t.Errorf("swept %q too early", got)
	}
	w.now = w.now.Add(time.Hour)
	if got := sweep(); got != "support_access.end expired" {
		t.Errorf("after an hour: %q", got)
	}
	w.one(`UPDATE users SET status = 'suspended', suspended_reason = 'manual' WHERE id = $1 RETURNING id::text`, w.bob)
	if got := sweep(); got != "share.revoke suspended" {
		t.Errorf("with Bob suspended: %q", got)
	}
	w.one(`UPDATE users SET status = 'active', suspended_reason = NULL WHERE id = $1 RETURNING id::text`, w.bob)
	w.share(w.bob, 1)
	w.now = w.now.AddDate(0, 0, 1)
	if got := sweep(); got != "share.revoke expired" {
		t.Errorf("after a day: %q", got)
	}
}

func TestHidden(t *testing.T) {
	w := newWorld(t)
	hidden, err := w.svc.Hidden()
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{
		"": false, "main.py": false, "src/app/settings.py": false, "environment.yml": false, ".gitignore": false, "data": false, "data/public.csv": false,
		".env": true, ".env.local": true, "src/.ENV": true, ".envrc": true, ".git": true, ".git/config": true, "lib/.git": true, "lib/.git/config": true, "mirror.git/config": true,
		"server.pem": true, "certs/Server.PEM": true, "id_rsa": true, "id_rsa.pub": true, "data/private": true, "data/private/a.csv": true, "other/data/private": false,
		"keys/a.txt": true, "src/keys": true, "a/b/c.txt": true, "a/b": true,
	} {
		if got := hidden(p); got != want {
			t.Errorf("%q hidden = %v, want %v", p, got, want)
		}
	}
	w.svc.settings = values{"sharing.deny_globs": `["[a-"]`}
	if hidden, err = w.svc.Hidden(); err != nil || !hidden("main.py") {
		t.Errorf("a pattern nobody can read must hide everything: %v", err)
	}
}
