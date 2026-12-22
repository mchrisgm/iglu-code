package platformlog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

func TestTheRingKeepsTheNewestLinesAndSaysWhatItSkipped(t *testing.T) {
	r := New(3)
	if lines, last, skipped := r.Since(0, 10); lines != nil || last != 0 || skipped != 0 {
		t.Fatalf("empty ring: %v %d %d", lines, last, skipped)
	}
	// A line split across writes is kept until it ends; a non-JSON line is a message.
	_, _ = r.Write([]byte(`{"ts":"2026-12-20T10:00:00Z","level":"INFO","event":"a.b","msg":"one"}` + "\n" + `{"level":"warn","msg":"tw`))
	_, _ = r.Write([]byte(`o"}` + "\nplain text\n"))
	lines, last, skipped := r.Since(0, 10)
	if len(lines) != 3 || last != 3 || skipped != 0 {
		t.Fatalf("Since(0) = %d lines, last %d, skipped %d", len(lines), last, skipped)
	}
	if lines[0].Event != "a.b" || lines[1].Level != "WARN" || lines[1].Msg != "two" || lines[2].Msg != "plain text" || lines[2].Level != "INFO" {
		t.Errorf("parsed: %+v", lines)
	}
	if !strings.Contains(string(lines[2].Raw), `"plain text"`) {
		t.Errorf("a plain line is not kept as JSON: %s", lines[2].Raw)
	}

	for i := range 4 {
		_, _ = fmt.Fprintf(r, `{"level":"ERROR","msg":"m%d"}`+"\n", i)
	}
	// Lines 4..7 were written; the ring holds 5..7. Asking after 2 skips 3 and 4.
	lines, last, skipped = r.Since(2, 10)
	if len(lines) != 3 || lines[0].Seq != 5 || last != 7 || skipped != 2 {
		t.Errorf("after overflow: %d lines from %d, last %d, skipped %d", len(lines), lines[0].Seq, last, skipped)
	}
	// More than max keeps the newest.
	lines, _, skipped = r.Since(4, 2)
	if len(lines) != 2 || lines[0].Seq != 6 || skipped != 1 {
		t.Errorf("capped: %+v skipped %d", lines, skipped)
	}
	if got := r.Before(7, 5, Filter{Levels: AtLeast("error"), Text: "M1"}.Keep()); len(got) != 1 || got[0].Msg != "m1" {
		t.Errorf("Before = %+v", got)
	}
}

func TestSlogLinesGoInWhole(t *testing.T) {
	r := New(10)
	slog.New(slog.NewJSONHandler(r, nil)).Info("hello", "event", "x.y", "n", 3)
	lines, _, _ := r.Since(0, 10)
	if len(lines) != 1 || lines[0].Event != "x.y" || lines[0].Level != "INFO" || lines[0].TS.IsZero() {
		t.Fatalf("%+v", lines)
	}
}

func TestTheArchiveSavesAndReads(t *testing.T) {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	r := New(100)
	a := NewArchive(r, pool)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	_, _ = fmt.Fprintf(r, `{"ts":%q,"level":"WARN","event":"disk.low","msg":"100%% full"}`+"\n", now.Add(-time.Minute).Format(time.RFC3339))
	if err := a.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(r, `{"ts":%q,"level":"ERROR","msg":"later","igloo_id":"ig1"}`+"\n", now.Format(time.RFC3339))
	if err := a.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := a.Before(ctx, now.Add(time.Second), Filter{}, 10)
	if err != nil || len(got) != 2 || got[0].Msg != "later" || got[1].Event != "disk.low" {
		t.Fatalf("Before = %+v %v ", got, err)
	}
	// %, _ and \ in the text are matched as themselves.
	if got, err := a.Before(ctx, now.Add(time.Second), Filter{Levels: AtLeast("warn"), Text: "100%"}, 10); err != nil || len(got) != 1 {
		t.Errorf("filtered = %+v %v", got, err)
	}
	if got, _ := a.Before(ctx, now.Add(time.Second), Filter{Text: "1_0"}, 10); len(got) != 0 {
		t.Errorf("_ matched any character: %+v", got)
	}
	if got, _ := a.Before(ctx, now.Add(time.Second), Filter{Event: "disk."}, 10); len(got) != 1 || got[0].Event != "disk.low" {
		t.Errorf("by event = %+v", got)
	}
	if got, _ := a.Before(ctx, now.Add(time.Second), Filter{Igloo: "ig1"}, 10); len(got) != 1 || got[0].Msg != "later" {
		t.Errorf("by igloo = %+v", got)
	}
	if got := r.Before(0, 10, Filter{Igloo: "ig1"}.Keep()); len(got) != 1 || got[0].Msg != "later" {
		t.Errorf("by igloo in memory = %+v", got)
	}
}

func TestAFilteredSourceFollowsOnlyItsLines(t *testing.T) {
	r := New(10)
	src := Source{Ring: r, Keep: Filter{Event: ProvisionEvents}.Keep()}
	ctx := context.Background()
	start, _ := src.Last(ctx)
	for i := range 5 {
		_, _ = fmt.Fprintf(r, `{"level":"INFO","event":"provision.step_done","msg":"p%d"}`+"\n"+`{"level":"INFO","event":"http.request","msg":"h%d"}`+"\n", i, i)
	}
	lines, last, skipped, _ := src.Since(ctx, start, 3)
	if len(lines) != 3 || lines[0].Msg != "p2" || lines[2].Msg != "p4" || last != 10 || skipped != 2 {
		t.Fatalf("Since = %+v last %d skipped %d", lines, last, skipped)
	}
}

// PostgreSQL's jsonb and text refuse a NUL, and text refuses broken UTF-8;
// one such line must not stop the archive.
func TestALineNoDatabaseTakesIsMadeSafe(t *testing.T) {
	r := New(10)
	slog.New(slog.NewJSONHandler(r, nil)).Info("request", "event", "http.request", "path", "/\x00", "literal", `C:\u0000`)
	_, _ = r.Write([]byte("panic: \x00 boom \xff\n"))
	_, _ = r.Write([]byte(`{"msg":"` + strings.Repeat("é", maxLine) + "\"}\n")) // cut in the middle of a letter
	lines, _, _ := r.Since(0, 10)
	for _, l := range lines {
		if bytes.Contains(l.Raw, []byte(`:"/\u0000`)) || strings.ContainsRune(l.Msg, 0) || !utf8.ValidString(l.Msg) || !json.Valid(l.Raw) {
			t.Errorf("line = %q %s", l.Msg, l.Raw)
		}
	}
	if !bytes.Contains(lines[0].Raw, []byte(`C:\\u0000`)) {
		t.Errorf("text that only looks like a NUL changed: %s", lines[0].Raw)
	}

	pool := newPool(t)
	if err := NewArchive(r, pool).Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestAFlushSavesEveryLineThatWaited(t *testing.T) {
	pool := newPool(t)
	r := New(3 * batch)
	for i := range 2*batch + 1 {
		_, _ = fmt.Fprintf(r, "{\"msg\":\"line %d\"}\n", i)
	}
	if err := NewArchive(r, pool).Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM platform_logs").Scan(&n); err != nil || n != 2*batch+1 {
		t.Fatalf("saved %d lines, %v", n, err)
	}
}

func newPool(t *testing.T) *pgxpool.Pool {
	pool, err := pgxpool.New(t.Context(), storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	return pool
}
