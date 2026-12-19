package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/egress"
)

// ListEgressSets lists the egress set catalogue (spec §7.6).
func (s *Server) ListEgressSets(ctx context.Context, _ ListEgressSetsRequestObject) (ListEgressSetsResponseObject, error) {
	all, err := s.egressSets.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]EgressSet, len(all))
	for i, set := range all {
		out[i] = egressSetRow(set)
	}
	return ListEgressSets200JSONResponse{Sets: out}, nil
}

// GetEgressSet returns one set.
func (s *Server) GetEgressSet(ctx context.Context, request GetEgressSetRequestObject) (GetEgressSetResponseObject, error) {
	set, err := s.egressSets.Get(ctx, request.Set)
	if r, ok := egressRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	return GetEgressSet200JSONResponse(egressSetRow(set)), nil
}

// CreateEgressSet adds a set.
func (s *Server) CreateEgressSet(ctx context.Context, request CreateEgressSetRequestObject) (CreateEgressSetResponseObject, error) {
	b := request.Body
	set, err := s.egressSets.Create(ctx, b.Id, egressDraft(b.Name, b.Description, b.Domains, b.Owner, b.ReviewDue))
	if r, ok := egressRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, egressSetEvent("egress_set.create", set))
	return CreateEgressSet201JSONResponse(egressSetRow(set)), nil
}

// ChangeEgressSet replaces a set.
func (s *Server) ChangeEgressSet(ctx context.Context, request ChangeEgressSetRequestObject) (ChangeEgressSetResponseObject, error) {
	b := request.Body
	set, err := s.egressSets.Change(ctx, request.Set, b.Version, egressDraft(b.Name, b.Description, b.Domains, b.Owner, b.ReviewDue))
	if r, ok := egressRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, egressSetEvent("egress_set.change", set))
	return ChangeEgressSet200JSONResponse(egressSetRow(set)), nil
}

// DeleteEgressSet removes a set nothing names.
func (s *Server) DeleteEgressSet(ctx context.Context, request DeleteEgressSetRequestObject) (DeleteEgressSetResponseObject, error) {
	err := s.egressSets.Delete(ctx, request.Set)
	if r, ok := egressRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "egress_set.delete", TargetType: "egress_set", TargetID: request.Set, Outcome: audit.Success})
	return DeleteEgressSet204Response{}, nil
}

func egressDraft(name string, description *string, domains []string, owner openapi_types.UUID, review openapi_types.Date) egress.SetDraft {
	d := egress.SetDraft{Name: name, Domains: domains, ReviewDue: review.Time}
	if description != nil {
		d.Description = *description
	}
	if owner != uuid.Nil {
		d.Owner = owner.String()
	}
	return d
}

// egressSetEvent records a set as it now stands; it names its owner by id.
func egressSetEvent(action string, set egress.Set) audit.Event {
	return audit.Event{Action: action, TargetType: "egress_set", TargetID: set.ID, Outcome: audit.Success,
		Details: map[string]any{"name": set.Name, "version": set.Version, "domains": set.Domains, "owner": set.Owner,
			"review_due": set.ReviewDue.Format("2006-01-02")}}
}

func egressSetRow(set egress.Set) EgressSet {
	out := EgressSet{Id: set.ID, Name: set.Name, Description: set.Description, Domains: set.Domains,
		ReviewDue: openapi_types.Date{Time: set.ReviewDue}, Version: set.Version, UpdatedAt: set.UpdatedAt}
	if id, err := uuid.Parse(set.Owner); err == nil {
		out.Owner = &NamedRef{Id: id, Name: set.OwnerName}
	}
	return out
}

var egressRefusals = map[string]int{
	"not_found": http.StatusNotFound, "conflict": http.StatusConflict, "id_taken": http.StatusConflict,
	"name_taken": http.StatusConflict, "in_use": http.StatusConflict, "invalid": http.StatusUnprocessableEntity,
}

func egressRefusal(err error) (refused, bool) {
	var p *egress.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: egressRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetEgressSetResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateEgressSetResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeEgressSetResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeleteEgressSetResponse(w http.ResponseWriter) error { return r.write(w) }
