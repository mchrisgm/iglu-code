package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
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
	if err := s.reportBarrier(ctx, b); err != nil {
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
	if err := s.reportBarrier(ctx, b); err != nil {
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

// ListBarrierSuspensions lists what was shared before a barrier stood in the
// way and is now cut off.
func (s *Server) ListBarrierSuspensions(ctx context.Context, request ListBarrierSuspensionsRequestObject) (ListBarrierSuspensionsResponseObject, error) {
	b, err := s.barriers.Get(ctx, request.Id.String())
	if r, ok := barrierRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	all, err := s.barriers.Suspended(ctx, b.ID)
	if err != nil {
		return nil, err
	}
	out := make([]BarrierSuspension, len(all))
	for i, x := range all {
		out[i] = BarrierSuspension{Kind: BarrierSuspensionKind(x.Kind), Id: mustUUID(x.ID), Name: x.Name, Owners: x.OwnerNames, People: x.PeopleNames, Since: x.Since}
	}
	return ListBarrierSuspensions200JSONResponse{Suspended: out}, nil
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
func (r refused) VisitListBarrierSuspensionsResponse(w http.ResponseWriter) error {
	return r.write(w)
}

// reportBarrier tells of what a barrier as it now stands does to what was
// there before it: the people on both sides, and what it suspends.
func (s *Server) reportBarrier(ctx context.Context, b barriers.Barrier) error {
	if rp, ok := ctx.Value(replayKey{}).(replay); ok && rp.trial {
		return nil // nobody is told of a change being tried
	}
	to := s.holders(ctx, "barriers.manage", "")
	if b.Owner != "" && !slices.Contains(to, b.Owner) {
		to = append(to, b.Owner)
	}
	if err := s.reportBoth(ctx, b, to); err != nil {
		return err
	}
	return s.reportSuspended(ctx, b, to)
}

// reportBoth tells to who is on both sides of a barrier in force, once per
// person and barrier (spec §5.9: such as those directory sync puts there).
// They are across from everyone on either side until their groups change.
func (s *Server) reportBoth(ctx context.Context, b barriers.Barrier, to []string) error {
	if !b.Enabled {
		return nil
	}
	m, err := s.barriers.MembersOf(ctx, b)
	if err != nil || len(m.Both) == 0 {
		return err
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

var suspendedWords = map[string]string{barriers.Site: "site", barriers.Project: "project", barriers.DataSource: "data source", barriers.Igloo: "igloo"}

// reportSuspended works out what the barrier newly cuts off that was shared
// before (spec §5.9), and tells its owners and to.
func (s *Server) reportSuspended(ctx context.Context, b barriers.Barrier, to []string) error {
	var exempt []string
	if s.roles != nil {
		var err error
		if exempt, err = s.roles.Holders(ctx, "barriers.exempt"); err != nil {
			return err
		}
	}
	fresh, err := s.barriers.Suspend(ctx, b, exempt)
	if err != nil || len(fresh) == 0 {
		return err
	}
	list, names := make([]map[string]any, len(fresh)), make([]string, len(fresh))
	for i, x := range fresh {
		list[i] = map[string]any{"kind": x.Kind, "id": x.ID, "people": x.People}
		names[i] = "the " + suspendedWords[x.Kind] + " " + x.Name
		people := "1 person"
		if len(x.People) > 1 {
			people = strconv.Itoa(len(x.People)) + " people"
		}
		link := map[string]string{barriers.Project: "/projects/" + x.ID, barriers.DataSource: "/my-data", barriers.Igloo: "/igloos/" + x.ID}[x.Kind]
		s.tell(ctx, x.Owners, notify.Notice{Kind: notify.BarrierSuspended, Severity: "warning", Link: link,
			Title: "An information barrier now keeps " + people + " from " + names[i],
			Body:  "The barrier " + b.Name + " stands between them and it. Ask compliance if that is not right."})
	}
	s.record(ctx, audit.Event{Action: "barrier.report", TargetType: "barrier", TargetID: b.ID, Outcome: audit.Success,
		Details: map[string]any{"suspended": list}})
	const most = 5
	body := strings.Join(names[:min(most, len(names))], ", ")
	if len(names) > most {
		body += " and " + strconv.Itoa(len(names)-most) + " more"
	}
	s.tell(ctx, to, notify.Notice{Kind: notify.BarrierReport, Severity: "warning", Link: "/admin/barriers/" + b.ID,
		Title: b.Name + " cuts off what people shared before", Body: "It now keeps people on the other side from " + body + "."})
	return nil
}

// ReportBarriers reports what is new about every barrier: a directory sync
// that puts someone on both sides is refused nowhere, and a change of groups
// can leave something shared across a barrier, so both are found here.
func (s *Server) ReportBarriers(ctx context.Context) error {
	if s.barriers == nil {
		return nil
	}
	all, err := s.barriers.List(ctx)
	if err != nil {
		return err
	}
	for _, b := range all {
		if err := s.reportBarrier(ctx, b); err != nil {
			return err
		}
	}
	return nil
}
