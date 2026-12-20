package platformlog

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Keep is how long platform_logs holds a line (spec §19.5).
const Keep = 7 * 24 * time.Hour

const (
	batch      = 5000
	pruneEvery = time.Hour
)

// Levels lists the log levels, lowest first.
var Levels = []string{"DEBUG", "INFO", "WARN", "ERROR"}

// AtLeast is level and the levels above it; all of them for "" or an
// unknown level.
func AtLeast(level string) []string {
	for i, l := range Levels {
		if strings.EqualFold(l, level) {
			return Levels[i:]
		}
	}
	return nil
}

// Archive copies the ring's lines to platform_logs and reads them back.
type Archive struct {
	Ring     *Ring
	db       *store.DB
	saved    int64
	prunedAt time.Time
	Now      func() time.Time
}

// NewArchive returns an archive of r's lines in pool's database.
func NewArchive(r *Ring, pool *pgxpool.Pool) *Archive {
	return &Archive{Ring: r, db: store.Route(pool), Now: time.Now}
}

// Flush copies the lines written since the last flush, and once an hour
// deletes lines older than Keep. Lines the ring dropped before a flush
// (50,000 lines while the database was away) are not copied.
func (a *Archive) Flush(ctx context.Context) error {
	q := store.New(a.db)
	for {
		lines, last, _ := a.Ring.Since(a.saved, batch)
		if len(lines) == 0 {
			a.saved = last
			break
		}
		p := store.InsertPlatformLogsParams{}
		for _, l := range lines {
			p.Ts = append(p.Ts, pgtype.Timestamptz{Time: l.TS, Valid: true})
			p.Levels = append(p.Levels, l.Level)
			p.Events = append(p.Events, l.Event)
			p.Msgs = append(p.Msgs, l.Msg)
			p.Lines = append(p.Lines, l.Raw)
		}
		if err := q.InsertPlatformLogs(ctx, p); err != nil {
			return fmt.Errorf("platformlog: save: %w", err)
		}
		a.saved = lines[len(lines)-1].Seq
	}
	if now := a.Now(); now.Sub(a.prunedAt) >= pruneEvery {
		if _, err := q.DeletePlatformLogsBefore(ctx, pgtype.Timestamptz{Time: now.Add(-Keep), Valid: true}); err != nil {
			return fmt.Errorf("platformlog: prune: %w", err)
		}
		a.prunedAt = now
	}
	return nil
}

// Before returns up to max saved lines older than before, newest first, at
// one of levels (any when empty) and holding text (any case).
func (a *Archive) Before(ctx context.Context, before time.Time, f Filter, max int) ([]Line, error) {
	levels := f.Levels
	if levels == nil {
		levels = []string{}
	}
	rows, err := store.New(a.db).PlatformLogsBefore(ctx, store.PlatformLogsBeforeParams{
		Before: pgtype.Timestamptz{Time: before, Valid: true}, Levels: levels,
		Text:        pgtype.Text{String: likeEscape(f.Text), Valid: f.Text != ""},
		EventPrefix: likeEscape(f.Event),
		MaxRows:     int32(min(max, 1000)), // #nosec G115 -- capped just here
	})
	if err != nil {
		return nil, fmt.Errorf("platformlog: read: %w", err)
	}
	out := make([]Line, len(rows))
	for i, r := range rows {
		out[i] = Line{TS: r.Ts.Time, Level: r.Level, Event: r.Event, Msg: r.Msg, Raw: r.Line}
	}
	return out, nil
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
