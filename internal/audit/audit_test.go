package audit

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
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
	var id pgtype.UUID
	_ = id.Scan(anna)
	if got, ok, err := l.open(ctx, id, "actor_display", display); err != nil || !ok || got != "Anna Ash" {
		t.Fatalf("open display = %q %v %v", got, ok, err)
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
	var display []byte
	if err := pool.QueryRow(ctx, `SELECT actor_display_enc FROM audit_events`).Scan(&display); err != nil {
		t.Fatal(err)
	}
	var id pgtype.UUID
	_ = id.Scan(anna)
	if got, ok, err := l.open(ctx, id, "actor_display", display); err != nil || ok || got != "" {
		t.Fatalf("after shredding open = %q %v %v, want unreadable", got, ok, err)
	}
	if v := verify(t, l); v.Checked != 1 || v.BrokenAt != 0 {
		t.Fatalf("verify after shredding = %+v", v)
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
