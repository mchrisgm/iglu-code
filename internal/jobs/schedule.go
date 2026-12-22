package jobs

import (
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // every server knows every zone, whatever its image holds

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/robfig/cron/v3"
)

// Schedule is when a job runs: a cron line read in a time zone, between two
// days (spec §23.1).
type Schedule struct {
	spec *cron.SpecSchedule
	loc  *time.Location
	// everyHour says the hour field is *: such a schedule goes by elapsed
	// time, and any other by the clock on the wall.
	everyHour bool
	from      time.Time // the start of the first day; zero is no limit
	until     time.Time // the end of the last day; zero is no limit
}

// fiveFields is plain cron: minute, hour, day of month, month, day of week.
var fiveFields = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

// ParseSchedule reads a cron line of five fields, to be kept in tz from the
// first day to the last (each may be absent).
func ParseSchedule(line, tz string, first, last pgtype.Date) (Schedule, error) {
	if tz == "" || tz == "Local" {
		return Schedule{}, errors.New("name the time zone, such as Europe/London")
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return Schedule{}, fmt.Errorf("%q is not a time zone Iglu knows, such as Europe/London", tz)
	}
	fields := strings.Fields(line)
	if len(fields) != 5 || strings.Contains(fields[0], "=") { // cron reads a leading TZ= as a zone of its own
		return Schedule{}, errors.New("a schedule has five parts: minute, hour, day of the month, month and day of the week")
	}
	parsed, err := fiveFields.Parse(strings.Join(fields, " "))
	if err != nil {
		return Schedule{}, fmt.Errorf("this schedule cannot be read: %w", err)
	}
	spec, ok := parsed.(*cron.SpecSchedule)
	if !ok {
		return Schedule{}, errors.New("this schedule cannot be read")
	}
	s := Schedule{spec: spec, loc: loc, everyHour: spec.Hour>>63 == 1}
	spec.Location = time.UTC
	if s.everyHour {
		spec.Location = loc
	}
	day := func(d pgtype.Date, add int) time.Time {
		return time.Date(d.Time.Year(), d.Time.Month(), d.Time.Day()+add, 0, 0, 0, 0, loc)
	}
	if first.Valid {
		s.from = day(first, 0)
	}
	if last.Valid {
		s.until = day(last, 1)
	}
	if first.Valid && last.Valid && !s.from.Before(s.until) {
		return Schedule{}, errors.New("the last day is before the first")
	}
	return s, nil
}

// Next is the first time after after that the schedule names, or false when
// there is none left.
//
// The hours clocks skip and repeat are why this is not cron's own Next, which
// skips a job set for 01:30 on the night 01:00 becomes 02:00, and runs it
// twice on the night 02:00 becomes 01:00. Here it runs once on both: in the
// first, as long after the change as it was set after the skipped hour began.
func (s Schedule) Next(after time.Time) (time.Time, bool) {
	if after.Before(s.from) {
		after = s.from.Add(-time.Nanosecond)
	}
	next := time.Time{}
	if s.everyHour {
		next = s.spec.Next(after.In(s.loc))
	} else {
		// The clock on the wall, as if it were UTC, which skips nothing, from
		// before any hour it may have just skipped (no zone's change is above
		// two). What has run already is passed by. A skipped time runs later
		// than its wall says, so one after it can come first: look until the
		// wall is as late as what was found.
		wall := onWall(after.In(s.loc)).Add(-2 * time.Hour)
		for next.IsZero() || wall.Before(onWall(next.In(s.loc))) {
			if wall = s.spec.Next(wall); wall.IsZero() {
				break
			}
			if at := s.at(wall); at.After(after) && (next.IsZero() || at.Before(next)) {
				next = at
			}
		}
	}
	if next.IsZero() || !s.until.IsZero() && !next.Before(s.until) {
		return time.Time{}, false
	}
	return next.UTC(), true
}

func onWall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), time.UTC)
}

// at is the moment the clock on the wall shows wall: the first of two in a
// repeated hour, and in a skipped one the moment it would have been.
func (s Schedule) at(wall time.Time) time.Time {
	// The offset in force a day before is the one before any change that night.
	_, before := wall.AddDate(0, 0, -1).In(s.loc).Zone()
	old := wall.Add(-time.Duration(before) * time.Second)
	if _, now := old.In(s.loc).Zone(); now == before {
		return old // no change yet, or the first of two
	}
	t := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), 0, 0, s.loc)
	if onWall(t).Equal(wall) {
		return t
	}
	return old // skipped: the clock already shows the later hour
}

// Upcoming are the next n times after after, for the editor's preview.
func (s Schedule) Upcoming(after time.Time, n int) []time.Time {
	out := []time.Time{}
	for len(out) < n {
		next, ok := s.Next(after)
		if !ok {
			break
		}
		out = append(out, next)
		after = next
	}
	return out
}

// Latest is the last time from due to now that the schedule names, and how
// many there were; due is one of them.
func (s Schedule) Latest(due, now time.Time) (last time.Time, missed int) {
	last, missed = due, 1
	for {
		next, ok := s.Next(last)
		if !ok || next.After(now) {
			return last, missed
		}
		last = next
		missed++
	}
}
