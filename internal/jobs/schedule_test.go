package jobs

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func date(s string) pgtype.Date {
	if s == "" {
		return pgtype.Date{}
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return pgtype.Date{Time: t, Valid: true}
}

// The clocks go forward in London on 28 March 2027 at 01:00 (to 02:00) and
// back on 31 October 2027 at 02:00 (to 01:00).
func TestAScheduleRunsAtItsLocalTimeWhateverTheClocksDo(t *testing.T) {
	for _, c := range []struct {
		name, line, tz, first, last, after string
		want                               []string
	}{
		{"every weekday at 07:00", "0 7 * * 1-5", "Europe/London", "", "", "2026-12-24T08:00:00Z",
			[]string{"2026-12-25T07:00:00Z", "2026-12-28T07:00:00Z"}},
		{"07:00 stays 07:00 in summer", "0 7 * * *", "Europe/London", "", "", "2027-03-27T00:00:00Z",
			[]string{"2027-03-27T07:00:00Z", "2027-03-28T06:00:00Z", "2027-03-29T06:00:00Z"}},
		{"07:00 stays 07:00 in winter", "0 7 * * *", "Europe/London", "", "", "2027-10-30T00:00:00Z",
			[]string{"2027-10-30T06:00:00Z", "2027-10-31T07:00:00Z", "2027-11-01T07:00:00Z"}},
		{"a time in the skipped hour still runs, once", "30 1 * * *", "Europe/London", "", "", "2027-03-27T12:00:00Z",
			[]string{"2027-03-28T01:30:00Z", "2027-03-29T00:30:00Z"}},
		{"each of two times in the skipped hour", "0,30 1 * * *", "Europe/London", "", "", "2027-03-27T12:00:00Z",
			[]string{"2027-03-28T01:00:00Z", "2027-03-28T01:30:00Z", "2027-03-29T00:00:00Z"}},
		{"a time after the change that comes before a skipped one", "10,35 2 * * *", "Australia/Lord_Howe", "", "", "2027-10-02T12:00:00Z",
			[]string{"2027-10-02T15:35:00Z", "2027-10-02T15:40:00Z", "2027-10-03T15:10:00Z"}},
		{"a time in the repeated hour runs once, the first time", "30 1 * * *", "Europe/London", "", "", "2027-10-30T12:00:00Z",
			[]string{"2027-10-31T00:30:00Z", "2027-11-01T01:30:00Z"}},
		{"after the first 01:30, the second is not a run", "30 1 * * *", "Europe/London", "", "", "2027-10-31T00:45:00Z",
			[]string{"2027-11-01T01:30:00Z"}},
		{"asked within the second 01:00 hour", "30 1 * * *", "Europe/London", "", "", "2027-10-31T01:10:00Z",
			[]string{"2027-11-01T01:30:00Z"}},
		{"every half hour goes by elapsed time forward", "*/30 * * * *", "Europe/London", "", "", "2027-03-28T00:15:00Z",
			[]string{"2027-03-28T00:30:00Z", "2027-03-28T01:00:00Z", "2027-03-28T01:30:00Z"}},
		{"and back", "*/30 * * * *", "Europe/London", "", "", "2027-10-31T00:15:00Z",
			[]string{"2027-10-31T00:30:00Z", "2027-10-31T01:00:00Z", "2027-10-31T01:30:00Z", "2027-10-31T02:00:00Z"}},
		{"midnight that does not exist", "0 0 * * *", "America/Asuncion", "", "", "2023-09-30T12:00:00Z",
			[]string{"2023-10-01T04:00:00Z", "2023-10-02T03:00:00Z"}},
		{"west of UTC", "0 18 * * *", "America/New_York", "", "", "2027-03-13T00:00:00Z",
			[]string{"2027-03-13T23:00:00Z", "2027-03-14T22:00:00Z"}},
		{"a zone with half an hour", "0 9 * * *", "Asia/Kolkata", "", "", "2026-12-22T00:00:00Z", []string{"2026-12-22T03:30:00Z"}},
		{"not before its first day", "0 7 * * *", "Asia/Tokyo", "2027-01-05", "", "2026-12-22T00:00:00Z", []string{"2027-01-04T22:00:00Z"}},
		{"nor after its last", "0 7 * * *", "Asia/Tokyo", "", "2026-12-23", "2026-12-22T00:00:00Z", []string{"2026-12-22T22:00:00Z"}},
		{"a day that never comes", "0 7 30 2 *", "UTC", "", "", "2026-12-22T00:00:00Z", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := ParseSchedule(c.line, c.tz, date(c.first), date(c.last))
			if err != nil {
				t.Fatal(err)
			}
			after, _ := time.Parse(time.RFC3339, c.after)
			n := len(c.want)
			if c.last != "" || n == 0 {
				n++ // there must be none after the last
			}
			var got []string
			for _, at := range s.Upcoming(after, n) {
				got = append(got, at.Format(time.RFC3339))
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestASchedulesLineIsFiveFieldsInAKnownZone(t *testing.T) {
	for _, c := range []struct{ line, tz, first, last, want string }{
		{"@daily", "UTC", "", "", "five parts"},
		{"@every 1s", "UTC", "", "", "five parts"},
		{"0 0 7 * * *", "UTC", "", "", "five parts"},
		{"TZ=Asia/Tokyo 7 * * *", "UTC", "", "", "five parts"},
		{"TZ=Asia/Tokyo 0 7 * * *", "UTC", "", "", "five parts"},
		{"61 7 * * *", "UTC", "", "", "cannot be read"},
		{"0 7 * * *", "Mars/Olympus", "", "", "time zone"},
		{"0 7 * * *", "", "", "", "time zone"},
		{"0 7 * * *", "Local", "", "", "time zone"},
		{"0 7 * * *", "../../etc/passwd", "", "", "time zone"},
		{"0 7 * * *", "UTC", "2027-01-02", "2027-01-01", "last day"},
	} {
		if _, err := ParseSchedule(c.line, c.tz, date(c.first), date(c.last)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q in %q: got %v, want %q", c.line, c.tz, err, c.want)
		}
	}
}

func TestLatestIsTheLastTimeMissed(t *testing.T) {
	s, err := ParseSchedule("*/15 * * * *", "UTC", pgtype.Date{}, pgtype.Date{})
	if err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	if last, n := s.Latest(due, due.Add(50*time.Minute)); !last.Equal(due.Add(45*time.Minute)) || n != 4 {
		t.Errorf("got %v, %d", last, n)
	}
	if last, n := s.Latest(due, due); !last.Equal(due) || n != 1 {
		t.Errorf("on time: got %v, %d", last, n)
	}
}
