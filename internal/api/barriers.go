package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
)

// ListBarriers lists the information barriers (spec §5.9).
func (s *Server) ListBarriers(ctx context.Context, _ ListBarriersRequestObject) (ListBarriersResponseObject, error) {
	all, err := s.barriers.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Barrier, len(all))
	for i, b := range all {
		out[i] = barrierRow(b)
	}
	return ListBarriers200JSONResponse{Barriers: out}, nil
}

// GetBarrier returns one barrier.
func (s *Server) GetBarrier(ctx context.Context, request GetBarrierRequestObject) (GetBarrierResponseObject, error) {
	b, err := s.barriers.Get(ctx, request.Id.String())
	if r, ok := barrierRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	return GetBarrier200JSONResponse(barrierRow(b)), nil
}

// CreateBarrier adds a barrier.
func (s *Server) CreateBarrier(ctx context.Context, request CreateBarrierRequestObject) (CreateBarrierResponseObject, error) {
	b, err := s.barriers.Create(ctx, barrierDraft(BarrierDraft(*request.Body)))
	if r, ok := barrierRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, barrierEvent("barrier.create", b))
	return CreateBarrier201JSONResponse(barrierRow(b)), nil
}

// ChangeBarrier replaces a barrier, at the version read.
func (s *Server) ChangeBarrier(ctx context.Context, request ChangeBarrierRequestObject) (ChangeBarrierResponseObject, error) {
	in := request.Body
	d := BarrierDraft{Name: in.Name, Description: in.Description, Mode: BarrierDraftMode(in.Mode), Owner: in.Owner, Enabled: in.Enabled,
		SideA: in.SideA, SideB: in.SideB}
	b, err := s.barriers.Change(ctx, request.Id.String(), in.Version, barrierDraft(d))
	if r, ok := barrierRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, barrierEvent("barrier.change", b))
	return ChangeBarrier200JSONResponse(barrierRow(b)), nil
}

func barrierDraft(in BarrierDraft) barriers.Draft {
	d := barriers.Draft{Name: in.Name, Mode: string(in.Mode), Enabled: in.Enabled, SideA: *ids(&in.SideA), SideB: *ids(&in.SideB)}
	if in.Description != nil {
		d.Description = *in.Description
	}
	if in.Owner != uuid.Nil {
		d.Owner = in.Owner.String()
	}
	return d
}

func refs(in []barriers.Ref) []NamedRef {
	out := make([]NamedRef, len(in))
	for i, r := range in {
		out[i] = NamedRef{Id: mustUUID(r.ID), Name: r.Name}
	}
	return out
}

// barrierEvent records a barrier as it now stands, its groups by id.
func barrierEvent(action string, b barriers.Barrier) audit.Event {
	side := func(in []barriers.Ref) []string {
		out := make([]string, len(in))
		for i, r := range in {
			out[i] = r.ID
		}
		return out
	}
	return audit.Event{Action: action, TargetType: "barrier", TargetID: b.ID, Outcome: audit.Success,
		Details: map[string]any{"name": b.Name, "version": b.Version, "mode": b.Mode, "enabled": b.Enabled, "owner": b.Owner,
			"side_a": side(b.SideA), "side_b": side(b.SideB)}}
}

func barrierRow(b barriers.Barrier) Barrier {
	out := Barrier{Id: mustUUID(b.ID), Name: b.Name, Description: b.Description, Mode: BarrierMode(b.Mode), Enabled: b.Enabled,
		SideA: refs(b.SideA), SideB: refs(b.SideB), Version: b.Version, UpdatedAt: b.UpdatedAt}
	if id, err := uuid.Parse(b.Owner); err == nil {
		out.Owner = &NamedRef{Id: id, Name: b.OwnerName}
	}
	return out
}

var barrierRefusals = map[string]int{
	"not_found": http.StatusNotFound, "conflict": http.StatusConflict, "name_taken": http.StatusConflict,
	"invalid": http.StatusUnprocessableEntity,
}

func barrierRefusal(err error) (refused, bool) {
	var p *barriers.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: barrierRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetBarrierResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateBarrierResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeBarrierResponse(w http.ResponseWriter) error { return r.write(w) }
