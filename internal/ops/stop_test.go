package ops

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

type told struct {
	mu    sync.Mutex
	users []string
	kinds []string
}

func (n *told) Send(_ context.Context, users []string, x notify.Notice) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.users = append(n.users, users...)
	n.kinds = append(n.kinds, x.Kind)
	return len(users), nil
}

func TestStopChecks(t *testing.T) {
	for _, c := range []struct {
		d     StopDraft
		field string
	}{
		{StopDraft{Scope: "planet", Mode: igloos.HardStop, Reason: "x"}, "scope"},
		{StopDraft{Scope: ScopeAll, Targets: []string{"a"}, Mode: igloos.HardStop, Reason: "x"}, "targets"},
		{StopDraft{Scope: ScopeUsers, Mode: igloos.HardStop, Reason: "x"}, "targets"},
		{StopDraft{Scope: ScopeTag, Targets: []string{"a", "b"}, Mode: igloos.HardStop, Reason: "x"}, "targets"},
		{StopDraft{Scope: ScopeTag, Targets: []string{"Bad Tag"}, Mode: igloos.HardStop, Reason: "x"}, "targets"},
		{StopDraft{Scope: ScopeAll, Mode: "pause", Reason: "x"}, "mode"},
		{StopDraft{Scope: ScopeAll, Mode: igloos.HardStop, Reason: " "}, "reason"},
		{StopDraft{Scope: ScopeTag, Targets: []string{"iglu-gpu"}, Mode: igloos.NetworkCut, Reason: " breach "}, ""},
	} {
		if field, _ := c.d.Check(); field != c.field {
			t.Errorf("%+v: field %q, want %q", c.d, field, c.field)
		}
	}
}

func TestAStopReachesItsScopeTenAtATimeAndLeavesAFreeze(t *testing.T) {
	ctx := context.Background()
	s, pool := newService(t)
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.Audit = audit.New(pool, keys)
	notices := &told{}
	s.Notices = notices
	admin := row(t, pool, `INSERT INTO users (display_name) VALUES ('Carol') RETURNING id::text`)
	anna := row(t, pool, `INSERT INTO users (display_name) VALUES ('Anna') RETURNING id::text`)
	bob := row(t, pool, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	var annas []string
	for i := range 12 {
		annas = append(annas, row(t, pool, `INSERT INTO igloos (owner_id, name, status, vmid) VALUES ($1, 'anna-' || $2::int, 'running', 21000 + $2::int) RETURNING id::text`, anna, i))
	}
	bobs := row(t, pool, `INSERT INTO igloos (owner_id, name, status, vmid) VALUES ($1, 'bob-1', 'running', 22000) RETURNING id::text`, bob)
	row(t, pool, `INSERT INTO igloos (owner_id, name, status) VALUES ($1, 'queued', 'queued') RETURNING id::text`, anna)

	var mu sync.Mutex
	var halted []string
	var now, most atomic.Int32
	s.Halt = func(_ context.Context, id, mode string, by audit.Event) (bool, error) {
		if n := now.Add(1); n > most.Load() {
			most.Store(n)
		}
		defer now.Add(-1)
		time.Sleep(10 * time.Millisecond)
		mu.Lock()
		halted = append(halted, id)
		mu.Unlock()
		if mode != igloos.SaveAndStop || by.Details["stop_id"] == nil {
			return false, errors.New("wrong mode or no stop id")
		}
		switch id {
		case annas[0]:
			return false, errors.New("Proxmox said no")
		case annas[1]:
			return false, nil
		}
		return true, nil
	}

	d := StopDraft{Scope: ScopeUsers, Targets: []string{anna}, Mode: igloos.SaveAndStop, Reason: "A leaked token"}
	if field, _ := d.Check(); field != "" {
		t.Fatal(field)
	}
	if phrase, ok, err := s.Confirmation(ctx, d); err != nil || !ok || phrase != "Anna" {
		t.Errorf("confirmation = %q %v %v", phrase, ok, err)
	}
	if phrase, ok, _ := s.Confirmation(ctx, StopDraft{Scope: ScopeUsers, Targets: []string{anna, bob}}); !ok || phrase != "STOP 2 USERS" {
		t.Errorf("confirmation for two = %q", phrase)
	}
	if _, ok, _ := s.Confirmation(ctx, StopDraft{Scope: ScopeGroups, Targets: []string{admin}}); ok {
		t.Error("a group that does not exist was confirmed")
	}
	stop, err := s.Begin(ctx, d, audit.Event{Actor: audit.Actor{UserID: admin}})
	if err != nil {
		t.Fatal(err)
	}
	if stop.Remaining != 12 {
		t.Errorf("remaining %d, want Anna's 12 with a container", stop.Remaining)
	}
	if slices.Compact(notices.users)[0] != anna || len(notices.users) != 1 || notices.kinds[0] != notify.IglooEmergencyStop {
		t.Errorf("told %v %v", notices.users, notices.kinds)
	}
	var annaID, bobID pgtype.UUID
	_ = annaID.Scan(anna)
	_ = bobID.Scan(bob)
	if msg, _ := s.Frozen(ctx, annaID, "base"); msg == "" {
		t.Error("Anna is not frozen after the stop")
	}
	if msg, _ := s.Frozen(ctx, bobID, "base"); msg != "" {
		t.Errorf("Bob is frozen: %q", msg)
	}

	if err := s.Run(ctx, stop.ID, audit.Event{Actor: audit.Actor{UserID: admin}}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(halted, bobs) || len(halted) != 12 {
		t.Errorf("halted %d igloos, Bob's among them: %v", len(halted), slices.Contains(halted, bobs))
	}
	if most.Load() > StopBatch || most.Load() < 2 {
		t.Errorf("%d at once, want 2 to %d", most.Load(), StopBatch)
	}
	got, err := s.StopByID(ctx, stop.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Done != 10 || got.Failed != 1 || got.Skipped != 1 || got.Remaining != 0 || got.FinishedAt == nil || len(got.Items) != 12 {
		t.Errorf("progress %+v", got)
	}
	var failed string
	for _, it := range got.Items {
		if it.Status == "failed" {
			failed = it.Error
		}
	}
	if failed != "Proxmox said no" {
		t.Errorf("the failure is kept: %q", failed)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'ops.emergency_stop' AND target_id = $1`, stop.ID).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d stop records, %v", n, err)
	}
	if list, err := s.Stops(ctx); err != nil || len(list) != 1 || list[0].Done != 10 {
		t.Errorf("Stops = %+v %v", list, err)
	}
	if _, err := s.StopByID(ctx, admin); !errors.Is(err, ErrNoStop) {
		t.Errorf("unknown stop = %v", err)
	}

	// A stop whose server died is picked up once nothing has moved on it for a
	// while, not before.
	lost, err := s.Begin(ctx, d, audit.Event{Actor: audit.Actor{UserID: admin}})
	if err != nil {
		t.Fatal(err)
	}
	halted = nil
	s.TakeOver(ctx, StalledAfter, false)
	if len(halted) != 0 {
		t.Errorf("a fresh stop was taken over: %d halted", len(halted))
	}
	if _, err := pool.Exec(ctx, "UPDATE ops_stops SET created_at = now() - interval '1 hour' WHERE id = $1", lost.ID); err != nil {
		t.Fatal(err)
	}
	s.TakeOver(ctx, StalledAfter, false)
	if got, err := s.StopByID(ctx, lost.ID); err != nil || got.FinishedAt == nil || got.Remaining != 0 || len(halted) != 12 {
		t.Errorf("a stalled stop was not resumed: %+v %v", got, err)
	}

	// One whose server is gone is taken over at once, by one other server.
	s.ServerID = uuid.NewString()
	lost, err = s.Begin(ctx, d, audit.Event{Actor: audit.Actor{UserID: admin}})
	if err != nil {
		t.Fatal(err)
	}
	beat := func(server, ago string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO server_instances (id, host, version, seen_at) VALUES ($1, 'a', '1', now() - $2::interval)
			ON CONFLICT (id) DO UPDATE SET seen_at = excluded.seen_at`, server, ago); err != nil {
			t.Fatal(err)
		}
	}
	halted = nil
	first, others := s.ServerID, []*Service{New(pool), New(pool)}
	for _, o := range others {
		o.ServerID, o.Halt = uuid.NewString(), s.Halt
		beat(o.ServerID, "0 seconds") // or the other takes it for gone as well
	}
	beat(first, "5 seconds")
	others[0].TakeOver(ctx, StalledAfter, false)
	if len(halted) != 0 {
		t.Errorf("a stop was taken from a server that runs: %d halted", len(halted))
	}
	beat(first, "20 seconds")
	var both sync.WaitGroup
	for _, o := range others {
		both.Go(func() { o.TakeOver(ctx, StalledAfter, false) })
	}
	both.Wait()
	if got, err := s.StopByID(ctx, lost.ID); err != nil || got.FinishedAt == nil || len(halted) != 12 {
		t.Errorf("the stop of server %s that is gone = %+v, %v, %d halted", first, got, err, len(halted))
	}
	s.ServerID = ""

	// One that names no server, begun by the command line or before servers
	// had names, is taken over by a server that starts and by no other.
	lost, err = s.Begin(ctx, d, audit.Event{Actor: audit.Actor{UserID: admin}})
	if err != nil {
		t.Fatal(err)
	}
	halted = nil
	others[0].TakeOver(ctx, StalledAfter, false)
	if len(halted) != 0 {
		t.Errorf("a stop that may still run was taken over: %d halted", len(halted))
	}
	others[0].TakeOver(ctx, StalledAfter, true)
	if got, err := s.StopByID(ctx, lost.ID); err != nil || got.FinishedAt == nil || len(halted) != 12 {
		t.Errorf("the stop without a server = %+v, %v, %d halted", got, err, len(halted))
	}

	// A stop by tag reaches the containers carrying it, and freezes their owners.
	s.Tagged = func(context.Context, string) ([]int32, error) { return []int32{22000}, nil }
	halted = nil
	tag, err := s.Begin(ctx, StopDraft{Scope: ScopeTag, Targets: []string{"iglu-gpu"}, Mode: igloos.SaveAndStop, Reason: "GPU driver fault"}, audit.Event{})
	if err != nil || tag.Remaining != 1 {
		t.Fatalf("tag stop = %+v %v", tag, err)
	}
	if msg, _ := s.Frozen(ctx, bobID, "base"); msg == "" {
		t.Error("Bob is not frozen after the tag stop")
	}
}

// Spec §15.1: a stop by group reaches the members of the groups below it,
// one by template the igloos made from it, and each leaves a freeze on the
// same people and templates.
func TestAStopByGroupAndByTemplateReachesOnlyThose(t *testing.T) {
	ctx := t.Context()
	s, pool := newService(t)
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.Audit = audit.New(pool, keys)
	desks := row(t, pool, `INSERT INTO groups (name) VALUES ('Desks') RETURNING id::text`)
	rates := row(t, pool, `INSERT INTO groups (name) VALUES ('Rates') RETURNING id::text`)
	row(t, pool, `INSERT INTO group_parents (parent_group_id, group_id) VALUES ($1, $2) RETURNING group_id::text`, desks, rates)
	person := func(name, group string) (id pgtype.UUID) {
		_ = id.Scan(row(t, pool, `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name))
		if group != "" {
			row(t, pool, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2) RETURNING user_id::text`, group, id)
		}
		return id
	}
	anna, bob, cleo := person("Anna", desks), person("Bob", rates), person("Cleo", "")
	igloo := func(owner pgtype.UUID, template string, vmid int) string {
		return row(t, pool, `INSERT INTO igloos (owner_id, name, status, vmid, template_id) VALUES ($1, 'ig-' || $2::int, 'running', $2::int, $3) RETURNING id::text`, owner, vmid, template)
	}
	annas, bobs, cleos, gpu := igloo(anna, "base", 21000), igloo(bob, "base", 21001), igloo(cleo, "base", 21002), igloo(cleo, "gpu", 21003)
	var mu sync.Mutex
	var halted []string
	s.Halt = func(_ context.Context, id, _ string, _ audit.Event) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		halted = append(halted, id)
		return true, nil
	}
	frozen := func(who pgtype.UUID, template string) bool {
		t.Helper()
		msg, err := s.Frozen(ctx, who, template)
		if err != nil {
			t.Fatal(err)
		}
		return msg != ""
	}
	for _, c := range []struct {
		d       StopDraft
		reached []string
	}{
		{StopDraft{Scope: ScopeGroups, Targets: []string{desks}}, []string{annas, bobs}},
		{StopDraft{Scope: ScopeTemplates, Targets: []string{"gpu"}}, []string{gpu}},
	} {
		halted = nil
		c.d.Mode, c.d.Reason = igloos.HardStop, "Breach"
		stop, err := s.Begin(ctx, c.d, audit.Event{})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Run(ctx, stop.ID, audit.Event{}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(halted)
		if want := slices.Sorted(slices.Values(c.reached)); !slices.Equal(halted, want) {
			t.Errorf("%s: halted %v, want %v (Cleo's own is %s)", c.d.Scope, halted, want, cleos)
		}
	}
	if !frozen(anna, "base") || !frozen(bob, "base") || frozen(cleo, "base") || !frozen(cleo, "gpu") {
		t.Errorf("frozen: Anna %v, Bob %v, Cleo %v, Cleo on gpu %v", frozen(anna, "base"), frozen(bob, "base"), frozen(cleo, "base"), frozen(cleo, "gpu"))
	}
}

// Restoring one stop's network leaves cut what another stop, or a quarantine,
// still holds, and says so (spec §15.1).
func TestRestoringOneStopLeavesWhatAnotherHolds(t *testing.T) {
	ctx := t.Context()
	s, pool := newService(t)
	keys, err := keyring.Parse("k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.Audit = audit.New(pool, keys)
	s.Halt = func(ctx context.Context, id, _ string, _ audit.Event) (bool, error) {
		_, err := pool.Exec(ctx, `UPDATE igloos SET network_cut_at = coalesce(network_cut_at, now()) WHERE id = $1`, id)
		return true, err
	}
	anna := row(t, pool, `INSERT INTO users (display_name) VALUES ('Anna') RETURNING id::text`)
	bob := row(t, pool, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id::text`)
	igloo := func(owner, name, status string, vmid int) string {
		return row(t, pool, `INSERT INTO igloos (owner_id, name, status, vmid) VALUES ($1, $2, $3, $4) RETURNING id::text`, owner, name, status, vmid)
	}
	suspect, other, held := igloo(anna, "suspect", "running", 21000), igloo(bob, "other", "running", 21001), igloo(bob, "held", "quarantined", 21002)
	cut := func(d StopDraft) string {
		t.Helper()
		d.Mode, d.Reason = igloos.NetworkCut, "incident"
		stop, err := s.Begin(ctx, d, audit.Event{})
		if err == nil {
			err = s.Run(ctx, stop.ID, audit.Event{})
		}
		if err != nil {
			t.Fatal(err)
		}
		return stop.ID
	}
	isCut := func(id string) (cut bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT network_cut_at IS NOT NULL FROM igloos WHERE id = $1`, id).Scan(&cut); err != nil {
			t.Fatal(err)
		}
		return cut
	}
	restore := func(id string, restored int, kept ...StillCut) {
		t.Helper()
		n, still, err := s.RestoreNetwork(ctx, id, "all clear", audit.Event{})
		if err != nil || n != restored || !slices.Equal(still, kept) {
			t.Errorf("restored %d, still cut %+v, %v; want %d and %+v", n, still, err, restored, kept)
		}
	}
	one, everyone := cut(StopDraft{Scope: ScopeUsers, Targets: []string{anna}}), cut(StopDraft{Scope: ScopeAll})

	restore(everyone, 1, StillCut{IglooID: held, Name: "held", Why: "quarantine"}, StillCut{IglooID: suspect, Name: "suspect", Why: "stop"})
	if !isCut(suspect) || !isCut(held) || isCut(other) {
		t.Errorf("cut: suspect %v, held %v, other %v", isCut(suspect), isCut(held), isCut(other))
	}
	restore(one, 1)
	if isCut(suspect) {
		t.Error("the last stop's restore left the igloo cut")
	}

	// Two restores at once: each sees that the other lets go.
	for range 5 {
		a, b := cut(StopDraft{Scope: ScopeUsers, Targets: []string{anna}}), cut(StopDraft{Scope: ScopeUsers, Targets: []string{anna}})
		var both sync.WaitGroup
		for _, id := range []string{a, b} {
			both.Go(func() {
				if _, _, err := s.RestoreNetwork(ctx, id, "all clear", audit.Event{}); err != nil {
					t.Error(err)
				}
			})
		}
		both.Wait()
		if isCut(suspect) {
			t.Fatal("two restores at once left it cut")
		}
	}
}
