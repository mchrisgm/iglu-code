package platformlog

import (
	"context"
	"fmt"
	"testing"
)

func TestServersShowEachOthersLines(t *testing.T) {
	pool := newPool(t)
	ctx := context.Background()
	two := false
	many := func() bool { return two }
	a, b := New(3), New(3)
	a.Share(pool, "egress", many)
	b.Share(pool, "egress", many)
	other := New(3)
	other.Share(pool, "data", many)
	share := func() {
		t.Helper()
		for _, r := range []*Ring{a, b, other} {
			if err := r.ShareLines(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	msgs := func(lines []Line) (out string) {
		for _, l := range lines {
			out += l.Msg + " "
		}
		return out
	}
	say := func(r *Ring, msg string) {
		_, _ = fmt.Fprintf(r, `{"level":"INFO","igloo_id":"ig1","msg":%q}`+"\n", msg)
	}

	// Alone, a server shows its own lines from memory and stores none.
	say(a, "a1")
	say(other, "x1")
	share()
	src := Source{Ring: a}
	if got, err := src.Before(ctx, 0, 10); err != nil || msgs(got) != "a1 " {
		t.Fatalf("alone: %q %v", msgs(got), err)
	}
	seen, _ := src.Last(ctx)

	// With another it shows both servers', and a console that followed the
	// first carries on from now.
	two = true
	share()
	lines, seen, _, err := src.Since(ctx, seen, 10)
	if err != nil || len(lines) != 0 {
		t.Fatalf("the switch showed %q again: %v", msgs(lines), err)
	}
	say(b, "b1")
	say(a, "a2")
	share()
	if lines, seen, _, err = src.Since(ctx, seen, 10); err != nil || msgs(lines) != "a2 b1 " {
		t.Fatalf("both: %q %v", msgs(lines), err)
	}
	if lines, _, _, _ := src.Since(ctx, seen, 10); len(lines) != 0 {
		t.Errorf("shown twice: %q", msgs(lines))
	}
	if got, _ := src.Before(ctx, 0, 2); msgs(got) != "b1 a2 " {
		t.Errorf("newest = %q", msgs(got))
	} else if older, _ := src.Before(ctx, got[1].Seq, 2); msgs(older) != "a1 " {
		t.Errorf("older = %q", msgs(older))
	}
	kept := Source{Ring: b, Keep: func(l Line) bool { return l.Msg == "b1" && l.Igloo == "ig1" }}
	if got, _ := kept.Before(ctx, 0, 10); msgs(got) != "b1 " {
		t.Errorf("filtered = %q", msgs(got))
	}
	for i := range 4 {
		say(b, fmt.Sprintf("b%d", i+2))
		share()
	}
	if lines, _, skipped, _ := src.Since(ctx, seen, 3); msgs(lines) != "b3 b4 b5 " || skipped != 1 {
		t.Errorf("newest three = %q, %d skipped", msgs(lines), skipped)
	}

	// Each source keeps as many as a ring, and none once one server is left.
	if err := a.TrimShared(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := src.Before(ctx, 0, 10); msgs(got) != "b5 b4 b3 " {
		t.Errorf("trimmed to %q", msgs(got))
	}
	if got, _ := (Source{Ring: other}).Before(ctx, 0, 10); msgs(got) != "x1 " {
		t.Errorf("another source was trimmed: %q", msgs(got))
	}
	_, seen, _, _ = src.Since(ctx, seen, 3)
	two = false
	if err := a.TrimShared(ctx); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM console_lines WHERE source = 'egress'`).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d lines left: %v", left, err)
	}
	_, seen, _, _ = src.Since(ctx, seen, 3)
	say(a, "a3")
	if lines, _, _, _ := src.Since(ctx, seen, 10); msgs(lines) != "a3 " {
		t.Errorf("alone again: %q", msgs(lines))
	}
}
