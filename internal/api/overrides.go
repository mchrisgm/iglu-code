package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"net/http"
	"time"

	"github.com/mchrisgm/iglu-code/internal/overrides"
)

// ListOverrides lists every user override (spec §5.1).
func (s *Server) ListOverrides(ctx context.Context, _ ListOverridesRequestObject) (ListOverridesResponseObject, error) {
	all, err := s.overrides.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]UserOverride, len(all)) // never null in JSON
	for i, o := range all {
		if out[i], err = overrideRow(o); err != nil {
			return nil, err
		}
	}
	return ListOverrides200JSONResponse{Overrides: out}, nil
}

// GetOverride returns one person's override.
func (s *Server) GetOverride(ctx context.Context, request GetOverrideRequestObject) (GetOverrideResponseObject, error) {
	o, err := s.overrides.Get(ctx, request.User.String())
	if r, ok := overrideRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := overrideRow(o)
	return GetOverride200JSONResponse(out), err
}

// PutOverride gives a person an override or replaces theirs.
func (s *Server) PutOverride(ctx context.Context, request PutOverrideRequestObject) (PutOverrideResponseObject, error) {
	b := request.Body
	d := overrides.Draft{Reason: b.Reason, ExpiresAt: b.ExpiresAt, Fields: make(map[string]json.RawMessage, len(b.Fields))}
	for key, value := range b.Fields {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		d.Fields[key] = raw
	}
	by, _ := currentSession(ctx)
	o, err := s.overrides.Put(ctx, request.User.String(), b.Version, d, by.UserID)
	if r, ok := overrideRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "override.set", TargetType: "user", TargetID: request.User.String(), Outcome: audit.Success,
		Details: map[string]any{"fields": o.Fields, "reason": o.Reason, "expires_at": o.ExpiresAt, "version": o.Version}})
	out, err := overrideRow(o)
	return PutOverride200JSONResponse(out), err
}

// DeleteOverride removes a person's override.
func (s *Server) DeleteOverride(ctx context.Context, request DeleteOverrideRequestObject) (DeleteOverrideResponseObject, error) {
	err := s.overrides.Delete(ctx, request.User.String())
	if r, ok := overrideRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "override.delete", TargetType: "user", TargetID: request.User.String(), Outcome: audit.Success})
	return DeleteOverride204Response{}, nil
}

func overrideRow(o overrides.Override) (UserOverride, error) {
	out := UserOverride{User: o.User, Reason: o.Reason, ExpiresAt: o.ExpiresAt, Version: o.Version, UpdatedBy: o.UpdatedBy, UpdatedAt: o.UpdatedAt,
		Active: o.ExpiresAt == nil || o.ExpiresAt.After(time.Now()), Fields: make(map[string]any, len(o.Fields))}
	for key, raw := range o.Fields {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return out, err
		}
		out.Fields[key] = v
	}
	return out, out.UserId.UnmarshalText([]byte(o.UserID))
}

// overrideRefusals are the answers to what the overrides package refuses,
// in the codes the policies API uses for the same things.
var overrideRefusals = map[string]refused{
	"not_found":      {status: http.StatusNotFound, body: Error{Error: "not_found"}},
	"user_not_found": {status: http.StatusNotFound, body: Error{Error: "not_found"}},
	"conflict":       {status: http.StatusConflict, body: Error{Error: "stale"}},
	"invalid":        {status: http.StatusUnprocessableEntity, body: Error{Error: "invalid"}},
	"invalid_field":  {status: http.StatusUnprocessableEntity, body: Error{Error: "invalid_field"}},
}

func overrideRefusal(err error) (refused, bool) {
	var p *overrides.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	r, ok := overrideRefusals[p.Code]
	r.body.Message = p.Message
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, ok
}

func (r refused) VisitGetOverrideResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitPutOverrideResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitDeleteOverrideResponse(w http.ResponseWriter) error { return r.write(w) }
