package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// StreamIglooStats relays a running igloo's use every 5 seconds from its
// agent, for the live console drawer's charts (spec §19.5).
func (s *Server) StreamIglooStats(ctx context.Context, request StreamIglooStatsRequestObject) (StreamIglooStatsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return StreamIglooStats401JSONResponse{unauthenticated}, nil
	}
	ig, see, may, err := s.iglooFor(ctx, session, request.Id.String(), "ops.live.view")
	switch {
	case err != nil:
		return nil, err
	case !see:
		return StreamIglooStats404JSONResponse(noIgloo.body), nil
	case !may:
		return StreamIglooStats403JSONResponse{Error: "forbidden", Message: "Denied: watching an igloo needs ops.live.view for its owner."}, nil
	case ig.Status != "running":
		return StreamIglooStats409JSONResponse{Error: "not_running", Message: "The igloo is not running, so its agent cannot be asked."}, nil
	}
	x := ctx.Value(exchangeKey{}).(exchange)
	rc := http.NewResponseController(x.w)
	x.w.Header().Set("Content-Type", "application/x-ndjson")
	x.w.Header().Set("X-Accel-Buffering", "no")
	x.w.WriteHeader(http.StatusOK)
	_ = rc.Flush()
	enc := json.NewEncoder(x.w)
	streamCtx, cancel := s.watched(ctx, s.mayStill(request.Id.String(), "ops.live.view"))
	defer cancel()
	err = s.igloos.Stats(streamCtx, ig, func(sample agentapi.StatsSample) error {
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second)) // not every writer has deadlines
		if err := enc.Encode(sample); err != nil {
			return err
		}
		return rc.Flush()
	})
	if err != nil && streamCtx.Err() == nil {
		slog.WarnContext(ctx, "an igloo's stats stream ended", "event", "igloo_stats.failed", "error", err.Error())
	}
	return nil, nil
}

// GetIglooProcesses asks a running igloo's agent for its busiest processes
// and listening ports (spec §19.5).
func (s *Server) GetIglooProcesses(ctx context.Context, request GetIglooProcessesRequestObject) (GetIglooProcessesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIglooProcesses401JSONResponse{unauthenticated}, nil
	}
	ig, see, may, err := s.iglooFor(ctx, session, request.Id.String(), "ops.logs.read_workspace")
	switch {
	case err != nil:
		return nil, err
	case !see:
		return GetIglooProcesses404JSONResponse(noIgloo.body), nil
	case !may:
		return GetIglooProcesses403JSONResponse{Error: "forbidden", Message: "Denied: an igloo's processes need ops.logs.read_workspace for its owner."}, nil
	}
	ps, err := s.igloos.Processes(ctx, ig)
	switch {
	case errors.Is(err, igloos.ErrNotRunning):
		return GetIglooProcesses409JSONResponse{Error: "not_running", Message: "The igloo is not running, so its agent cannot be asked."}, nil
	case err != nil:
		slog.WarnContext(ctx, "an igloo's agent did not list its processes", "event", "igloo_processes.failed", "error", err.Error())
		return GetIglooProcesses502JSONResponse{Error: "agent_unavailable", Message: "The igloo's agent did not answer. Try again in a moment."}, nil
	}
	return processesResponse(ps), nil
}

// GetIglooPorts asks the same agent only for what listens: whoever may open
// the drawer sees the ports, without the processes' users or command lines
// (spec §19.5).
func (s *Server) GetIglooPorts(ctx context.Context, request GetIglooPortsRequestObject) (GetIglooPortsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIglooPorts401JSONResponse{unauthenticated}, nil
	}
	ig, see, may, err := s.iglooFor(ctx, session, request.Id.String(), "ops.live.view")
	switch {
	case err != nil:
		return nil, err
	case !see:
		return GetIglooPorts404JSONResponse(noIgloo.body), nil
	case !may:
		return GetIglooPorts403JSONResponse{Error: "forbidden", Message: "Denied: an igloo's ports need ops.live.view for its owner."}, nil
	}
	ps, err := s.igloos.Processes(ctx, ig)
	switch {
	case errors.Is(err, igloos.ErrNotRunning):
		return GetIglooPorts409JSONResponse{Error: "not_running", Message: "The igloo is not running, so its agent cannot be asked."}, nil
	case err != nil:
		slog.WarnContext(ctx, "an igloo's agent did not list its ports", "event", "igloo_ports.failed", "error", err.Error())
		return GetIglooPorts502JSONResponse{Error: "agent_unavailable", Message: "The igloo's agent did not answer. Try again in a moment."}, nil
	}
	out := GetIglooPorts200JSONResponse{Ports: make([]IglooPort, len(ps.Ports))}
	for i, p := range ps.Ports {
		out.Ports[i] = IglooPort{Port: p.Port, Address: p.Address, Process: p.Process}
	}
	return out, nil
}

// processesResponse writes the agent's answer as it is: its JSON is the
// IglooProcesses schema, which a test checks by decoding into the generated type.
type processesResponse agentapi.Processes

func (r processesResponse) VisitGetIglooProcessesResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	return json.NewEncoder(w).Encode(r)
}
