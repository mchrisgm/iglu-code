package api

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/registry"
)

// GetEntitlements answers with what the signed-in person may do and how each
// value was reached (spec §5.3). Everyone signed in may read their own.
func (s *Server) GetEntitlements(ctx context.Context, _ GetEntitlementsRequestObject) (GetEntitlementsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetEntitlements401JSONResponse{ErrorJSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}}, nil
	}
	got, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	return GetEntitlements200JSONResponse(entitlementsOf(got)), nil
}

// GetGroupEffectiveSettings answers with what a member gets through one group.
func (s *Server) GetGroupEffectiveSettings(ctx context.Context, request GetGroupEffectiveSettingsRequestObject) (GetGroupEffectiveSettingsResponseObject, error) {
	// Refuses a group that does not exist, as the other group routes do.
	if _, err := s.policies.OfGroup(ctx, request.Group.String()); err != nil {
		if r, ok := policyRefusal(err); ok {
			return r, nil
		}
		return nil, err
	}
	got, err := s.entitlements.ForGroup(ctx, request.Group.String())
	if err != nil {
		return nil, err
	}
	return GetGroupEffectiveSettings200JSONResponse(entitlementsOf(got)), nil
}

// entitlementsOf lists fields by key, each with its steps.
func entitlementsOf(got map[string]entitlements.Field) Entitlements {
	keys := make([]string, 0, len(got))
	for key := range got {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	out := Entitlements{Fields: make([]Entitlement, len(keys))}
	for i, key := range keys {
		f := got[key]
		e := Entitlement{Key: key, Value: f.Value, Steps: make([]EntitlementStep, len(f.Steps))}
		for j, st := range f.Steps {
			e.Steps[j] = step(st)
		}
		out.Fields[i] = e
	}
	return out
}

func step(st entitlements.Step) EntitlementStep {
	out := EntitlementStep{Layer: EntitlementStepLayer(st.Layer), Value: st.Value, Changed: st.Changed}
	if st.PolicyID != "" {
		policyID, groupID := uuidOf(st.PolicyID), uuidOf(st.GroupID)
		out.Policy, out.PolicyId, out.Version, out.Group, out.GroupId = &st.Policy, &policyID, &st.Version, &st.Group, &groupID
	}
	if st.Reason != "" {
		out.Reason = &st.Reason
	}
	return out
}

// uuidOf parses an id the database gave, which is always valid.
func uuidOf(id string) openapi_types.UUID {
	var out openapi_types.UUID
	_ = out.UnmarshalText([]byte(id))
	return out
}

// ValidateSettings is the new-igloo dialog's dry run (spec §5.4, §6): the
// settings normalised against the signed-in person's entitlements, and what
// was refused.
func (s *Server) ValidateSettings(ctx context.Context, request ValidateSettingsRequestObject) (ValidateSettingsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ValidateSettings401JSONResponse{Error: unauthenticated.Error, Message: unauthenticated.Message}, nil
	}
	if request.Body == nil || request.Body.Settings == nil || len(request.Body.Settings) > 200 { // the limit in api/openapi.yaml
		return ValidateSettings400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Send the settings as an object of at most 200 entries."}}, nil
	}
	settings := make(map[string]json.RawMessage, len(request.Body.Settings))
	for key, v := range request.Body.Settings {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		settings[key] = raw
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	if ents, err = s.personaApp(ctx, session.UserID, ents); err != nil {
		return nil, err
	}
	ents, template, err := s.forTemplate(ctx, ents, deref(request.Body.TemplateId))
	if err != nil {
		return nil, err
	}
	normalised, violations, err := entitlements.ValidateSettings(registry.All(), ents, settings)
	if err != nil {
		return nil, err
	}
	group, no, err := s.pickBilling(ctx, session.UserID, ents, text(request.Body.BillingGroup))
	if err != nil {
		return nil, err
	}
	if no != nil && s.metering != nil { // Edit settings asks about the team an igloo is billed to already
		billed, err := s.metering.BilledTo(ctx, session.UserID)
		if err != nil {
			return nil, err
		}
		if asked := text(request.Body.BillingGroup); slices.ContainsFunc(billed, func(g pgtype.UUID) bool { return g.String() == asked }) {
			group, no = asked, nil
		}
	}
	if no != nil {
		return ValidateSettings422JSONResponse(no.body), nil
	}
	out := SettingsChecked{Settings: make(map[string]any, len(normalised)), Violations: violationsOut(violations)}
	if out.Estimate, out.Budgets, err = s.costAndBudgets(ctx, session.UserID, group, template.Kind, normalised); err != nil {
		return nil, err
	}
	for key, raw := range normalised {
		out.Settings[key] = raw
	}
	return ValidateSettings200JSONResponse(out), nil
}
