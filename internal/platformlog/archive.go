package platformlog

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// batch bounds one insert. How long platform_logs holds a line is the
// privacy purge job's setting (spec §19.5, §21.1).
const batch = 5000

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
	Ring  *Ring
	db    *store.DB
	saved int64
}

// NewArchive returns an archive of r's lines in pool's database.
func NewArchive(r *Ring, pool *pgxpool.Pool) *Archive {
	return &Archive{Ring: r, db: store.Route(pool)}
}

// Flush copies the lines written since the last flush. Lines the ring
// dropped before a flush (50,000 lines while the database was away) are not
// copied.
func (a *Archive) Flush(ctx context.Context) error {
	q := store.New(a.db)
	waiting, _, _ := a.Ring.Since(a.saved, math.MaxInt)
	for lines := range slices.Chunk(waiting, batch) {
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
		Igloo:       pgtype.Text{String: f.Igloo, Valid: f.Igloo != ""},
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
