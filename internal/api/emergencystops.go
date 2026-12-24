package api

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/ops"
)

func emergencyStopOf(st ops.Stop) EmergencyStop {
	out := EmergencyStop{Id: uuidOf(st.ID), Scope: EmergencyStopScope(st.Scope), Targets: st.Targets, Mode: EmergencyStopMode(st.Mode), Reason: st.Reason,
		CreatedAt: st.CreatedAt, FinishedAt: st.FinishedAt, Done: st.Done, Failed: st.Failed, Skipped: st.Skipped, Remaining: st.Remaining}
	if out.Targets == nil {
		out.Targets = []string{}
	}
	if st.CreatedBy != "" {
		by := uuidOf(st.CreatedBy)
		out.CreatedBy = &by
	}
	if st.Items != nil {
		items := make([]EmergencyStopItem, len(st.Items))
		for i, it := range st.Items {
			items[i] = EmergencyStopItem{IglooId: uuidOf(it.IglooID), Name: it.Name, OwnerId: uuidOf(it.Owner), Status: EmergencyStopItemStatus(it.Status), FinishedAt: it.FinishedAt}
			if it.Error != "" {
				items[i].Error = &it.Error
			}
		}
		out.Items = &items
	}
	return out
}

// stopDraft reads and checks a draft; problem is set when it is invalid.
func stopDraft(in *EmergencyStopDraft) (d ops.StopDraft, field, problem string) {
	d = ops.StopDraft{Scope: string(in.Scope), Mode: string(in.Mode), Reason: in.Reason}
	if in.Targets != nil {
		d.Targets = *in.Targets
	}
	field, problem = d.Check()
	return d, field, problem
}

func invalidStop(field, message string) ErrorJSONResponse {
	return ErrorJSONResponse{Error: "invalid", Message: message, Details: &map[string]any{"field": field}}
}

const unknownTarget = "Each target must be an existing group, template or person."

// ListEmergencyStops lists the newest emergency stops (spec §15.1).
func (s *Server) ListEmergencyStops(ctx context.Context, _ ListEmergencyStopsRequestObject) (ListEmergencyStopsResponseObject, error) {
	if s.ops == nil {
		return nil, errNoOps
	}
	list, err := s.ops.Stops(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]EmergencyStop, len(list))
	for i, st := range list {
		out[i] = emergencyStopOf(st)
	}
	var mode string
	if err := s.settings.Decode("ops.stop_default_mode", &mode); err != nil {
		return nil, err
	}
	return ListEmergencyStops200JSONResponse{Stops: out, DefaultMode: ListEmergencyStops200JSONResponseBodyDefaultMode(mode)}, nil
}

// PreviewEmergencyStop says what a stop would reach and how to confirm it.
func (s *Server) PreviewEmergencyStop(ctx context.Context, request PreviewEmergencyStopRequestObject) (PreviewEmergencyStopResponseObject, error) {
	if s.ops == nil {
		return nil, errNoOps
	}
	d, field, problem := stopDraft(request.Body)
	if problem != "" {
		return PreviewEmergencyStop400JSONResponse{invalidStop(field, problem)}, nil
	}
	n, owners, phrase, ok, err := s.ops.Preview(ctx, d)
	if err != nil {
		return nil, err
	}
	if !ok {
		return PreviewEmergencyStop400JSONResponse{invalidStop("targets", unknownTarget)}, nil
	}
	return PreviewEmergencyStop200JSONResponse{Igloos: n, Owners: owners, Confirm: phrase}, nil
}

// CreateEmergencyStop starts an emergency stop once the admin has typed its
// confirmation phrase, and runs it in the background (spec §15.1).
func (s *Server) CreateEmergencyStop(ctx context.Context, request CreateEmergencyStopRequestObject) (CreateEmergencyStopResponseObject, error) {
	if s.ops == nil {
		return nil, errNoOps
	}
	d, field, problem := stopDraft(request.Body)
	if problem != "" {
		return CreateEmergencyStop400JSONResponse{invalidStop(field, problem)}, nil
	}
	phrase, ok, err := s.ops.Confirmation(ctx, d)
	if err != nil {
		return nil, err
	}
	if !ok {
		return CreateEmergencyStop400JSONResponse{invalidStop("targets", unknownTarget)}, nil
	}
	if request.Body.Confirm == nil || strings.TrimSpace(*request.Body.Confirm) != phrase {
		return CreateEmergencyStop400JSONResponse{invalidStop("confirm", "Type "+phrase+" to confirm the stop.")}, nil
	}
	session, _ := currentSession(ctx)
	by := audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)}
	stop, err := s.ops.Begin(ctx, d, by)
	if err != nil {
		return nil, err
	}
	if s.status != nil {
		s.status.Forget()
	}
	go func() {
		if err := s.ops.Run(context.WithoutCancel(ctx), stop.ID, by); err != nil {
			slog.ErrorContext(ctx, "an emergency stop did not finish", "event", "ops.emergency_stop_failed", "stop_id", stop.ID, "error", err.Error())
		}
	}()
	return CreateEmergencyStop202JSONResponse(emergencyStopOf(stop)), nil
}

// GetEmergencyStop gives one stop with each igloo's outcome.
func (s *Server) GetEmergencyStop(ctx context.Context, request GetEmergencyStopRequestObject) (GetEmergencyStopResponseObject, error) {
	if s.ops == nil {
		return nil, errNoOps
	}
	stop, err := s.ops.StopByID(ctx, request.Stop.String())
	switch {
	case errors.Is(err, ops.ErrNoStop):
		return GetEmergencyStop404JSONResponse{Error: "not_found", Message: "There is no emergency stop with that id."}, nil
	case err != nil:
		return nil, err
	}
	return GetEmergencyStop200JSONResponse(emergencyStopOf(stop)), nil
}

// RestoreEmergencyStopNetwork gives the igloos a network_cut stop reached
// their network back.
func (s *Server) RestoreEmergencyStopNetwork(ctx context.Context, request RestoreEmergencyStopNetworkRequestObject) (RestoreEmergencyStopNetworkResponseObject, error) {
	if s.ops == nil {
		return nil, errNoOps
	}
	reason := strings.TrimSpace(request.Body.Reason)
	if reason == "" {
		return RestoreEmergencyStopNetwork400JSONResponse{invalidStop("reason", "Give a reason.")}, nil
	}
	session, _ := currentSession(ctx)
	n, still, err := s.ops.RestoreNetwork(ctx, request.Stop.String(), reason, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)})
	switch {
	case errors.Is(err, ops.ErrNoStop):
		return RestoreEmergencyStopNetwork404JSONResponse{Error: "not_found", Message: "There is no emergency stop with that id."}, nil
	case errors.Is(err, ops.ErrNotNetworkCut):
		return RestoreEmergencyStopNetwork409JSONResponse{Error: "not_network_cut", Message: "Only a network_cut stop has a network to restore."}, nil
	case err != nil:
		return nil, err
	}
	out := RestoreEmergencyStopNetwork200JSONResponse{Restored: n, StillCut: []CutIgloo{}}
	for _, x := range still {
		out.StillCut = append(out.StillCut, CutIgloo{Id: uuidOf(x.IglooID), Name: x.Name, HeldBy: CutIglooHeldBy(x.Why)})
	}
	return out, nil
}
