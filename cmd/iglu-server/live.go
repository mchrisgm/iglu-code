package main

import (
	"context"
	"time"

	"github.com/mchrisgm/iglu-code/internal/capacity"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/ops"
)

// livePlatform reads Iglu's own share of the live console's header strip:
// node states and drain progress, the running limit, and what is halted
// (spec §19.5).
func livePlatform(room *capacity.Service, config capacity.Settings, controls *ops.Service) func(context.Context) (live.Platform, error) {
	return func(ctx context.Context) (live.Platform, error) {
		now := time.Now()
		nodes, err := room.Nodes(ctx, now)
		if err != nil {
			return live.Platform{}, err
		}
		used, err := room.Now(ctx, capacity.LimitsFrom(config))
		if err != nil {
			return live.Platform{}, err
		}
		freezes, err := controls.Freezes(ctx)
		if err != nil {
			return live.Platform{}, err
		}
		stops, err := controls.Stops(ctx)
		if err != nil {
			return live.Platform{}, err
		}
		out := live.Platform{Nodes: make(map[string]live.NodeState, len(nodes)), Running: used.Running, RunningCap: used.MaxRunning, Halts: liveHalts(freezes, stops, now)}
		for _, n := range nodes {
			out.Nodes[n.Node] = live.NodeState{State: n.State, ToMove: int(n.ToMove)}
		}
		return out, nil
	}
}

// liveHalts are the emergency stops still running and the freezes in force.
func liveHalts(freezes []ops.Freeze, stops []ops.Stop, now time.Time) []live.Halt {
	out := []live.Halt{}
	for _, s := range stops {
		if s.FinishedAt == nil {
			finished := s.Done + s.Failed + s.Skipped
			out = append(out, live.Halt{Kind: "emergency_stop", Scope: s.Scope, Targets: len(s.Targets), Finished: finished, Total: finished + s.Remaining})
		}
	}
	for _, f := range freezes {
		if !f.InForce(now) {
			continue
		}
		h := live.Halt{Kind: "freeze", Scope: f.Scope, Targets: len(f.Targets), Message: f.Message}
		if f.Scope == ops.ScopeUsers {
			h.Message = "" // written for the people it holds back
		}
		out = append(out, h)
	}
	return out
}
