package main

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// mockCommands are what someone types in a mock igloo's terminal, a minute
// apart. One names a password, to show that it is hidden.
var mockCommands = []struct {
	dir, line string
	exit      int
}{
	{"/home/dev/work", "git clone https://github.com/firm/vendor-portal", 0},
	{"/home/dev/work/vendor-portal", "npm ci", 0},
	{"/home/dev/work/vendor-portal", "npm test", 1},
	{"/home/dev/work/vendor-portal", "PGPASSWORD=demo-only psql -h trades-uat.firm.example -U portal trades", 2},
	{"/home/dev/work/vendor-portal", "git log --oneline -5", 0},
	{"/home/dev/work/vendor-portal", "npm test -- --watch=false", 0},
	{"/home/dev/work/vendor-portal", "git commit -am 'Fix the invoice total'", 0},
}

// mockTyping is mockCommands as an agent reports them, the last at end. The
// same igloo and day give the same ids, so that a restart adds nothing.
func mockTyping(igloo string, end time.Time) agentapi.CommandEvents {
	var b agentapi.CommandEvents
	for i, c := range mockCommands {
		at := end.Add(time.Duration(i+1-len(mockCommands)) * time.Minute)
		b.Events = append(b.Events, agentapi.CommandEvent{ID: uuid.NewSHA1(uuid.Nil, fmt.Appendf(nil, "%s %s %d", igloo, end.Format(time.DateOnly), i)).String(),
			At: at, TTY: "/dev/pts/0", Dir: c.dir, ExitCode: c.exit, Command: c.line})
	}
	return b
}

// mockGuestTyping is what somebody with a terminal of their own in igloo types
// there, once a day.
func mockGuestTyping(igloo, person string, at time.Time) agentapi.CommandEvents {
	return agentapi.CommandEvents{Events: []agentapi.CommandEvent{{ID: uuid.NewSHA1(uuid.Nil, fmt.Appendf(nil, "%s %s %s", igloo, person, at.Format(time.DateOnly))).String(),
		At: at, TTY: "/dev/pts/7", Dir: "/home/dev/work", Command: "git diff --stat", SessionUser: person}}}
}

// seedMockCommands gives hugo, whose policy records commands (spec §30), three
// days of them in an igloo that is deleted by now, once.
func seedMockCommands(ctx context.Context, pool *pgxpool.Pool) error {
	q := store.New(pool)
	first, err := q.MarkImported(ctx, "mock_commands")
	if err != nil || first == 0 {
		return err
	}
	hugo, err := mockPerson(ctx, pool, "hugo")
	if err != nil {
		return err
	}
	redact, err := agentapi.NewRedactor(agentapi.DefaultRedaction)
	if err != nil {
		return err
	}
	const igloo = "00000000-0000-4000-8000-000000001213"
	p := store.AddCommandEventsParams{IglooName: "vendor-portal"}
	if err := p.UserID.Scan(hugo); err != nil {
		return err
	}
	if err := p.IglooID.Scan(igloo); err != nil {
		return err
	}
	for day := 1; day <= 3; day++ {
		for _, e := range mockTyping(igloo, time.Now().AddDate(0, 0, -day)).Events {
			p.Ids = append(p.Ids, pgtype.UUID{Bytes: uuid.MustParse(e.ID), Valid: true})
			p.Ats = append(p.Ats, pgtype.Timestamptz{Time: e.At, Valid: true})
			p.Ttys, p.Cwds, p.Commands = append(p.Ttys, e.TTY), append(p.Cwds, e.Dir), append(p.Commands, redact.Redact(e.Command))
			p.ExitCodes = append(p.ExitCodes, int16(e.ExitCode)) //nolint:gosec // from the list above
		}
	}
	_, err = q.AddCommandEvents(ctx, p)
	return err
}
