package api

import (
	"context"
	"slices"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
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
	return GetEntitlements200JSONResponse(out), nil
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
