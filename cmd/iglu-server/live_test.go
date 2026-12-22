package main

import (
	"slices"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/ops"
)

func TestLiveHaltsAreRunningStopsAndFreezesInForce(t *testing.T) {
	now := time.Now()
	got := liveHalts([]ops.Freeze{
		{Scope: ops.ScopeTemplates, Targets: []string{"r"}, Message: "Upgrading R.", StartsAt: now.Add(-time.Minute)},
		{Scope: ops.ScopeUsers, Targets: []string{"a", "b"}, Message: "Call the desk.", StartsAt: now.Add(-time.Minute)},
		{Scope: ops.ScopeAll, Message: "Later.", StartsAt: now.Add(time.Hour)},
	}, []ops.Stop{
		{Scope: ops.ScopeAll, Done: 3, Failed: 1, Skipped: 1, Remaining: 7},
		{Scope: ops.ScopeAll, Done: 9, FinishedAt: &now},
	}, now)
	want := []live.Halt{
		{Kind: "emergency_stop", Scope: "all", Finished: 5, Total: 12},
		{Kind: "freeze", Scope: "templates", Targets: 1, Message: "Upgrading R."},
		{Kind: "freeze", Scope: "users", Targets: 2},
	}
	if !slices.Equal(got, want) {
		t.Errorf("halts = %+v, want %+v", got, want)
	}
}
