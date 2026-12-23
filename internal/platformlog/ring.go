// Package platformlog keeps Iglu's own recent log lines for the live
// console (spec §19.5): an in-memory ring of the newest lines, which a worker
// copies to the platform_logs table for seven days.
package platformlog

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// Size is how many lines the ring keeps (spec §19.5).
const Size = 50_000

// maxLine caps one stored line; longer ones are cut, as no viewer needs more.
const maxLine = 16 << 10

// Line is one log line.
type Line struct {
	Seq   int64           `json:"seq"`
	TS    time.Time       `json:"ts"`
	Level string          `json:"level"`
	Event string          `json:"event,omitempty"`
	Msg   string          `json:"msg"`
	Raw   json.RawMessage `json:"line"`
	// Igloo is the line's igloo_id, for one igloo's logs; Raw carries it too.
	Igloo string `json:"-"`
}

// Ring is an io.Writer of JSON log lines that keeps the newest Size.
type Ring struct {
	mu      sync.Mutex
	lines   []Line // circular, len == cap once full
	start   int    // index of the oldest line
	next    int64  // Seq of the next line
	partial []byte
	shared  *shared // set by Share, before the first line is read
}

// New returns a ring keeping size lines.
func New(size int) *Ring {
	return &Ring{lines: make([]Line, 0, size), next: 1}
}

// Write takes whole lines; a line split across writes is kept until its end
// arrives. It never fails, so logging never blocks on the console.
func (r *Ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	data := append(r.partial, p...)
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		if line := bytes.TrimSpace(data[:i]); len(line) > 0 {
			r.add(parse(line, time.Now()))
		}
		data = data[i+1:]
	}
	r.partial = append([]byte(nil), data...)
	if len(r.partial) > maxLine {
		r.partial = r.partial[:0]
	}
	return len(p), nil
}

func (r *Ring) add(l Line) {
	l.Seq = r.next
	r.next++
	if len(r.lines) < cap(r.lines) {
		r.lines = append(r.lines, l)
		return
	}
	r.lines[r.start] = l
	r.start = (r.start + 1) % len(r.lines)
}

// parse reads the fields the viewer filters on from a slog JSON line. A line
// that is not JSON is kept as a message.
func parse(raw []byte, now time.Time) Line {
	if len(raw) > maxLine {
		raw = raw[:maxLine]
	}
	raw = storable(raw)
	var f struct {
		TS    time.Time `json:"ts"`
		Level string    `json:"level"`
		Event string    `json:"event"`
		Msg   string    `json:"msg"`
		Igloo string    `json:"igloo_id"`
	}
	if json.Unmarshal(raw, &f) != nil {
		msg, _ := json.Marshal(map[string]string{"msg": string(raw)}) // a map of strings: never fails
		return Line{TS: now, Level: "INFO", Msg: string(raw), Raw: msg}
	}
	if f.TS.IsZero() {
		f.TS = now
	}
	return Line{TS: f.TS, Level: strings.ToUpper(f.Level), Event: f.Event, Msg: f.Msg, Raw: append(json.RawMessage(nil), raw...), Igloo: f.Igloo}
}

// storable is raw without what PostgreSQL's text and jsonb refuse, broken
// UTF-8 and NULs, written out or escaped: one refused line would hold up the
// whole archive.
func storable(raw []byte) []byte {
	out := bytes.ReplaceAll(bytes.ToValidUTF8(raw, []byte("\uFFFD")), []byte{0}, []byte("\uFFFD"))
	for i := 0; i < len(out)-1; i++ {
		if out[i] != '\\' {
			continue
		}
		if bytes.HasPrefix(out[i:], []byte(`\u0000`)) {
			copy(out[i:], `\ufffd`)
		}
		i++ // the escaped character, which may be a backslash itself
	}
	return out
}

// at is the i-th line from the oldest.
func (r *Ring) at(i int) Line { return r.lines[(r.start+i)%len(r.lines)] }

// Since returns up to max lines after the line numbered after, oldest first,
// and how many newer lines it left out to stay within max (it keeps the
// newest) or that the ring had already dropped. last is the Seq to ask after
// next time.
func (r *Ring) Since(after int64, max int) (lines []Line, last int64, skipped int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	last = r.next - 1
	if len(r.lines) == 0 || after >= last {
		return nil, last, 0
	}
	oldest := r.at(0).Seq
	if after < oldest-1 {
		skipped = int(oldest - 1 - after)
		after = oldest - 1
	}
	n := int(last - after)
	if n > max {
		skipped += n - max
		n = max
	}
	lines = make([]Line, n)
	for i := range n {
		lines[i] = r.at(len(r.lines) - n + i)
	}
	return lines, last, skipped
}

// Last is the Seq of the newest line, 0 when none.
func (r *Ring) Last() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.next - 1
}

// Before returns up to max lines that keep accepts, newest first, older than
// the line numbered before (0 for the newest).
func (r *Ring) Before(before int64, max int, keep func(Line) bool) []Line {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []Line
	for i := len(r.lines) - 1; i >= 0 && len(out) < max; i-- {
		l := r.at(i)
		if before > 0 && l.Seq >= before {
			continue
		}
		if keep == nil || keep(l) {
			out = append(out, l)
		}
	}
	return out
}

// Filter is what the viewer's history asks for: one of Levels (any when
// empty), with Text anywhere in the line in any case, an event starting with
// Event, and only the lines about Igloo (an id) when it is set.
type Filter struct {
	Levels             []string
	Text, Event, Igloo string
}

// Keep reports whether a line passes the filter.
func (f Filter) Keep() func(Line) bool {
	text := strings.ToLower(f.Text)
	return func(l Line) bool {
		return (len(f.Levels) == 0 || slices.Contains(f.Levels, l.Level)) && strings.HasPrefix(l.Event, f.Event) &&
			(f.Igloo == "" || l.Igloo == f.Igloo) &&
			(text == "" || strings.Contains(strings.ToLower(string(l.Raw)), text))
	}
}

// ProvisionEvents start the events of building and updating igloos.
const ProvisionEvents = "provision."

// Source is the ring as a live console's log source, with only the lines
// Keep accepts when it is set. While other servers run, it has their lines
// too (Share).
type Source struct {
	*Ring
	Keep func(Line) bool
}

// Last is the Seq of the newest line.
func (s Source) Last(ctx context.Context) (int64, error) {
	if s.shared.on() {
		return s.shared.last(ctx)
	}
	return s.Ring.Last(), nil
}

// Before is Ring.Before, of the lines Keep accepts.
func (s Source) Before(ctx context.Context, before int64, max int) ([]Line, error) {
	if s.shared.on() {
		return s.shared.before(ctx, before, max, s.Keep)
	}
	return s.Ring.Before(before, max, s.Keep), nil
}

// Since is Ring.Since, of the lines Keep accepts.
func (s Source) Since(ctx context.Context, after int64, max int) ([]Line, int64, int, error) {
	if s.shared.on() {
		return s.shared.since(ctx, after, max, s.Keep)
	}
	if s.Keep == nil {
		lines, last, skipped := s.Ring.Since(after, max)
		return lines, last, skipped, nil
	}
	all, last, skipped := s.Ring.Since(after, math.MaxInt) // reading s.lines here would race with Write
	lines := slices.DeleteFunc(all, func(l Line) bool { return !s.Keep(l) })
	if len(lines) > max {
		skipped += len(lines) - max
		lines = lines[len(lines)-max:]
	} else if skipped > 0 {
		skipped = 0 // the ring dropped lines, but not necessarily kept ones
	}
	return lines, last, skipped, nil
}
