package api

import (
	"context"
	"net/http"
	"slices"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

// ListPersonalSecrets lists the person's own secrets, never their values
// (spec §12.10, Profile → My secrets).
func (s *Server) ListPersonalSecrets(ctx context.Context, _ ListPersonalSecretsRequestObject) (ListPersonalSecretsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListPersonalSecrets401JSONResponse{unauthenticated}, nil
	}
	allowed, max, err := s.personalAllowance(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := ListPersonalSecrets200JSONResponse{Secrets: []PersonalSecret{}, Allowed: allowed, Max: max}
	if s.personal == nil {
		return out, nil
	}
	all, err := s.personal.List(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		out.Secrets = append(out.Secrets, personalRow(p))
	}
	return out, nil
}

// CreatePersonalSecret keeps a new personal secret, sealed.
func (s *Server) CreatePersonalSecret(ctx context.Context, request CreatePersonalSecretRequestObject) (CreatePersonalSecretResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return CreatePersonalSecret401JSONResponse(unauthenticated), nil
	}
	allowed, max, err := s.personalAllowance(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	if !allowed || s.personal == nil {
		return refused{status: http.StatusForbidden, body: Error{Error: "not_allowed", Message: "Your access does not include personal secrets. Request access to secrets.personal."}}, nil
	}
	d, ref, err := s.personalDraft(ctx, session.UserID, request.Body)
	if ref != nil || err != nil {
		return ref, err
	}
	p, err := s.personal.Create(ctx, session.UserID, max, d)
	if ref, ok := personalRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, personalEvent("personal_secret.create", session.UserID, p))
	return CreatePersonalSecret201JSONResponse(personalRow(p)), nil
}

// ChangePersonalSecret changes a personal secret, rotating it when a value
// comes with the change.
func (s *Server) ChangePersonalSecret(ctx context.Context, request ChangePersonalSecretRequestObject) (ChangePersonalSecretResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ChangePersonalSecret401JSONResponse(unauthenticated), nil
	}
	if s.personal == nil {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "You have no secret with that id."}}, nil
	}
	d, ref, err := s.personalDraft(ctx, session.UserID, request.Body)
	if ref != nil || err != nil {
		return ref, err
	}
	p, rotated, err := s.personal.Change(ctx, session.UserID, request.Id.String(), d)
	if ref, ok := personalRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, personalEvent("personal_secret.change", session.UserID, p))
	if rotated {
		s.record(ctx, personalEvent("personal_secret.rotate", session.UserID, p))
	}
	return ChangePersonalSecret200JSONResponse(personalRow(p)), nil
}

// DeletePersonalSecret deletes a personal secret; igloos lose it at the
// next reconcile pass.
func (s *Server) DeletePersonalSecret(ctx context.Context, request DeletePersonalSecretRequestObject) (DeletePersonalSecretResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return DeletePersonalSecret401JSONResponse{unauthenticated}, nil
	}
	if s.personal == nil {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "You have no secret with that id."}}, nil
	}
	name, err := s.personal.Delete(ctx, session.UserID, request.Id.String())
	if ref, ok := personalRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "personal_secret.delete", TargetType: "user", TargetID: session.UserID, Outcome: audit.Success,
		Details: map[string]any{"secret": name}})
	return DeletePersonalSecret204Response{}, nil
}

// personalAllowance reads secrets.personal and secrets.max_personal.
func (s *Server) personalAllowance(ctx context.Context, user string) (bool, int, error) {
	ents, err := s.entitlements.For(ctx, user)
	if err != nil {
		return false, 0, err
	}
	max := entitled[int](ents, "secrets.max_personal")
	if max == 0 {
		max = defaultMaxPersonal // §12.10's default; the field's own default must grant nothing
	}
	return entitled[bool](ents, "secrets.personal"), max, nil
}

const defaultMaxPersonal = 10

// personalDraft reads the body, holding its igloos to the person's own.
func (s *Server) personalDraft(ctx context.Context, user string, b *PersonalSecretDraft) (secrets.PersonalDraft, *refused, error) {
	if b == nil {
		return secrets.PersonalDraft{}, &refused{status: http.StatusBadRequest, body: Error{Error: "bad_request", Message: "Send the secret as JSON."}}, nil
	}
	d := secrets.PersonalDraft{Name: b.Name, Delivery: string(b.Delivery), Expires: b.ExpiresAt}
	if b.Value != nil {
		d.Value = *b.Value
	}
	if b.Description != nil {
		d.Description = *b.Description
	}
	if b.IglooIds == nil {
		return d, nil, nil
	}
	d.Igloos = []string{}
	var mine []string
	if s.igloos != nil {
		own, err := s.igloos.Of(ctx, user)
		if err != nil {
			return d, nil, err
		}
		for _, ig := range own {
			mine = append(mine, ig.ID.String())
		}
	}
	for _, id := range *b.IglooIds {
		if !slices.Contains(mine, id.String()) {
			return d, &refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: "Choose only igloos of your own."},
				details: map[string]any{"field": "igloos"}}, nil
		}
		d.Igloos = append(d.Igloos, id.String())
	}
	return d, nil, nil
}

func personalEvent(action, user string, p secrets.PersonalSecret) audit.Event {
	return audit.Event{Action: action, TargetType: "user", TargetID: user, Outcome: audit.Success,
		Details: map[string]any{"secret": p.Name, "delivery": p.Delivery, "igloos": p.Igloos, "expires": p.Expires}}
}

func personalRow(p secrets.PersonalSecret) PersonalSecret {
	out := PersonalSecret{Name: p.Name, Description: p.Description, Delivery: PersonalSecretDelivery(p.Delivery),
		ExpiresAt: p.Expires, CreatedAt: p.Created, RotatedAt: p.Rotated}
	out.Id = uuid.MustParse(p.ID)
	if p.Igloos != nil {
		ids := make([]openapi_types.UUID, 0, len(p.Igloos))
		for _, id := range p.Igloos {
			ids = append(ids, uuid.MustParse(id))
		}
		out.IglooIds = &ids
	}
	return out
}

var personalRefusals = map[string]int{"not_found": http.StatusNotFound, "invalid": http.StatusUnprocessableEntity,
	"name_taken": http.StatusConflict, "too_many": http.StatusConflict}

func personalRefusal(err error) (refused, bool) { return secretRefusalIn(err, personalRefusals) }

func (r refused) VisitCreatePersonalSecretResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangePersonalSecretResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeletePersonalSecretResponse(w http.ResponseWriter) error { return r.write(w) }
