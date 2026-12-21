package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/notify"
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
	if err := s.reportBoth(ctx, b); err != nil {
		return nil, err
	}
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
	if err := s.reportBoth(ctx, b); err != nil {
		return nil, err
	}
	return ChangeBarrier200JSONResponse(barrierRow(b)), nil
}

// GetBarrierMembers lists who is on each side of a barrier.
func (s *Server) GetBarrierMembers(ctx context.Context, request GetBarrierMembersRequestObject) (GetBarrierMembersResponseObject, error) {
	b, err := s.barriers.Get(ctx, request.Id.String())
	if r, ok := barrierRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	m, err := s.barriers.MembersOf(ctx, b)
	if err != nil {
		return nil, err
	}
	people := func(in []groups.Ref) []NamedRef {
		out := make([]NamedRef, len(in))
		for i, r := range in {
			out[i] = NamedRef{Id: mustUUID(r.ID), Name: r.Name}
		}
		return out
	}
	return GetBarrierMembers200JSONResponse{SideA: people(m.SideA), SideB: people(m.SideB), Both: people(m.Both)}, nil
}

// ListBarrierEvents lists the attempts barriers stopped in the last 30 days.
func (s *Server) ListBarrierEvents(ctx context.Context, request ListBarrierEventsRequestObject) (ListBarrierEventsResponseObject, error) {
	barrier := ""
	if request.Params.Barrier != nil {
		barrier = request.Params.Barrier.String()
	}
	all, err := s.barriers.Events(ctx, barrier, time.Now().AddDate(0, 0, -30))
	if err != nil {
		return nil, err
	}
	// A person or barrier deleted since keeps its name in the row but no id.
	ref := func(id, name string) NamedRef {
		r := NamedRef{Name: name}
		if id != "" {
			r.Id = mustUUID(id)
		}
		return r
	}
	out := make([]BarrierEvent, len(all))
	for i, e := range all {
		out[i] = BarrierEvent{Id: e.ID, Barrier: ref(e.BarrierID, e.Barrier), Actor: ref(e.Actor, e.ActorName),
			Other: ref(e.Other, e.OtherName), Purpose: BarrierEventPurpose(e.Purpose), At: e.At}
	}
	return ListBarrierEvents200JSONResponse{Events: out}, nil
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

func (r refused) VisitGetBarrierResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitCreateBarrierResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitChangeBarrierResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitGetBarrierMembersResponse(w http.ResponseWriter) error { return r.write(w) }

// reportBoth tells compliance and the barrier's owner who is on both sides
// of a barrier now in force, once per person and barrier (spec §5.9: existing
// objects that cross it, and people directory sync puts on both sides). Such
// people are across from everyone on either side until their groups change.
func (s *Server) reportBoth(ctx context.Context, b barriers.Barrier) error {
	if !b.Enabled {
		return nil
	}
	if rp, ok := ctx.Value(replayKey{}).(replay); ok && rp.trial {
		return nil // nobody is told of a change being tried
	}
	m, err := s.barriers.MembersOf(ctx, b)
	if err != nil || len(m.Both) == 0 {
		return err
	}
	to := s.holders(ctx, "barriers.manage", "")
	if b.Owner != "" && !slices.Contains(to, b.Owner) {
		to = append(to, b.Owner)
	}
	var fresh []string
	for _, r := range m.Both {
		if s.notify != nil {
			sent, err := s.notify.SendOnce(ctx, "barrier_both:"+b.ID+":"+r.ID, to, notify.Notice{Kind: notify.BarrierReport,
				Severity: "warning", Link: "/admin/barriers", Title: r.Name + " is on both sides of " + b.Name,
				Body: "They can share with neither side until their groups change."})
			if err != nil {
				return err
			}
			if !sent {
				continue
			}
		}
		fresh = append(fresh, r.ID)
	}
	if len(fresh) > 0 {
		s.record(ctx, audit.Event{Action: "barrier.report", TargetType: "barrier", TargetID: b.ID, Outcome: audit.Success,
			Details: map[string]any{"both_sides": fresh}})
	}
	return nil
}

// ReportDualSided reports everyone newly on both sides of a barrier: what a
// directory sync does is refused nowhere, so it is found here.
func (s *Server) ReportDualSided(ctx context.Context) error {
	if s.barriers == nil {
		return nil
	}
	all, err := s.barriers.List(ctx)
	if err != nil {
		return err
	}
	for _, b := range all {
		if err := s.reportBoth(ctx, b); err != nil {
			return err
		}
	}
	return nil
}
