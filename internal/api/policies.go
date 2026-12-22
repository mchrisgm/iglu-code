package api

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/policies"
)

// ListPolicies lists every policy (spec §5.1).
func (s *Server) ListPolicies(ctx context.Context, _ ListPoliciesRequestObject) (ListPoliciesResponseObject, error) {
	all, err := s.policies.List(ctx)
	if err != nil {
		return nil, err
	}
	out, err := policyRows(all)
	return ListPolicies200JSONResponse{Policies: out}, err
}

// GetPolicy returns one policy.
func (s *Server) GetPolicy(ctx context.Context, request GetPolicyRequestObject) (GetPolicyResponseObject, error) {
	p, err := s.policies.Get(ctx, request.Policy.String())
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := policyRow(p)
	return GetPolicy200JSONResponse(out), err
}

// CreatePolicy stores a new policy.
func (s *Server) CreatePolicy(ctx context.Context, request CreatePolicyRequestObject) (CreatePolicyResponseObject, error) {
	d, err := policyDraft(request.Body.Name, request.Body.Description, request.Body.Kind, request.Body.Fields)
	if err != nil {
		return nil, err
	}
	p, err := s.policies.Create(ctx, d)
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, policyEvent("policy.create", p))
	out, err := policyRow(p)
	return CreatePolicy201JSONResponse(out), err
}

// ChangePolicy replaces a policy.
func (s *Server) ChangePolicy(ctx context.Context, request ChangePolicyRequestObject) (ChangePolicyResponseObject, error) {
	b := request.Body
	d, err := policyDraft(b.Name, b.Description, b.Kind, b.Fields)
	if err != nil {
		return nil, err
	}
	p, err := s.policies.Change(ctx, request.Policy.String(), b.Version, d)
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, policyEvent("policy.change", p))
	out, err := policyRow(p)
	return ChangePolicy200JSONResponse(out), err
}

// DeletePolicy removes a policy no group has.
func (s *Server) DeletePolicy(ctx context.Context, request DeletePolicyRequestObject) (DeletePolicyResponseObject, error) {
	err := s.policies.Delete(ctx, request.Policy.String())
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "policy.delete", TargetType: "policy", TargetID: request.Policy.String(), Outcome: audit.Success})
	return DeletePolicy204Response{}, nil
}

// ListGroupPolicies lists the policies on a group itself.
func (s *Server) ListGroupPolicies(ctx context.Context, request ListGroupPoliciesRequestObject) (ListGroupPoliciesResponseObject, error) {
	on, err := s.policies.OfGroup(ctx, request.Group.String())
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := policyRows(on)
	return ListGroupPolicies200JSONResponse{Policies: out}, err
}

// AttachGroupPolicy puts a policy on a group.
func (s *Server) AttachGroupPolicy(ctx context.Context, request AttachGroupPolicyRequestObject) (AttachGroupPolicyResponseObject, error) {
	err := s.policies.Attach(ctx, request.Group.String(), request.Body.Policy.String())
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "policy.attach", TargetType: "group", TargetID: request.Group.String(), Outcome: audit.Success,
		Details: map[string]any{"policy": request.Body.Policy.String()}})
	return AttachGroupPolicy204Response{}, nil
}

// DetachGroupPolicy takes a policy off a group.
func (s *Server) DetachGroupPolicy(ctx context.Context, request DetachGroupPolicyRequestObject) (DetachGroupPolicyResponseObject, error) {
	err := s.policies.Detach(ctx, request.Group.String(), request.Policy.String())
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "policy.detach", TargetType: "group", TargetID: request.Group.String(), Outcome: audit.Success,
		Details: map[string]any{"policy": request.Policy.String()}})
	return DetachGroupPolicy204Response{}, nil
}

// SetGroupPolicies makes a group's policies the ones named, as a roll back
// does (spec §13.2). It runs in the change's transaction, so a refusal
// part way changes nothing.
func (s *Server) SetGroupPolicies(ctx context.Context, request SetGroupPoliciesRequestObject) (SetGroupPoliciesResponseObject, error) {
	group := request.Group.String()
	now, err := s.policies.OfGroup(ctx, group)
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	want := map[string]bool{}
	for _, id := range request.Body.Policies {
		want[id.String()] = true
	}
	step := func(action, policy string, do func(context.Context, string, string) error) error {
		if err := do(ctx, group, policy); err != nil {
			return err
		}
		s.record(ctx, audit.Event{Action: action, TargetType: "group", TargetID: group, Outcome: audit.Success, Details: map[string]any{"policy": policy}})
		return nil
	}
	for _, p := range now {
		if !want[p.ID] && err == nil {
			err = step("policy.detach", p.ID, s.policies.Detach)
		}
		delete(want, p.ID)
	}
	for _, id := range slices.Sorted(maps.Keys(want)) {
		if err == nil {
			err = step("policy.attach", id, s.policies.Attach)
		}
	}
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	return SetGroupPolicies204Response{}, nil
}

// policyEvent records a policy as it now stands, every field included.
func policyEvent(action string, p policies.Policy) audit.Event {
	return audit.Event{Action: action, TargetType: "policy", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"name": p.Name, "kind": string(p.Kind), "version": p.Version, "fields": p.Fields}}
}

func policyDraft(name string, description *string, kind PolicyKind, fields *map[string]any) (policies.Draft, error) {
	d := policies.Draft{Name: name, Description: deref(description), Kind: policies.Kind(kind), Fields: map[string]json.RawMessage{}}
	for key, value := range deref(fields) {
		raw, err := json.Marshal(value)
		if err != nil {
			return d, err
		}
		d.Fields[key] = raw
	}
	return d, nil
}

func policyRow(p policies.Policy) (Policy, error) {
	out := Policy{Name: p.Name, Description: p.Description, Kind: PolicyKind(p.Kind), Builtin: p.Builtin, Version: p.Version,
		UpdatedAt: p.UpdatedAt, Attached: p.Attached, Fields: make(map[string]any, len(p.Fields))}
	for key, raw := range p.Fields {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return out, err
		}
		out.Fields[key] = v
	}
	return out, out.Id.UnmarshalText([]byte(p.ID))
}

func policyRows(list []policies.Policy) ([]Policy, error) {
	out := make([]Policy, len(list)) // never null in JSON
	for i, p := range list {
		var err error
		if out[i], err = policyRow(p); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// policyRefusals are the answers to what the policies package refuses.
var policyRefusals = map[string]int{
	"not_found": http.StatusNotFound, "group_not_found": http.StatusNotFound, "not_attached": http.StatusNotFound,
	"unknown_setting": http.StatusNotFound,
	"conflict":        http.StatusConflict, "builtin": http.StatusConflict, "name_taken": http.StatusConflict, "attached": http.StatusConflict,
	"invalid": http.StatusUnprocessableEntity, "invalid_field": http.StatusUnprocessableEntity, "wrong_kind": http.StatusUnprocessableEntity,
}

// policyRefusal turns a *policies.Problem into its answer, using the codes
// the groups and roles API already use for the same things.
func policyRefusal(err error) (refused, bool) {
	var p *policies.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	status, ok := policyRefusals[p.Code]
	code := p.Code
	switch code {
	case "conflict":
		code = "stale"
	case "builtin":
		code = "builtin_policy"
	case "group_not_found":
		code = "not_found"
	}
	r := refused{status: status, body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, ok
}

func (r refused) VisitGetPolicyResponse(w http.ResponseWriter) error         { return r.write(w) }
func (r refused) VisitCreatePolicyResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitChangePolicyResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitDeletePolicyResponse(w http.ResponseWriter) error      { return r.write(w) }
func (r refused) VisitListGroupPoliciesResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetGroupEffectiveSettingsResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitAttachGroupPolicyResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDetachGroupPolicyResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitSetGroupPoliciesResponse(w http.ResponseWriter) error  { return r.write(w) }

// GetSettingUsage lists the groups that set a policy field (spec §5.7).
func (s *Server) GetSettingUsage(ctx context.Context, request GetSettingUsageRequestObject) (GetSettingUsageResponseObject, error) {
	uses, err := s.policies.Usage(ctx, request.Key)
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]SettingGroupValue, len(uses)) // never null in JSON
	for i, u := range uses {
		row := SettingGroupValue{Group: u.Group, Policy: u.Policy, Kind: PolicyKind(u.Kind), Version: u.Version, Users: u.Users}
		if err := json.Unmarshal(u.Value, &row.Value); err != nil {
			return nil, err
		}
		if err := row.GroupId.UnmarshalText([]byte(u.GroupID)); err != nil {
			return nil, err
		}
		if err := row.PolicyId.UnmarshalText([]byte(u.PolicyID)); err != nil {
			return nil, err
		}
		out[i] = row
	}
	return GetSettingUsage200JSONResponse{Values: out}, nil
}

// SetGroupValue gives a group its own value for a policy field (spec §5.7).
func (s *Server) SetGroupValue(ctx context.Context, request SetGroupValueRequestObject) (SetGroupValueResponseObject, error) {
	b := request.Body
	value, err := json.Marshal(b.Value)
	if err != nil {
		return nil, err
	}
	policy := ""
	if b.Policy != nil {
		policy = b.Policy.String()
	}
	p, err := s.policies.SetForGroup(ctx, b.Group.String(), request.Key, value, policy, deref(b.Version))
	if r, ok := policyRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	e := policyEvent("policy.group_value.set", p)
	e.Details["group"], e.Details["key"] = b.Group.String(), request.Key
	s.record(ctx, e)
	out, err := policyRow(p)
	return SetGroupValue200JSONResponse(out), err
}

func (r refused) VisitGetSettingUsageResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitSetGroupValueResponse(w http.ResponseWriter) error   { return r.write(w) }
