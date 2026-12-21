package aiproviders

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestUsageSumsHostsToTheirProviderPerIglooAndDay(t *testing.T) {
	gw := Provider{ID: "gw", EgressDomains: []string{"ai.firm.example:8443"}}
	copilot := Provider{ID: "copilot", EgressDomains: []string{"*.githubcopilot.com", "shared.example"}}
	other := Provider{ID: "other", EgressDomains: []string{"shared.example"}}
	var ig pgtype.UUID
	_ = ig.Scan("00000000-0000-0000-0000-000000000001")
	day := func(d int) pgtype.Date {
		return pgtype.Date{Time: time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC), Valid: true}
	}
	row := func(host string, d int, n int64) store.AIEgressByDayRow {
		return store.AIEgressByDayRow{IglooID: ig, IglooName: pgtype.Text{String: "web", Valid: true}, Host: host, Day: day(d), Connections: n, BytesUp: n * 10, BytesDown: n * 100}
	}
	got := attribute([]Provider{gw, copilot, other}, []store.AIEgressByDayRow{
		row("api.githubcopilot.com", 21, 3), row("x.y.githubcopilot.com", 21, 2), row("githubcopilot.com", 21, 50),
		row("ai.firm.example", 21, 4), row("shared.example", 21, 1), row("api.githubcopilot.com", 20, 7),
	})
	want := []Use{
		{Provider: "copilot", Day: day(21).Time, Requests: 6, BytesUp: 60, BytesDown: 600},
		{Provider: "gw", Day: day(21).Time, Requests: 4, BytesUp: 40, BytesDown: 400},
		{Provider: "other", Day: day(21).Time, Requests: 1, BytesUp: 10, BytesDown: 100},
		{Provider: "copilot", Day: day(20).Time, Requests: 7, BytesUp: 70, BytesDown: 700},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		w.IglooID, w.IglooName = ig.Bytes, "web"
		if got[i] != w {
			t.Errorf("row %d: got %+v, want %+v", i, got[i], w)
		}
	}
}
