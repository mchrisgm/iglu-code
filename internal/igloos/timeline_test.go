package igloos

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestTimelineShowsWhatTheOwnerMaySeeNewestFirst(t *testing.T) {
	f := newFixture(t, 100, 199)
	ctx := context.Background()
	id := f.igloo(t, "one", "running", 0, 0)
	q := store.New(f.pool)
	add := func(kind string, data map[string]any) {
		raw, _ := json.Marshal(data)
		if err := q.InsertIglooEvent(ctx, store.InsertIglooEventParams{IglooID: id, Kind: kind, DataJson: raw}); err != nil {
			t.Fatal(err)
		}
	}
	add("provision.step", map[string]any{"step": "clone", "ms": 1200}) // timings stay out
	add("agent.enrolled", map[string]any{})
	add("action.stop", map[string]any{"by": f.owner})
	add("action.done", map[string]any{"action": "stop", "ms": 900, "by": f.owner})
	add("settings.edited", map[string]any{"by": f.owner, "keys": []string{"resources.cores"}})
	add("reconcile.fixed", map[string]any{"what": "settings", "changes": map[string]any{"secret": "x"}})
	add("action.failed", map[string]any{"action": "start", "error": "the container did not start"})
	add("made.up", map[string]any{"error": "never shown"})
	ig, err := f.Get(ctx, id.String())
	if err != nil {
		t.Fatal(err)
	}

	page, err := f.Timeline(ctx, ig, 0, 3)
	if err != nil || len(page) != 3 {
		t.Fatalf("first page = %+v, %v", page, err)
	}
	if page[0].Kind != "action.failed" || page[0].Action != "start" || page[0].Error != "the container did not start" {
		t.Errorf("newest = %+v", page[0])
	}
	if page[1].Kind != "reconcile.fixed" || page[1].What != "settings" {
		t.Errorf("second = %+v", page[1])
	}
	if page[2].Kind != "settings.edited" || page[2].By != "Olga Owner" || !slices.Equal(page[2].Keys, []string{"resources.cores"}) {
		t.Errorf("third = %+v", page[2])
	}

	rest, err := f.Timeline(ctx, ig, page[2].ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range rest {
		kinds = append(kinds, e.Kind)
	}
	if !slices.Equal(kinds, []string{"action.done", "action.stop", "agent.enrolled", "created"}) {
		t.Errorf("the rest = %v", kinds)
	}
	if rest[0].By != "" || rest[1].By != "Olga Owner" || rest[3].ID != 0 || !rest[3].At.Equal(ig.CreatedAt.Time) {
		t.Errorf("done by %q, stop by %q, created %+v", rest[0].By, rest[1].By, rest[3])
	}
}
