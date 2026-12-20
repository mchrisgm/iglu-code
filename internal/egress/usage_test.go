package egress

import (
	"testing"
	"time"
)

func TestUsageAddsUpPerIglooHostAndMinute(t *testing.T) {
	u := &Usage{}
	ig := Igloo{ID: "igloo-1", Owner: "user-1"}
	a, b, other := u.open(ig, "pypi.org"), u.open(ig, "pypi.org"), u.open(Igloo{ID: "igloo-2", Owner: "user-2"}, "pypi.org")
	a.up.Add(10)
	a.down.Add(100)
	b.up.Add(1)
	other.down.Add(7)
	a.close()

	now := time.Date(2026, 12, 20, 9, 30, 41, 0, time.UTC)
	minute := now.Truncate(time.Minute)
	got := map[string]UsageRow{}
	for _, r := range u.Take(now) {
		got[r.Igloo] = r
	}
	if want := (UsageRow{Igloo: "igloo-1", Owner: "user-1", Host: "pypi.org", Minute: minute, Connections: 2, BytesUp: 11, BytesDown: 100}); got["igloo-1"] != want {
		t.Errorf("igloo-1 = %+v, want %+v", got["igloo-1"], want)
	}
	if got["igloo-2"].BytesDown != 7 || got["igloo-2"].Connections != 1 {
		t.Errorf("igloo-2 = %+v", got["igloo-2"])
	}

	// What was taken is not counted again; an open flow keeps counting, a closed one is gone.
	b.down.Add(3)
	rows := u.Take(now.Add(time.Minute))
	if len(rows) != 1 || rows[0].Igloo != "igloo-1" || rows[0].BytesDown != 3 || rows[0].Connections != 0 {
		t.Errorf("next minute = %+v, want only b's 3 bytes", rows)
	}
	if rows := u.Take(now.Add(2 * time.Minute)); len(rows) != 0 {
		t.Errorf("an idle minute = %+v, want nothing", rows)
	}
}
