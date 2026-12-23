package commandaudit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// igloo is the test's one igloo, whose commands are recorded while on.
type igloo struct {
	store.Igloo
	on bool
}

func (i *igloo) Get(context.Context, string) (store.Igloo, error)        { return i.Igloo, nil }
func (i *igloo) CommandAudit(context.Context, store.Igloo) (bool, error) { return i.on, nil }

func setup(t *testing.T) (*Service, *pgxpool.Pool, *igloo) {
	t.Helper()
	t.Parallel()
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
	ig := &igloo{on: true}
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Alice Adams') RETURNING id`).Scan(&ig.OwnerID); err != nil {
		t.Fatal(err)
	}
	ig.ID, ig.Name = pgtype.UUID{Bytes: uuid.New(), Valid: true}, "risk"
	s := New(pool, audit.New(pool, keys), func() ([]string, error) { return append([]string{`CUST\d+`}, agentapi.DefaultRedaction...), nil })
	s.Igloos = ig
	return s, pool, ig
}

func typed(at time.Time, command string) agentapi.CommandEvent {
	return agentapi.CommandEvent{ID: uuid.NewString(), At: at, TTY: "/dev/pts/0", Dir: "/home/dev/work", Command: command}
}

var reader = audit.Event{Actor: audit.Actor{Display: "Gina Gray", Roles: []string{"command_auditor"}}}

func TestAReportIsStoredOnceRedactedAgain(t *testing.T) {
	s, _, ig := setup(t)
	now := time.Now().Truncate(time.Second)
	b := agentapi.CommandEvents{Events: []agentapi.CommandEvent{typed(now.Add(-time.Minute), "psql --password hunter2 CUST42"), typed(now.Add(time.Hour), "make")}}
	for range 2 { // the agent did not hear the first answer
		if err := s.Take(t.Context(), ig.ID.String(), b); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Read(t.Context(), Query{User: ig.OwnerID.String(), Igloo: ig.ID.String(), From: now.Add(-time.Hour), To: now.Add(time.Minute), Limit: 10, Reason: "Case 42: unusual traffic"}, reader)
	if err != nil || len(got) != 2 {
		t.Fatalf("read %d commands: %v", len(got), err)
	}
	// A clock that is ahead does not put a command after now.
	if got[0].Command != "make" || got[0].At.Time.After(time.Now()) || got[1].Command != "psql --password [masked] [masked]" || got[1].UserName != "Alice Adams" || got[1].IglooName != "risk" {
		t.Errorf("read %+v", got)
	}
}

func TestReportsThatAreRefused(t *testing.T) {
	s, pool, ig := setup(t)
	good := typed(time.Now(), "make")
	for what, e := range map[string]agentapi.CommandEvent{
		"no id":             {At: good.At, Command: "x"},
		"no time":           {ID: good.ID, Command: "x"},
		"no command":        {ID: good.ID, At: good.At},
		"a bad exit code":   {ID: good.ID, At: good.At, Command: "x", ExitCode: 256},
		"a NUL":             {ID: good.ID, At: good.At, Command: "x\x00"},
		"an escape":         {ID: good.ID, At: good.At, Command: "x", TTY: "\x1b[0m"},
		"text cut in half":  {ID: good.ID, At: good.At, Command: "\xff"},
		"a long command":    {ID: good.ID, At: good.At, Command: strings.Repeat("é", agentapi.MaxCommandLine+1)},
		"a long folder too": {ID: good.ID, At: good.At, Command: "x", Dir: strings.Repeat("a", agentapi.MaxCommandLine+1)},
	} {
		var why Invalid
		if err := s.Take(t.Context(), ig.ID.String(), agentapi.CommandEvents{Events: []agentapi.CommandEvent{good, e}}); !errors.As(err, &why) {
			t.Errorf("%s: %v", what, err)
		}
	}
	var why Invalid
	if err := s.Take(t.Context(), ig.ID.String(), agentapi.CommandEvents{Events: make([]agentapi.CommandEvent, agentapi.MaxCommandEvents+1)}); !errors.As(err, &why) {
		t.Errorf("too large a report: %v", err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO command_events SELECT gen_random_uuid(), $1, 'risk', $2, now(), now(), '', '', 0, 'x' FROM generate_series(1, $3)`, ig.ID, ig.OwnerID, MaxPerHour); err != nil {
		t.Fatal(err)
	}
	if err := s.Take(t.Context(), ig.ID.String(), agentapi.CommandEvents{Events: []agentapi.CommandEvent{good}}); !errors.Is(err, ErrTooMany) {
		t.Errorf("over the hourly limit: %v", err)
	}
	ig.on = false
	if err := s.Take(t.Context(), ig.ID.String(), agentapi.CommandEvents{Events: []agentapi.CommandEvent{good}}); !errors.Is(err, ErrOff) {
		t.Errorf("with command audit off: %v", err)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM command_events WHERE command <> 'x'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d refused commands were stored, %v", n, err)
	}
}

func TestEveryReadIsAuditedFirst(t *testing.T) {
	s, pool, ig := setup(t)
	now := time.Now().Truncate(time.Second)
	var events []agentapi.CommandEvent
	for i := range 5 {
		events = append(events, typed(now.Add(-time.Duration(i)*time.Minute), "step "+string(rune('a'+i))))
	}
	if err := s.Take(t.Context(), ig.ID.String(), agentapi.CommandEvents{Events: events, Lost: 7}); err != nil {
		t.Fatal(err)
	}
	q := Query{User: ig.OwnerID.String(), From: now.Add(-time.Hour), To: now.Add(time.Minute), Limit: 3, Reason: "  Case 42: unusual traffic "}
	first, err := s.Read(t.Context(), q, reader)
	if err != nil || len(first) != 3 || first[0].Command != "step a" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	q.Before = first[2].ID.String()
	second, err := s.Read(t.Context(), q, reader)
	if err != nil || len(second) != 2 || second[0].Command != "step d" {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	details := func(action string) (out []map[string]any) {
		rows, err := pool.Query(t.Context(), `SELECT target_type || ' ' || target_id, details_json FROM audit_events WHERE action = $1 ORDER BY id`, action)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var target string
			var raw []byte
			if err := rows.Scan(&target, &raw); err != nil {
				t.Fatal(err)
			}
			d := map[string]any{"target": target}
			if err := json.Unmarshal(raw, &d); err != nil {
				t.Fatal(err)
			}
			out = append(out, d)
		}
		return out
	}
	reads := details("command_audit.read")
	if len(reads) != 2 || reads[0]["reason"] != "Case 42: unusual traffic" || reads[0]["target"] != "user "+q.User || reads[0]["count"] != 3.0 || reads[1]["before"] != q.Before {
		t.Errorf("audited reads = %v", reads)
	}
	if lost := details("igloo.commands_lost"); len(lost) != 1 || lost[0]["count"] != 7.0 || lost[0]["target"] != "igloo "+ig.ID.String() {
		t.Errorf("lost commands = %v", lost)
	}

	for what, change := range map[string]func(*Query){
		"no reason":       func(q *Query) { q.Reason = "" },
		"a short reason":  func(q *Query) { q.Reason = "   case   " },
		"a long reason":   func(q *Query) { q.Reason = strings.Repeat("a", 501) },
		"nobody":          func(q *Query) { q.User = "" },
		"a bad igloo":     func(q *Query) { q.Igloo = "risk" },
		"an empty period": func(q *Query) { q.To = q.From },
		"too many":        func(q *Query) { q.Limit = 201 },
	} {
		bad := q
		change(&bad)
		var why Invalid
		if got, err := s.Read(t.Context(), bad, reader); !errors.As(err, &why) || got != nil {
			t.Errorf("%s: %d commands, %v", what, len(got), err)
		}
	}
	// A read that cannot be audited shows nothing.
	if _, err := pool.Exec(t.Context(), `ALTER TABLE audit_events RENAME TO audit_away`); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Read(t.Context(), q, reader); err == nil || got != nil {
		t.Errorf("an unaudited read gave %d commands, %v", len(got), err)
	}
}

// Spec §21.1: a data export holds commands only when a command auditor agrees,
// who is neither the officer nor the person; one yes covers one export.
func TestAnExportHoldsCommandsOnlyWithAnAuditorsYes(t *testing.T) {
	s, pool, ig := setup(t)
	ctx := t.Context()
	person := func(name string) (id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	alice, quinn, rita, gina := ig.OwnerID.String(), person("Quinn"), person("Rita"), person("Gina")
	if err := s.Take(ctx, ig.ID.String(), agentapi.CommandEvents{Events: []agentapi.CommandEvent{typed(time.Now().Add(-time.Minute), "make"), typed(time.Now(), "make test")}}); err != nil {
		t.Fatal(err)
	}
	const why = "Access request 12 of 3 March"
	none := func(when, officer string) {
		t.Helper()
		if got, use, err := s.ForExport(ctx, alice, officer, audit.Event{}); err != nil || use != nil || got.Commands != nil {
			t.Errorf("%s the export holds %s, %v", when, got.Commands, err)
		}
	}
	none("before asking", quinn)
	asked, err := s.Ask(ctx, alice, quinn, "  "+why+" ")
	if err != nil || asked.Reason != why || asked.SubjectName != "Alice Adams" || asked.RequestedByName != "Quinn" || asked.DecidedAt.Valid {
		t.Fatalf("asked %+v, %v", asked, err)
	}
	none("while waiting", quinn)
	id := asked.ID.String()
	for what, err := range map[string]error{
		"asking twice":            second(s.Ask(ctx, alice, quinn, why)),
		"asking for oneself":      second(s.Ask(ctx, quinn, quinn, why)),
		"approving one's own ask": second(s.Decide(ctx, id, quinn, true, "")),
		"approving about oneself": second(s.Decide(ctx, id, alice, true, "")),
	} {
		if !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if _, err := s.Ask(ctx, uuid.NewString(), quinn, why); !errors.Is(err, ErrNotFound) {
		t.Errorf("asking about nobody: %v", err)
	}
	var invalid Invalid
	if _, err := s.Ask(ctx, alice, rita, "please"); !errors.As(err, &invalid) {
		t.Errorf("asking without a reason: %v", err)
	}
	if got, err := s.Decide(ctx, id, gina, true, "Only for this case"); err != nil || !got.Approved.Bool || got.DecidedByName != "Gina" || got.Comment != "Only for this case" {
		t.Fatalf("approved %+v, %v", got, err)
	}
	if _, err := s.Decide(ctx, id, gina, false, ""); !errors.Is(err, ErrConflict) {
		t.Errorf("deciding twice: %v", err)
	}
	none("for another officer", rita)
	held, use, err := s.ForExport(ctx, alice, quinn, audit.Event{Actor: audit.Actor{Display: "Quinn"}})
	var got []map[string]any
	if err != nil || json.Unmarshal(held.Commands, &got) != nil || len(got) != 2 || got[0]["command"] != "make" || got[0]["igloo"] != "risk" || held.LeftOut != "" {
		t.Fatalf("approved export = %s (%s), %v", held.Commands, held.LeftOut, err)
	}
	if _, err := s.Ask(ctx, alice, quinn, why); !errors.Is(err, ErrConflict) {
		t.Errorf("asking again before the yes is used: %v", err)
	}
	if err := use(ctx); err != nil {
		t.Fatal(err)
	}
	none("after that export", quinn)
	var read string
	if err := pool.QueryRow(ctx, `SELECT details_json->>'reason' FROM audit_events WHERE action = 'command_audit.read' AND target_id = $1 AND details_json->>'request' = $2`, alice, id).Scan(&read); err != nil || read != why {
		t.Errorf("the export's read is audited with %q, %v", read, err)
	}

	// A yes lasts a week.
	again, err := s.Ask(ctx, alice, quinn, why)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Decide(ctx, again.ID.String(), gina, true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE command_export_requests SET decided_at = now() - interval '8 days' WHERE id = $1`, again.ID); err != nil {
		t.Fatal(err)
	}
	none("a week after the yes", quinn)
	if list, err := s.Requests(ctx, "", ""); err != nil || len(list) != 2 {
		t.Errorf("listed %d requests, %v", len(list), err)
	}
}

// Whoever types can fill the table, which must not keep evidence from being
// exported: the newest that fit are, and the bundle says what is missing.
func TestABigExportKeepsTheNewestAndSaysSo(t *testing.T) {
	s, pool, ig := setup(t)
	ctx := t.Context()
	start := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	if _, err := pool.Exec(ctx, `INSERT INTO command_events (id, igloo_id, igloo_name, user_id, at, received_at, cwd, tty, command, exit_code)
		SELECT gen_random_uuid(), $1, 'risk', $2, $3::timestamptz + n * interval '1 second', now(), '/', '', 'make ' || n, 0 FROM generate_series(1, 2500) n`, ig.ID, ig.OwnerID, start); err != nil {
		t.Fatal(err)
	}
	read := func() (got []map[string]any, left string) {
		t.Helper()
		held, err := s.Evidence(ctx, ig.ID, "incident 7", audit.Event{Actor: audit.Actor{Display: "Gina"}})
		if err != nil || json.Unmarshal(held.Commands, &got) != nil {
			t.Fatalf("%.200s, %v", held.Commands, err)
		}
		return got, held.LeftOut
	}
	if got, left := read(); len(got) != 2500 || got[0]["command"] != "make 1" || got[2499]["command"] != "make 2500" || left != "" {
		t.Errorf("%d commands, left out %q", len(got), left)
	}
	s.maxExport = 200 << 10
	got, left := read()
	if len(got) < 1000 || len(got) >= 2500 || got[len(got)-1]["command"] != "make 2500" {
		t.Fatalf("%d commands, the last %v", len(got), got[len(got)-1])
	}
	if first := start.Add(time.Duration(2501-len(got)) * time.Second).Format(time.RFC3339); !strings.Contains(left, first) {
		t.Errorf("left out %q, want it to name %s", left, first)
	}
	var count int
	var said string
	if err := pool.QueryRow(ctx, `SELECT (details_json->>'count')::int, details_json->>'left_out' FROM audit_events WHERE action = 'command_audit.read' ORDER BY id DESC LIMIT 1`).Scan(&count, &said); err != nil || count != len(got) || said != left {
		t.Errorf("audited %d, %q, %v", count, said, err)
	}
	s.maxExport = 1
	if got, left := read(); len(got) != 1 || left == "" {
		t.Errorf("a limit below one command gives %d, %q", len(got), left)
	}
}

func TestTheIglooListNamesEachIglooOnce(t *testing.T) {
	s, pool, ig := setup(t)
	ctx := t.Context()
	var bob pgtype.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Bob Brown') RETURNING id`).Scan(&bob); err != nil {
		t.Fatal(err)
	}
	risk, etl, quant := uuid.New(), uuid.New(), uuid.New()
	for i, e := range []struct {
		igloo uuid.UUID
		name  string
		user  pgtype.UUID
	}{{risk, "old-risk", ig.OwnerID}, {etl, "etl", ig.OwnerID}, {quant, "quant", bob}, {risk, "Risk", ig.OwnerID}, {quant, "quant", bob}} {
		if _, err := pool.Exec(ctx, `INSERT INTO command_events (id, igloo_id, igloo_name, user_id, at, received_at, cwd, tty, command, exit_code)
			VALUES ($1, $2, $3, $4, now() - interval '1 hour' + $5 * interval '1 minute', now(), '/', '', 'make', 0)`, uuid.New(), e.igloo, e.name, e.user, i); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ user, q, want string }{
		{"", "", "Risk etl quant"}, // the name it has now
		{"", "RI", "Risk"},
		{"", "old", ""},
		{ig.OwnerID.String(), "", "Risk etl"},
		{bob.String(), "", "quant"},
	} {
		rows, err := s.IglooList(ctx, c.user, c.q)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, r := range rows {
			names = append(names, r.IglooName)
		}
		slices.Sort(names)
		if got := strings.Join(names, " "); got != c.want {
			t.Errorf("igloos of %q named %q: %q, want %q", c.user, c.q, got, c.want)
		}
	}
	if _, err := s.IglooList(ctx, "someone", ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("a person who is not one: %v", err)
	}
}

func second[T any](_ T, err error) error { return err }

// Someone else's terminal in the igloo has their commands (spec §12.19), if
// the audit log knows that they were in: the igloo's owner may have made the
// report up.
func TestAGuestsCommandsAreTheirs(t *testing.T) {
	s, pool, ig := setup(t)
	ctx, now := t.Context(), time.Now()
	person := func(name string) (id string) {
		t.Helper()
		if err := pool.QueryRow(ctx, "INSERT INTO users (display_name) VALUES ($1) RETURNING id::text", name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	anna, sam, eve := person("Anna Ito"), person("Sam Support"), person("Eve Elsewhere")
	for who, action := range map[string]string{anna: "collab.join", sam: "support_access.start"} {
		if err := s.log.Write(ctx, audit.Event{Actor: audit.Actor{UserID: who}, Action: action, TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.log.Write(ctx, audit.Event{Actor: audit.Actor{UserID: eve}, Action: "collab.join", TargetType: "igloo", TargetID: uuid.NewString(), Outcome: audit.Success}); err != nil {
		t.Fatal(err)
	}
	b := agentapi.CommandEvents{}
	for i, e := range []struct{ by, command string }{{"", "owner"}, {anna, "anna"}, {sam, "sam"}, {eve, "eve"}, {"nobody", "nobody"}} {
		c := typed(now.Add(time.Duration(i-10)*time.Second), e.command)
		c.SessionUser = e.by
		b.Events = append(b.Events, c)
	}
	if err := s.Take(ctx, ig.ID.String(), b); err != nil {
		t.Fatal(err)
	}
	read := func(user, igloo string) string {
		t.Helper()
		rows, err := s.Read(ctx, Query{User: user, Igloo: igloo, From: now.Add(-time.Hour), To: now.Add(time.Minute), Limit: 10, Reason: "Case 42: unusual traffic"}, reader)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Command+" by "+r.UserName+" of "+r.OwnerName)
		}
		return strings.Join(out, ", ")
	}
	if got := read("", ig.ID.String()); got != "nobody by Alice Adams of Alice Adams, eve by Alice Adams of Alice Adams, sam by Sam Support of Alice Adams, anna by Anna Ito of Alice Adams, owner by Alice Adams of Alice Adams" {
		t.Errorf("the igloo's: %s", got)
	}
	if got := read(anna, ""); got != "anna by Anna Ito of Alice Adams" {
		t.Errorf("Anna's: %s", got)
	}
	if got := read(ig.OwnerID.String(), ""); strings.Contains(got, "anna") || !strings.Contains(got, "owner") {
		t.Errorf("the owner's: %s", got)
	}
	if list, err := s.IglooList(ctx, sam, ""); err != nil || len(list) != 1 {
		t.Errorf("igloos where Sam typed: %v %v", list, err)
	}
}
