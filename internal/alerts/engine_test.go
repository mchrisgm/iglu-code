package alerts

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Closing an alert calls off what Iglu had not begun, also what a pass that
// is already at work on it still has to do.
func TestClosingAnAlertCallsOffWhatIsPending(t *testing.T) {
	f := newFixture(t)
	harry := f.person(t, "Harry", "")
	v := Viewer{ID: harry, Everywhere: true}
	f.only(t, "crypto-mining")
	f.exec(t, `UPDATE anomaly_rules SET actions = '{alert,freeze_user,quarantine}' WHERE id = 'crypto-mining'`)
	f.busy(t, 31, 4)
	if err := f.svc.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	id := f.row(t, `SELECT id::text FROM alerts`)
	freeze := f.svc.FreezeUser
	f.svc.FreezeUser = func(ctx context.Context, user, why string) error {
		if _, err := f.svc.SetStatus(ctx, v, id, "false_positive", ""); err != nil {
			t.Error(err)
		}
		return freeze(ctx, user, why)
	}
	if err := f.svc.Act(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The freeze was under way, and the alert says that it happened.
	f.wantActions(t, "freeze_user done, quarantine cancelled")
	if want := []string{"freeze " + f.owner}; !slices.Equal(f.did, want) {
		t.Errorf("did %q, want %q", f.did, want)
	}
}

// An igloo that is saving itself is stopped after that, not taken for done.
func TestAStopWaitsForAnIglooThatIsBusy(t *testing.T) {
	f := newFixture(t)
	f.only(t, "crypto-mining")
	f.exec(t, `UPDATE anomaly_rules SET actions = '{alert,stop,freeze_user}' WHERE id = 'crypto-mining'`)
	f.busy(t, 31, 4)
	stop := f.svc.Stop
	f.svc.Stop = func(context.Context, string, string) error { return ErrLater }
	f.pass(t)
	f.wantActions(t, "stop pending, freeze_user done")
	f.svc.Stop = stop
	f.pass(t)
	f.wantActions(t, "stop pending, freeze_user done")
	f.now = f.now.Add(16 * time.Second)
	f.pass(t)
	f.wantActions(t, "stop done, freeze_user done")
	if want := []string{"freeze " + f.owner, "stop " + f.igloo}; !slices.Equal(f.did, want) {
		t.Errorf("did %q, want %q", f.did, want)
	}
}

// Two igloos of one person are two alerts: a quarantine of the first leaves
// the second, which goes on, to be quarantined too.
func TestTheNextIglooOfAPersonHasItsOwnAlert(t *testing.T) {
	f := newFixture(t)
	f.only(t, "egress-spike")
	f.exec(t, `UPDATE anomaly_rules SET actions = '{alert,quarantine}' WHERE id = 'egress-spike'`)
	first := f.igloo
	f.egress(t, f.at(5), 6*gb)
	f.pass(t)
	f.igloo = f.row(t, `INSERT INTO igloos (owner_id, name, status, vmid, template_id) VALUES ($1, 'spare', 'running', 201, 'base') RETURNING id::text`, f.owner)
	f.egress(t, f.now, 7*gb)
	f.pass(t)
	f.pass(t)
	if want := []string{"quarantine " + first, "quarantine " + f.igloo}; !slices.Equal(f.did, want) {
		t.Errorf("did %q, want %q", f.did, want)
	}
	f.want(t, "egress-spike 1 open", "egress-spike 1 open")
}

// What is counted by the hour still grows within one.
func TestMoreInTheSameHourIsSeen(t *testing.T) {
	f := newFixture(t)
	f.only(t, "bulk-data")
	source := f.source(t, "restricted")
	f.data(t, source, f.now, 6*gb)
	f.pass(t)
	f.want(t, "bulk-data 1 open")
	f.now = f.now.Add(10 * time.Minute)
	f.pass(t) // no more of it
	f.want(t, "bulk-data 1 open")
	f.data(t, source, f.now, 50*gb)
	f.pass(t)
	f.want(t, "bulk-data 2 open")
	if got := f.row(t, `SELECT evidence_json->>'value' FROM alerts`); got != "50" {
		t.Errorf("the evidence says %s GB, want 50", got)
	}
}

// What an erased person did stays in the counts for a while. It must not
// stop the rule for everyone else.
func TestAnErasedPersonHoldsUpNoRule(t *testing.T) {
	f := newFixture(t)
	f.only(t, "egress-spike")
	f.egress(t, f.now, 6*gb)
	f.exec(t, `UPDATE egress_usage SET user_id = gen_random_uuid()`)
	f.igloo = f.row(t, `INSERT INTO igloos (owner_id, name, status, vmid, template_id) VALUES ($1, 'spare', 'running', 201, 'base') RETURNING id::text`, f.owner)
	f.egress(t, f.now, 6*gb)
	f.pass(t)
	if got := f.row(t, `SELECT count(*)::text FROM alerts WHERE user_id = $1`, f.owner); got != "1" {
		t.Errorf("%s alerts about the owner, want 1", got)
	}
}

// An idle GPU that was used in between is stopped later than its owner was
// told, so they are told again.
func TestAWaitThatStartsAgainTellsTheOwnerAgain(t *testing.T) {
	f := newFixture(t)
	f.only(t, "gpu-idle")
	for i, percent := range []float64{1, 80, 1} {
		f.now = f.now.Add(time.Duration(i) * 30 * time.Minute)
		f.idleGPU(t, percent)
		f.pass(t)
	}
	f.wantActions(t, "notify_owner done, stop waiting")
	if n := len(f.toldTo(f.owner)); n != 2 {
		t.Errorf("the owner was told %d times, want 2", n)
	}
}

func TestAKeywordOfSeveralPartsEndsAWord(t *testing.T) {
	f := newFixture(t)
	f.only(t, "suspicious-command")
	f.command(t, "base64 -d model.b64 | sha256sum")
	f.command(t, "base64 -d | sha256sum")
	f.command(t, "nc -exact host 80")
	f.pass(t)
	f.want(t)
	f.command(t, "xmrigDaemon --background")
	f.pass(t)
	f.want(t, "suspicious-command 1 open")
}

// Hours of work come from people: a job that starts an igloo at night, or
// ends, does not make its owner one who works at night. They are kept only
// while a rule asks for them.
func TestOnlyPeopleWorkAtNight(t *testing.T) {
	f := newFixture(t)
	q := store.New(f.pool)
	hours := func() string { return f.row(t, `SELECT count(*)::text FROM active_hours`) }
	id, now := uuid(f.igloo), at(f.now)
	f.exec(t, `UPDATE anomaly_rules SET enabled = false WHERE signal = 'out_of_hours'`)
	if err := q.MarkIglooUsed(t.Context(), store.MarkIglooUsedParams{ID: id, At: at(f.at(60))}); err != nil || hours() != "0" {
		t.Errorf("with the rule off: %s hours, %v", hours(), err)
	}
	f.exec(t, `UPDATE anomaly_rules SET enabled = true WHERE signal = 'out_of_hours'`)
	if err := q.MarkIglooActive(t.Context(), store.MarkIglooActiveParams{ID: id, At: at(f.at(30))}); err != nil || hours() != "0" {
		t.Errorf("a job's end: %s hours, %v", hours(), err)
	}
	if err := q.MarkIglooUsed(t.Context(), store.MarkIglooUsedParams{ID: id, At: now}); err != nil || hours() != "1" {
		t.Errorf("someone at work: %s hours, %v", hours(), err)
	}
	later := at(f.now.Add(time.Hour))
	if err := q.MarkIgloosUsed(t.Context(), store.MarkIgloosUsedParams{Ids: []pgtype.UUID{id}, Now: later, Before: later}); err != nil || hours() != "2" {
		t.Errorf("through a tunnel: %s hours, %v", hours(), err)
	}
	if got := f.row(t, `SELECT last_active_at::text FROM igloos`); !strings.HasPrefix(got, "2026-12-22 15:00:30") {
		t.Errorf("last active %s", got)
	}
}

// Work at night counts against the nights before the window, whichever hours
// the rule has.
func TestSomeoneWhoWorksAtNightIsNoNews(t *testing.T) {
	for name, c := range map[string]struct {
		from, to string
		before   int // the hour they once worked in
		fires    bool
	}{
		"never at night":                {"0", "5", 10, true},
		"at night before":               {"0", "5", 3, false},
		"over midnight":                 {"22", "5", 21, true},
		"over midnight, a night before": {"22", "5", 23, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.only(t, "out-of-hours")
			f.exec(t, `UPDATE anomaly_rules SET condition_json = $1::jsonb WHERE id = 'out-of-hours'`, `{"from_hour": `+c.from+`, "to_hour": `+c.to+`}`)
			f.now = time.Date(2026, 12, 22, 2, 10, 0, 0, time.UTC)
			for day := 2; day <= 9; day++ {
				f.exec(t, `INSERT INTO active_hours VALUES ($1, $2)`, f.owner, time.Date(2026, 12, 22-day, 12, 0, 0, 0, time.UTC))
			}
			f.exec(t, `INSERT INTO active_hours VALUES ($1, $2), ($1, '2026-12-22 02:00Z')`, f.owner, time.Date(2026, 12, 15, c.before, 0, 0, 0, time.UTC))
			f.pass(t)
			if got := len(f.fired(t)) == 1; got != c.fires {
				t.Errorf("fires %v, want %v", got, c.fires)
			}
		})
	}
}
