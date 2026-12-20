package igloos

import (
	"context"
	"reflect"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

func TestCounts(t *testing.T) {
	f := newFixture(t, 100, 199)
	ctx := context.Background()
	a := f.igloo(t, "one", "running", 0, 0)
	b := f.igloo(t, "two", "running", 0, 0)
	f.igloo(t, "three", "queued", 0, 0)
	if _, err := f.pool.Exec(ctx, "UPDATE igloos SET template_id = 'python-data', template_version = '4', agent_version = '1.2.0' WHERE id = ANY($1)", []any{a, b}); err != nil {
		t.Fatal(err)
	}
	got, err := f.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := metrics.State{
		Igloos:    map[string]int{"running": 2, "queued": 1},
		Agents:    map[string]int{"1.2.0": 2},
		Templates: []metrics.TemplateCount{{Template: "python-data", Version: "4", Igloos: 2}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Counts = %+v, want %+v", got, want)
	}
}
