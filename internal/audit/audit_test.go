package audit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func newLog(t *testing.T) (*Log, *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return New(pool, keys), pool
}

func person(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func login(user string) Event {
	return Event{
		Actor:  Actor{UserID: user, Display: "Anna Ash", UPN: "Anna@firm.example", Roles: []string{"admin"}, Provider: "microsoft", SessionID: "s1", IP: "203.0.113.9", UserAgent: "Firefox"},
		Action: "auth.login", TargetType: "user", TargetID: user, Outcome: Success, RequestID: "r1",
		Details: map[string]any{"z": 1.50, "a": []any{"x", map[string]any{"b": true, "a": nil}}},
	}
}

func verify(t *testing.T, l *Log) Verification {
	t.Helper()
	v, err := l.Verify(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEventsChainAndVerify(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	anna := person(t, pool, "Anna Ash")
	if v := verify(t, l); v != (Verification{}) {
		t.Fatalf("empty chain = %+v", v)
	}
	if err := l.Write(ctx, login(anna), Event{Action: "settings.change", Outcome: Success, TargetType: "setting", TargetID: "system.x"}); err != nil {
		t.Fatal(err)
	}
	if err := l.Write(ctx, login(anna)); err != nil {
		t.Fatal(err)
	}
	if v := verify(t, l); v.Checked != 3 || v.BrokenAt != 0 {
		t.Fatalf("verify = %+v, want 3 checked, whole", v)
	}

	// Personal fields are stored sealed, never in plain text.
	var display, ip, ua, upn []byte
	var roles []string
	if err := pool.QueryRow(ctx, `SELECT actor_display_enc, ip_enc, user_agent_enc, actor_upn_hmac, actor_roles FROM audit_events ORDER BY id LIMIT 1`).
		Scan(&display, &ip, &ua, &upn, &roles); err != nil {
		t.Fatal(err)
	}
	for _, sealed := range [][]byte{display, ip, ua} {
		if bytes.Contains(sealed, []byte("Anna")) || bytes.Contains(sealed, []byte("203.0.113")) || bytes.Contains(sealed, []byte("Firefox")) {
			t.Fatalf("plain text stored: %q", sealed)
		}
	}
	// An auditor reads them opened, newest first.
	found, err := l.Find(ctx, Filter{Actor: anna}, 0, 10)
	if err != nil || len(found) != 2 {
		t.Fatalf("find = %d %v", len(found), err)
	}
	if e := found[0]; e.ActorName != "Anna Ash" || e.IP != "203.0.113.9" || e.UserAgent != "Firefox" || e.ID <= found[1].ID {
		t.Fatalf("entry = %+v", e)
	}
	// The UPN index ignores case, and the system's own event has no actor.
	same, err := l.UPNIndex(ctx, store.New(pool), "anna@FIRM.example")
	if err != nil || !bytes.Equal(same, upn) {
		t.Fatalf("UPN index differs by case: %v", err)
	}
	if strings.Join(roles, ",") != "admin" {
		t.Fatalf("roles = %v", roles)
	}
}

func TestShreddingKeepsTheChainButHidesThePerson(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	anna := person(t, pool, "Anna Ash")
	if err := l.Write(ctx, login(anna)); err != nil {
		t.Fatal(err)
	}
	if err := l.Shred(ctx, anna); err != nil {
		t.Fatal(err)
	}
	found, err := l.Find(ctx, Filter{}, 0, 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("find = %d %v", len(found), err)
	}
	if e := found[0]; e.ActorName != "Former user #"+anna[:8] || e.IP != "" || e.UserAgent != "" || e.ActorUserID != anna {
		t.Fatalf("after shredding = %+v", e)
	}
	if v := verify(t, l); v.Checked != 1 || v.BrokenAt != 0 {
		t.Fatalf("verify after shredding = %+v", v)
	}
	// If she signs in again she gets a new key; her old events stay unreadable.
	if err := l.Write(ctx, login(anna)); err != nil {
		t.Fatal(err)
	}
	found, err = l.Find(ctx, Filter{}, 0, 10)
	if err != nil || len(found) != 2 {
		t.Fatalf("find after coming back = %d %v", len(found), err)
	}
	if found[0].ActorName != "Anna Ash" || found[1].ActorName != "Former user #"+anna[:8] || found[1].IP != "" {
		t.Fatalf("after coming back = %+v", found)
	}
}

func TestAKeyThisKeyringCannotOpenLeavesTheRestReadable(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	anna := person(t, pool, "Anna Ash")
	if err := l.Write(ctx, login(anna)); err != nil {
		t.Fatal(err)
	}
	// Another keyring, as after keys are lost: the event stays listed, the person unreadable.
	other, err := keyring.Parse("k9:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	found, err := New(pool, other).Find(ctx, Filter{}, 0, 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("find = %d %v", len(found), err)
	}
	if e := found[0]; e.ActorName != "Unreadable #"+anna[:8] || e.IP != "" || e.Action != "auth.login" {
		t.Fatalf("with a key it cannot open = %+v", e)
	}
	// What the person does next is still written, without their personal fields.
	if err := New(pool, other).Write(ctx, login(anna)); err != nil {
		t.Fatal(err)
	}
	found, err = l.Find(ctx, Filter{}, 0, 10)
	if err != nil || len(found) != 2 || found[0].Action != "auth.login" || found[0].IP != "" {
		t.Fatalf("written with a key it cannot open = %+v %v", found, err)
	}
	if v, err := l.Verify(ctx); err != nil || v.BrokenAt != 0 {
		t.Fatalf("chain = %+v, %v", v, err)
	}
}

func TestATamperedOrRemovedRowBreaksTheChain(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	for range 3 {
		if err := l.Write(ctx, Event{Action: "settings.change", Outcome: Success, Details: map[string]any{"key": "a"}}); err != nil {
			t.Fatal(err)
		}
	}
	// The app cannot change a row at all.
	if _, err := pool.Exec(ctx, `UPDATE audit_events SET outcome = 'failure' WHERE id = 2`); err == nil {
		t.Fatal("update allowed")
	}
	if _, err := pool.Exec(ctx, `TRUNCATE audit_events`); err == nil {
		t.Fatal("truncate allowed")
	}
	// Someone with the owner's rights edits a row behind the triggers.
	if _, err := pool.Exec(ctx, `ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_update`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE audit_events SET details_json = '{"key": "b"}' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if v := verify(t, l); v.BrokenAt != 2 || v.Checked != 1 {
		t.Fatalf("after an edit verify = %+v, want broken at 2", v)
	}
	if _, err := pool.Exec(ctx, `UPDATE audit_events SET details_json = '{"key": "a"}' WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM audit_events WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	if v := verify(t, l); v.BrokenAt != 3 {
		t.Fatalf("after a removal verify = %+v, want broken at 3", v)
	}
}

func TestConcurrentWritersNeverForkTheChain(t *testing.T) {
	l, _ := newLog(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for range 20 {
		wg.Go(func() { errs <- l.Write(ctx, Event{Action: "settings.change", Outcome: Success}) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if v := verify(t, l); v.Checked != 20 || v.BrokenAt != 0 {
		t.Fatalf("verify = %+v", v)
	}
}

func TestMalformedEventsAreRefusedAndWriteNothing(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	for _, e := range []Event{
		{Action: "login", Outcome: Success},
		{Action: "auth.login", Outcome: "ok"},
		{Action: "auth.login", Outcome: Success, Actor: Actor{UserID: "nobody"}},
	} {
		if err := l.Write(ctx, Event{Action: "settings.change", Outcome: Success}, e); err == nil {
			t.Fatalf("%+v accepted", e)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows = %d %v, want none from a refused batch", n, err)
	}
}

func TestFiltersNarrowTheLogAndExportWalksItAll(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	anna, ben := person(t, pool, "Anna Ash"), person(t, pool, "Ben Bell")
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	step := 0
	l.Now = func() time.Time { step++; return at.Add(time.Duration(step) * time.Hour) }
	write := func(e Event) {
		t.Helper()
		if err := l.Write(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	write(login(anna))                                                                                                                                                                             // 10:00
	write(Event{Actor: Actor{UserID: ben, UPN: "ben@firm.example"}, Action: "group.create", TargetType: "group", TargetID: "g1", Outcome: Success, Details: map[string]any{"name": "Quant_Desk"}}) // 11:00
	write(Event{Action: "groups.sync", Outcome: Failure})                                                                                                                                          // 12:00
	write(Event{Actor: Actor{UserID: anna}, Action: "group.delete", TargetType: "group", TargetID: "g1", Outcome: Denied})                                                                         // 13:00

	ids := func(f Filter) string {
		t.Helper()
		found, err := l.Find(ctx, f, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range found {
			out = append(out, e.Action)
		}
		return strings.Join(out, ",")
	}
	from, to := at.Add(2*time.Hour), at.Add(4*time.Hour)
	for _, c := range []struct {
		f    Filter
		want string
	}{
		{Filter{}, "group.delete,groups.sync,group.create,auth.login"},
		{Filter{Actor: anna}, "group.delete,auth.login"},
		{Filter{ActorUPN: "BEN@firm.example"}, "group.create"},
		{Filter{ActionPrefix: "group."}, "group.delete,group.create"}, // not groups.sync
		{Filter{ActionPrefix: "group_"}, ""},                          // _ is not a wildcard
		{Filter{TargetType: "group", TargetID: "g1"}, "group.delete,group.create"},
		{Filter{Outcome: Failure}, "groups.sync"},
		{Filter{From: &from, To: &to}, "groups.sync,group.create"},
		{Filter{Text: "quant_desk"}, "group.create"},
		{Filter{Text: "%"}, ""},
	} {
		if got := ids(c.f); got != c.want {
			t.Errorf("%+v = %q, want %q", c.f, got, c.want)
		}
	}
	// Paging: older than the newest two.
	page, err := l.Find(ctx, Filter{}, 0, 2)
	if err != nil || len(page) != 2 {
		t.Fatal(err)
	}
	rest, err := l.Find(ctx, Filter{}, page[1].ID, 2)
	if err != nil || len(rest) != 2 || rest[0].Action != "group.create" {
		t.Fatalf("second page = %+v %v", rest, err)
	}
	// The system's own event and a failed sign-in have their own names.
	if all, _ := l.Find(ctx, Filter{Outcome: Failure}, 0, 1); all[0].ActorName != "Iglu" {
		t.Errorf("system actor = %q", all[0].ActorName)
	}
	var walked []string
	if err := l.Each(ctx, Filter{ActionPrefix: "group"}, func(e Entry) error { walked = append(walked, e.Action); return nil }); err != nil {
		t.Fatal(err)
	}
	if strings.Join(walked, ",") != "group.create,groups.sync,group.delete" {
		t.Errorf("each = %v", walked)
	}
}

// An event written under a caller's transaction (store.WithTx) shares its
// fate, so an approved change and its events commit together (spec §13.1).
func TestWriteJoinsACallersTransaction(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	anna := person(t, pool, "Anna Ash")
	for _, commit := range []bool{false, true} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.Write(store.WithTx(ctx, tx), login(anna)); err != nil {
			t.Fatal(err)
		}
		want := int64(0)
		if commit {
			err, want = tx.Commit(ctx), 1
		} else {
			err = tx.Rollback(ctx)
		}
		if err != nil {
			t.Fatal(err)
		}
		if v := verify(t, l); v.Checked != want || v.BrokenAt != 0 {
			t.Errorf("commit %v: verify = %+v, want %d checked, whole", commit, v, want)
		}
	}
}

func TestEventsCarryWhereTheyCameFrom(t *testing.T) {
	l, pool := newLog(t)
	anna := person(t, pool, "Anna Ash")
	ctx := WithClient(WithSource(context.Background(), "editor"), "mcp")
	if err := l.Write(ctx, Event{Actor: login(anna).Actor, Action: "igloo.finish", Outcome: Success, TargetType: "igloo", TargetID: "x",
		Details: map[string]any{"reason": "end of day"}}); err != nil {
		t.Fatal(err)
	}
	found, err := l.Find(context.Background(), Filter{Actor: anna}, 0, 10)
	if err != nil || len(found) != 1 {
		t.Fatalf("found %d, %v", len(found), err)
	}
	var details map[string]string
	if err := json.Unmarshal(found[0].Details, &details); err != nil || details["source"] != "editor" || details["client"] != "mcp" || details["reason"] != "end of day" {
		t.Fatalf("details %s, %v", found[0].Details, err)
	}
	if v := verify(t, l); v.BrokenAt != 0 {
		t.Errorf("verify %+v", v)
	}
}

func TestAServerKeyIsMadeOnceForEachName(t *testing.T) {
	ctx := context.Background()
	l, _ := newLog(t)
	a, err := l.ServerKey(ctx, "ssh_gateway.host_key")
	if err != nil || len(a) != 32 {
		t.Fatalf("%d bytes, %v", len(a), err)
	}
	again, err := l.ServerKey(ctx, "ssh_gateway.host_key")
	if err != nil || !bytes.Equal(a, again) {
		t.Errorf("the second read differs, %v", err)
	}
	if other, err := l.ServerKey(ctx, "other"); err != nil || bytes.Equal(a, other) {
		t.Errorf("two names share a key, %v", err)
	}
}

// What Postgres would refuse or write differently must neither lose the event
// nor break the chain.
func TestDetailsPostgresRewritesKeepTheEventAndTheChain(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	if err := l.Write(ctx,
		Event{Action: "support.read", Outcome: Success, TargetType: "igloo", TargetID: "ig\x001", Details: map[string]any{"reason": "looking into it\x00", "path": `C:\u0000`}},
		Event{Action: "budget.top_up", Outcome: Success, Details: map[string]any{"tiny": 1e-7, "huge": 1e21, "zero": math.Copysign(0, -1), "plain": 0.25}},
	); err != nil {
		t.Fatal(err)
	}
	if v := verify(t, l); v.Checked != 2 || v.BrokenAt != 0 {
		t.Fatalf("verify = %+v, want 2 checked, whole", v)
	}
	var reason, path, target string
	if err := pool.QueryRow(ctx, `SELECT details_json->>'reason', details_json->>'path', target_id FROM audit_events ORDER BY id LIMIT 1`).Scan(&reason, &path, &target); err != nil {
		t.Fatal(err)
	}
	if reason != "looking into it\uFFFD" || path != `C:\u0000` || target != "ig\uFFFD1" {
		t.Fatalf("stored %q, %q, %q", reason, path, target)
	}
}
