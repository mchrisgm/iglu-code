package audit

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// lines reads a JSONL file as the IDs of its events, failing on anything else.
func lines(t *testing.T, path string) []int64 {
	t.Helper()
	f, err := os.Open(path) // #nosec G304 -- a test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var ids []int64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var line struct {
			ID     int64  `json:"id"`
			Action string `json:"action"`
			Hash   string `json:"hash"`
		}
		if err := json.Unmarshal(sc.Bytes(), &line); err != nil || line.Action == "" || len(line.Hash) != 64 {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		ids = append(ids, line.ID)
	}
	return ids
}

func TestTheSinkCopiesEventsOnceWithoutPersonalData(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	anna := person(t, pool, "Anna Ash")
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	day := time.Date(2026, 12, 18, 23, 0, 0, 0, time.UTC)
	start := func() *Sink {
		s := NewSink(l, path)
		s.Now = func() time.Time { return day }
		return s
	}
	flush := func(s *Sink, want int) {
		t.Helper()
		if n, err := s.Flush(ctx); err != nil || n != want {
			t.Fatalf("flush = %d %v, want %d", n, err, want)
		}
	}

	if err := l.Write(ctx, login(anna), login(anna)); err != nil {
		t.Fatal(err)
	}
	s := start()
	flush(s, 2)
	flush(s, 0)
	raw, err := os.ReadFile(path) // #nosec G304 -- a test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	for _, personal := range []string{"Anna", "203.0.113.9", "Firefox"} {
		if strings.Contains(string(raw), personal) {
			t.Errorf("the file holds %q: %s", personal, raw)
		}
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %v, want 0600", info.Mode().Perm())
	}

	// After a restart it carries on where the file ends.
	if err := l.Write(ctx, login(anna)); err != nil {
		t.Fatal(err)
	}
	// A restarted sink dates the file by its modification time, so make that
	// the sink's day whatever the real clock says.
	if err := os.Chtimes(path, day, day); err != nil {
		t.Fatal(err)
	}
	s = start()
	flush(s, 1)
	if got := lines(t, path); len(got) != 3 || got[0] != 1 || got[2] != 3 {
		t.Fatalf("ids = %v, want 1 2 3", got)
	}

	// A new day moves the old file aside under its date.
	day = day.Add(2 * time.Hour)
	if err := l.Write(ctx, login(anna)); err != nil {
		t.Fatal(err)
	}
	flush(s, 1)
	dated := filepath.Join(filepath.Dir(path), "audit-2026-12-18.jsonl")
	if got := lines(t, dated); len(got) != 3 {
		t.Fatalf("dated file ids = %v", got)
	}
	if got := lines(t, path); len(got) != 1 || got[0] != 4 {
		t.Fatalf("today's ids = %v, want 4", got)
	}

	// Without today's file (moved aside, nothing written since) it resumes from
	// the newest dated one, copying nothing twice.
	if err := os.Rename(path, filepath.Join(filepath.Dir(path), "audit-2026-12-19.jsonl")); err != nil {
		t.Fatal(err)
	}
	flush(start(), 0)
}

func TestTheDailyCheckRunsOnceADayAndRecordsItsResult(t *testing.T) {
	l, pool := newLog(t)
	ctx := context.Background()
	if err := l.Write(ctx, Event{Action: "settings.change", Outcome: Success}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	l.Now = func() time.Time { return now }
	var alerted []int64
	l.Broken = func(_ context.Context, at int64) { alerted = append(alerted, at) }
	for i, want := range []bool{true, false} {
		ran, err := l.CheckDaily(ctx)
		if err != nil || ran != want {
			t.Fatalf("check %d: ran = %v %v, want %v", i, ran, err, want)
		}
	}
	found, err := l.Find(ctx, Filter{ActionPrefix: "audit.verify"}, 0, 10)
	if err != nil || len(found) != 1 || found[0].Outcome != Success || string(found[0].Details) != `{"checked": 1}` {
		t.Fatalf("recorded = %+v %v", found, err)
	}

	// A broken chain is recorded as a failure, with where it breaks.
	if _, err := pool.Exec(ctx, `ALTER TABLE audit_events DISABLE TRIGGER audit_events_no_update`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE audit_events SET outcome = 'failure' WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	now = now.Add(24 * time.Hour)
	if ran, err := l.CheckDaily(ctx); err != nil || !ran {
		t.Fatalf("next day: ran = %v %v", ran, err)
	}
	found, err = l.Find(ctx, Filter{ActionPrefix: "audit.verify", Outcome: Failure}, 0, 10)
	if err != nil || len(found) != 1 || string(found[0].Details) != `{"broken_at": 1}` {
		t.Fatalf("recorded = %+v %v", found, err)
	}
	if len(alerted) != 1 || alerted[0] != 1 {
		t.Errorf("alerts = %v, want one at row 1", alerted)
	}
}

func TestDailyWaitsForThreeInTheMorning(t *testing.T) {
	l, _ := newLog(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 2, 59, 0, 0, time.UTC)
	l.Now = func() time.Time { return now }
	count := func() int {
		found, err := l.Find(ctx, Filter{ActionPrefix: "audit.verify"}, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	if err := l.Daily(ctx, Retention{}); err != nil || count() != 0 {
		t.Fatalf("before three: %v, %d checks", err, count())
	}
	now = now.Add(time.Minute)
	for range 2 {
		if err := l.Daily(ctx, Retention{}); err != nil {
			t.Fatal(err)
		}
	}
	if count() != 1 {
		t.Errorf("%d checks after three, want one", count())
	}
}
