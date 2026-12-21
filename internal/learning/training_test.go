package learning

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestAPassCountsForItsVersionAndRecertPeriod(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	tut := Tutorial{ID: "handling-firm-data", Version: 2}
	pass := func(version int32, ago time.Duration) store.TutorialProgress {
		return store.TutorialProgress{PassedVersion: pgtype.Int4{Int32: version, Valid: true}, PassedAt: pgtype.Timestamptz{Time: now.Add(-ago), Valid: true}}
	}
	for name, c := range map[string]struct {
		p      store.TutorialProgress
		recert int
		want   bool
	}{
		"never passed":             {store.TutorialProgress{}, 0, false},
		"passed, no recert":        {pass(2, 1000*day), 0, true},
		"an older version":         {pass(1, day), 0, false},
		"within the recert period": {pass(2, 29*day), 30, true},
		"past the recert period":   {pass(2, 31*day), 30, false},
	} {
		if got := Current(tut, c.p, c.recert, now); got != c.want {
			t.Errorf("%s: Current = %v, want %v", name, got, c.want)
		}
	}
	got := Passed(Catalogue{tut.ID: tut}, map[string]store.TutorialProgress{tut.ID: pass(2, day), "gone": pass(1, day)}, 0, now)
	if len(got) != 1 || got[0] != tut.ID {
		t.Errorf("Passed = %v", got)
	}
}
