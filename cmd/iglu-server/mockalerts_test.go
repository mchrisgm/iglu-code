package main

import (
	"errors"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// §17.4, §30: the demo has alerts of every state, readable as the engine's
// own, and a suggestion to exempt Developers. Nobody is told of them.
func TestTheMockOrganisationHasAlerts(t *testing.T) {
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(groups.Sync(ctx, pool), policies.Sync(ctx, pool)); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Parse(testKeys)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // a second start adds nothing
		if err := seedMockOrganisation(ctx, pool, keys); err != nil {
			t.Fatal(err)
		}
	}
	s := alerts.New(pool, nil)
	got, err := s.List(ctx, alerts.Viewer{ID: "00000000-0000-4000-8000-000000000001", Everywhere: true}, alerts.Filter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(mockAlerts) {
		t.Fatalf("%d alerts, want %d", len(got), len(mockAlerts))
	}
	states := map[string]bool{}
	for _, a := range got {
		states[a.Status] = true
		if a.LastAt.After(time.Now()) || a.Evidence.Summary == "" {
			t.Errorf("alert %+v", a)
		}
	}
	if len(states) != 4 {
		t.Errorf("states = %v, want all four", states)
	}
	suggested, err := s.Suggestions(ctx, alerts.Viewer{ID: "00000000-0000-4000-8000-000000000001", Everywhere: true})
	if err != nil || len(suggested["team-quota-pressure"]) != 1 || suggested["team-quota-pressure"][0].Name != "Developers" {
		t.Errorf("suggestions = %+v, %v", suggested, err)
	}
	var untold int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM alerts WHERE told_at IS NULL OR webhook_due_at IS NOT NULL").Scan(&untold); err != nil || untold > 0 {
		t.Errorf("%d alerts wait to be told, %v", untold, err)
	}
}
