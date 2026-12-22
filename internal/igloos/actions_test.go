package igloos

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

// built builds an igloo through to running, its agent answering as d.
func (f *fixture) built(t *testing.T, d *dialled) pgtype.UUID {
	t.Helper()
	id, _, p := f.enrolled(t, d)
	if _, err := p.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("status %s (%s)", status, reason)
	}
	return id
}

func TestStopAndStartMoveTheIglooAndItsContainer(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d)
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}

	ig, err := f.Stop(ctx, id.String(), by)
	if err != nil || ig.Status != "stopping" || ig.StatusDetail != "Shutting down" {
		t.Fatalf("Stop = %s %q, %v", ig.Status, ig.StatusDetail, err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "stopped" {
		t.Fatalf("after the stop: %s (%s)", status, reason)
	}
	if c, _ := f.fake.Container(f.vmidOf(t, id)); c.Status != "stopped" {
		t.Errorf("container %s", c.Status)
	}
	if d.synced != 1 {
		t.Errorf("the agent flushed the disks %d times", d.synced)
	}

	// Stopping a stopped igloo changes nothing and records nothing.
	if ig, err := f.Stop(ctx, id.String(), by); err != nil || ig.Status != "stopped" {
		t.Errorf("second Stop = %s, %v", ig.Status, err)
	}

	answered := d.statusAnswers
	var hashBefore []byte
	if err := f.pool.QueryRow(ctx, "SELECT agent_token_hash FROM igloos WHERE id = $1", id).Scan(&hashBefore); err != nil {
		t.Fatal(err)
	}
	if ig, err := f.Start(ctx, id.String(), by); err != nil || ig.Status != "starting" {
		t.Fatalf("Start = %s, %v", ig.Status, err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "running" {
		t.Fatalf("after the start: %s (%s)", status, reason)
	}
	if c, _ := f.fake.Container(f.vmidOf(t, id)); c.Status != "running" || d.statusAnswers != answered+1 {
		t.Errorf("container %s, agent asked %d times", c.Status, d.statusAnswers-answered)
	}
	// Every start gives the agent new tokens (spec §12.3), and later calls
	// present the new control token.
	var hashAfter []byte
	if err := f.pool.QueryRow(ctx, "SELECT agent_token_hash FROM igloos WHERE id = $1", id).Scan(&hashAfter); err != nil {
		t.Fatal(err)
	}
	if len(d.rotations) != 1 || d.control != d.rotations[0].Control || !bytes.Equal(hashAfter, keyHash(d.rotations[0].Token)) || bytes.Equal(hashAfter, hashBefore) {
		t.Errorf("rotations %d, control in use is the new one: %v", len(d.rotations), len(d.rotations) == 1 && d.control == d.rotations[0].Control)
	}

	if n := f.audits(t, "igloo.stop", audit.Success); n != 1 {
		t.Errorf("%d igloo.stop records", n)
	}
	if n := f.audits(t, "igloo.start", audit.Success); n != 1 {
		t.Errorf("%d igloo.start records", n)
	}
	if ev := f.events(t, id, "action.done"); len(ev) != 2 || ev[0]["action"] != "stop" || ev[1]["action"] != "start" {
		t.Errorf("done events %v", ev)
	}
	if ev := f.events(t, id, "action.stop"); len(ev) != 1 || ev[0]["by"] != f.owner {
		t.Errorf("stop events %v", ev)
	}
}

func TestAFreezeKeepsStoppedAndSavedIgloosFromStarting(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	f.Frozen = func(context.Context, pgtype.UUID, string) (string, error) { return "Patching the cluster", nil }
	for _, status := range []string{"stopped", "saved"} {
		f.exec(t, `UPDATE igloos SET status = $2 WHERE id = $1`, id, status)
		var refused *Refusal
		if _, err := f.Start(ctx, id.String(), audit.Event{Actor: audit.Actor{UserID: f.owner}}); !errors.As(err, &refused) || refused.Code != "frozen" || !strings.Contains(refused.Message, "Patching the cluster") {
			t.Errorf("starting a %s igloo under a freeze: %v", status, err)
		}
		if now, _ := f.statusOf(t, id); now != status {
			t.Errorf("the %s igloo is now %s", status, now)
		}
	}
}

func TestAnIglooTakesOneActionAtATime(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.igloo(t, "busy", "stopping", 20001, 0)
	_, err := f.Start(ctx, id.String(), audit.Event{})
	var busy *Busy
	if !errors.As(err, &busy) || busy.Status != "stopping" {
		t.Errorf("Start on a stopping igloo = %v", err)
	}
	if _, err := f.Stop(ctx, f.igloo(t, "building", "configuring", 20002, 0).String(), audit.Event{}); !errors.As(err, &busy) {
		t.Errorf("Stop on a configuring igloo = %v", err)
	}
	if _, err := f.Stop(ctx, "00000000-0000-0000-0000-000000000001", audit.Event{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Stop on nothing = %v", err)
	}
	if _, err := f.Stop(ctx, "not-an-id", audit.Event{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("Stop on a bad id = %v", err)
	}
}

func TestAStartWhoseAgentNeverAnswersEndsInError(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	d := &dialled{}
	id := f.built(t, d)
	if _, err := f.Stop(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	d.down = true
	if _, err := f.Start(ctx, id.String(), audit.Event{}); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	if status, reason := f.statusOf(t, id); status != "error" || !strings.Contains(reason, "the agent did not answer") {
		t.Errorf("status %s (%s)", status, reason)
	}
	if ev := f.events(t, id, "action.failed"); len(ev) != 1 || ev[0]["action"] != "start" {
		t.Errorf("failure events %v", ev)
	}
}

func TestOnceAnswersARepeatedKeyWithTheFirstAnswer(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	calls := 0
	do := func() (int, []byte, error) { calls++; return 202, []byte(`{"n":1}`), nil }

	for range 2 {
		status, body, err := f.Once(ctx, f.owner, "k1", "stop", "igloo-a", do)
		if err != nil || status != 202 || string(body) != `{"n":1}` {
			t.Fatalf("Once = %d %s, %v", status, body, err)
		}
	}
	if calls != 1 {
		t.Errorf("ran %d times", calls)
	}
	if _, _, err := f.Once(ctx, f.owner, "k1", "start", "igloo-a", do); !errors.Is(err, ErrKeyReused) {
		t.Errorf("another operation with the key = %v", err)
	}
	if _, _, err := f.Once(ctx, f.owner, "k1", "stop", "igloo-b", do); !errors.Is(err, ErrKeyReused) {
		t.Errorf("another igloo with the key = %v", err)
	}

	// A failure is not kept: the retry runs again.
	failing := func() (int, []byte, error) { calls++; return 0, nil, errors.New("database gone") }
	if _, _, err := f.Once(ctx, f.owner, "k2", "stop", "igloo-a", failing); err == nil {
		t.Fatal("the failure was not returned")
	}
	if status, _, err := f.Once(ctx, f.owner, "k2", "stop", "igloo-a", do); err != nil || status != 202 || calls != 3 {
		t.Errorf("retry = %d, %v after %d calls", status, err, calls)
	}

	// A key whose first request is still running is refused.
	if _, err := f.pool.Exec(ctx, "INSERT INTO idempotency_keys (user_id, key, operation, target) VALUES ($1, 'k3', 'stop', 'igloo-a')", f.owner); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Once(ctx, f.owner, "k3", "stop", "igloo-a", do); !errors.Is(err, ErrKeyInFlight) {
		t.Errorf("in flight = %v", err)
	}

	// After a day the key is free again.
	if _, err := f.pool.Exec(ctx, "UPDATE idempotency_keys SET created_at = now() - interval '25 hours' WHERE key = 'k1'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.Once(ctx, f.owner, "k1", "start", "igloo-a", do); err != nil || calls != 4 {
		t.Errorf("an expired key = %v after %d calls", err, calls)
	}
}

// Two starts of one waiting igloo at once (two instances' queue workers, or a
// double click) start it once and leave no wait on it.
func TestTwoStartsAtOnceLeaveNoWaitOnTheStartedIgloo(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20000, 20099)
	id := f.built(t, &dialled{})
	by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
	if _, err := f.Stop(ctx, id.String(), by); err != nil {
		t.Fatal(err)
	}
	f.actions.Wait()
	// Room for exactly one of 4 cores, and the igloo waits for it.
	f.exec(t, `WITH g AS (INSERT INTO groups (name) VALUES ('Technology') RETURNING id),
		q AS (INSERT INTO group_quotas (group_id, running_cores) SELECT id, 4 FROM g)
		UPDATE igloos SET billing_group_id = g.id, settings_json = settings_json || '{"igloos.cores": 4}',
			wait_action = 'start', wait_group_id = g.id, wait_since = now(), wait_until = now() + interval '30 minutes'
		FROM g WHERE igloos.id = $1`, id)

	// Holding the team's quota keeps both calls inside admission, each having
	// read the igloo as stopped.
	hold, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, `SELECT 1 FROM group_quotas FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := f.Start(ctx, id.String(), by)
			done <- err
		}()
	}
	for blocked, until := 0, time.Now().Add(10*time.Second); blocked < 2; {
		if time.Now().After(until) {
			t.Fatalf("%d of 2 starts are held", blocked)
		}
		time.Sleep(10 * time.Millisecond)
		if _, err := hold.Exec(ctx, `SELECT pg_stat_clear_snapshot()`); err != nil {
			t.Fatal(err)
		}
		if err := hold.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
	}
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Errorf("start = %v", err)
		}
	}
	f.actions.Wait()
	ig, _ := f.Get(ctx, id.String())
	if ig.Status != "running" || ig.WaitAction.Valid {
		t.Errorf("after two starts: %s, waiting to %q", ig.Status, ig.WaitAction.String)
	}
	if n := f.audits(t, "igloo.start", audit.Success); n != 1 {
		t.Errorf("%d starts", n)
	}
}

// The agent may take new tokens and its answer be lost: throwing them away
// then would lock Iglu out of the igloo for good.
func TestALostAnswerToRotationKeepsTheTokensTheAgentTook(t *testing.T) {
	for lost, want := range map[string]string{"after": "running", "before": "error"} {
		t.Run(lost, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, 20000, 20099)
			d := &dialled{}
			id, creds, p := f.enrolled(t, d)
			if _, err := p.Next(ctx); err != nil {
				t.Fatal(err)
			}
			by := audit.Event{Actor: audit.Actor{UserID: f.owner}}
			if _, err := f.Stop(ctx, id.String(), by); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			d.accepts, d.rotateLost = creds.Control, lost
			if _, err := f.Start(ctx, id.String(), by); err != nil {
				t.Fatal(err)
			}
			f.actions.Wait()
			if status, reason := f.statusOf(t, id); status != want {
				t.Fatalf("after the start: %s (%s)", status, reason)
			}
			ig, err := f.Get(ctx, id.String())
			if err != nil {
				t.Fatal(err)
			}
			held, err := f.keys.Open(ig.AgentControlSealed, controlContext(ig.ID))
			if err != nil {
				t.Fatal(err)
			}
			if string(held) != d.accepts {
				t.Error("Iglu no longer holds the control token the agent accepts")
			}
		})
	}
}
