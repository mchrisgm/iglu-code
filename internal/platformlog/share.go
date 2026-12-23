package platformlog

import (
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// firstShared is the least number a shared line has (migration 00901), above
// those a server gives its own lines in memory. A console that began on one
// kind carries on from now when the other takes over.
const firstShared = int64(1e12)

// shared is where the servers put their newest lines for each other's
// consoles while two or more run (spec §15.3).
type shared struct {
	source string
	many   func() bool
	db     *store.DB
	saved  int64 // the last line of the ring that was put there; ShareLines only
}

func (s *shared) on() bool { return s != nil && s.many() }

// Share makes the ring's Source read the lines of every server from pool's
// database while many says that more than one runs. ShareLines puts them
// there. source is platform, egress, data or edge.
func (r *Ring) Share(pool *pgxpool.Pool, source string, many func() bool) {
	r.shared = &shared{source: source, many: many, db: store.Route(pool)}
}

// ShareLines puts the lines written since the last time where the other
// servers' consoles read them, if there are any other servers.
func (r *Ring) ShareLines(ctx context.Context) error {
	s := r.shared
	if !s.on() {
		return nil
	}
	waiting, _, _ := r.Since(s.saved, math.MaxInt)
	for lines := range slices.Chunk(waiting, batch) {
		p := store.AddConsoleLinesParams{Source: s.source}
		for _, l := range lines {
			p.Lines = append(p.Lines, string(l.Raw))
		}
		if err := store.New(s.db).AddConsoleLines(ctx, p); err != nil {
			return fmt.Errorf("platformlog: share: %w", err)
		}
		s.saved = lines[len(lines)-1].Seq
	}
	return nil
}

// TrimShared drops the shared lines beyond as many as the ring keeps, or all
// of them once this server is alone. One server does it for all.
func (r *Ring) TrimShared(ctx context.Context) error {
	p := store.TrimConsoleLinesParams{Source: r.shared.source}
	if r.shared.on() {
		p.Keep = int32(min(cap(r.lines), math.MaxInt32)) // #nosec G115 -- capped just here
	}
	if err := store.New(r.shared.db).TrimConsoleLines(ctx, p); err != nil {
		return fmt.Errorf("platformlog: trim: %w", err)
	}
	return nil
}

func (s *shared) last(ctx context.Context) (int64, error) {
	id, err := store.New(s.db).LastConsoleLine(ctx, s.source)
	if err != nil {
		return 0, fmt.Errorf("platformlog: %w", err)
	}
	return max(id, firstShared-1), nil
}

// page is how many shared lines are read at a time.
const page = 1000

func (s *shared) since(ctx context.Context, after int64, max int, keep func(Line) bool) ([]Line, int64, int, error) {
	if after < firstShared-1 {
		last, err := s.last(ctx)
		return nil, last, 0, err
	}
	// Lines are filtered here, so more than max are read; what one server
	// writes between two looks is far less than a ring's worth.
	rows, err := store.New(s.db).ConsoleLinesAfter(ctx, store.ConsoleLinesAfterParams{Source: s.source, After: after, MaxRows: Size})
	if err != nil {
		return nil, after, 0, fmt.Errorf("platformlog: %w", err)
	}
	if len(rows) == 0 {
		return nil, after, 0, nil
	}
	last, skipped := rows[0].ID, 0
	var lines []Line
	for _, row := range rows {
		l := sharedLine(row.ID, row.Line)
		switch {
		case keep != nil && !keep(l):
		case len(lines) == max:
			skipped++
		default:
			lines = append(lines, l)
		}
	}
	slices.Reverse(lines)
	return lines, last, skipped, nil
}

func (s *shared) before(ctx context.Context, before int64, max int, keep func(Line) bool) ([]Line, error) {
	if before == 0 {
		before = math.MaxInt64
	}
	var out []Line
	for {
		rows, err := store.New(s.db).ConsoleLinesBefore(ctx, store.ConsoleLinesBeforeParams{Source: s.source, Before: before, MaxRows: page})
		if err != nil {
			return nil, fmt.Errorf("platformlog: %w", err)
		}
		for _, row := range rows {
			if l := sharedLine(row.ID, row.Line); keep == nil || keep(l) {
				if out = append(out, l); len(out) == max {
					return out, nil
				}
			}
		}
		if len(rows) < page {
			return out, nil
		}
		before = rows[len(rows)-1].ID
	}
}

func sharedLine(id int64, raw string) Line {
	l := parse([]byte(raw), time.Time{})
	l.Seq = id
	return l
}
