package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListAIProviders lists the AI provider catalogue (spec §12.11).
func (s *Server) ListAIProviders(ctx context.Context, _ ListAIProvidersRequestObject) (ListAIProvidersResponseObject, error) {
	all, err := s.aiProviders.List(ctx)
	if err != nil {
		return nil, err
	}
	out := ListAIProviders200JSONResponse{Providers: make([]AIProvider, len(all))}
	for i, p := range all {
		out.Providers[i] = aiProviderRow(p)
	}
	return out, nil
}

// GetAIProvider returns one provider.
func (s *Server) GetAIProvider(ctx context.Context, request GetAIProviderRequestObject) (GetAIProviderResponseObject, error) {
	p, err := s.aiProviders.Get(ctx, request.Provider)
	if ref, ok := aiProviderRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetAIProvider200JSONResponse(aiProviderRow(p)), nil
}

// CreateAIProvider adds a provider.
func (s *Server) CreateAIProvider(ctx context.Context, request CreateAIProviderRequestObject) (CreateAIProviderResponseObject, error) {
	b := request.Body
	p, err := s.aiProviders.Create(ctx, b.Id, aiProviderDraft(b.Name, b.Description, b.EgressDomains, b.ExtensionIds, b.ViaGateway, b.DataTermsUrl, b.Enabled))
	if ref, ok := aiProviderRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, aiProviderEvent("ai_provider.create", p))
	return CreateAIProvider201JSONResponse(aiProviderRow(p)), nil
}

// ChangeAIProvider replaces a provider.
func (s *Server) ChangeAIProvider(ctx context.Context, request ChangeAIProviderRequestObject) (ChangeAIProviderResponseObject, error) {
	b := request.Body
	p, err := s.aiProviders.Change(ctx, request.Provider, b.Version, aiProviderDraft(b.Name, b.Description, b.EgressDomains, b.ExtensionIds, b.ViaGateway, b.DataTermsUrl, b.Enabled))
	if ref, ok := aiProviderRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, aiProviderEvent("ai_provider.change", p))
	return ChangeAIProvider200JSONResponse(aiProviderRow(p)), nil
}

func aiProviderDraft(name string, description *string, domains []string, extensions *[]string, viaGateway bool, terms *string, enabled bool) aiproviders.Draft {
	d := aiproviders.Draft{Name: name, EgressDomains: domains, ViaGateway: viaGateway, Enabled: enabled}
	if description != nil {
		d.Description = *description
	}
	if extensions != nil {
		d.ExtensionIDs = *extensions
	}
	if terms != nil {
		d.DataTermsURL = *terms
	}
	return d
}

func aiProviderEvent(action string, p aiproviders.Provider) audit.Event {
	return audit.Event{Action: action, TargetType: "ai_provider", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"name": p.Name, "version": p.Version, "egress_domains": p.EgressDomains, "extension_ids": p.ExtensionIDs,
			"via_gateway": p.ViaGateway, "enabled": p.Enabled}}
}

func aiProviderRow(p aiproviders.Provider) AIProvider {
	return AIProvider{Id: p.ID, Name: p.Name, Description: p.Description, EgressDomains: p.EgressDomains, ExtensionIds: p.ExtensionIDs,
		ViaGateway: p.ViaGateway, DataTermsUrl: p.DataTermsURL, Enabled: p.Enabled, Version: p.Version, UpdatedAt: p.UpdatedAt}
}

func aiProviderRefusal(err error) (refused, bool) {
	var p *aiproviders.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: packageRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetAIProviderResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateAIProviderResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeAIProviderResponse(w http.ResponseWriter) error { return r.write(w) }

// aiChoosable are the providers a person may choose for an igloo, with
// the ids they have acknowledged the usage policy for (spec §12.11).
func (s *Server) aiChoosable(ctx context.Context, user string, ents map[string]entitlements.Field) ([]aiproviders.Provider, []string, error) {
	if s.aiProviders == nil {
		return nil, nil, nil
	}
	all, err := s.aiProviders.List(ctx)
	if err != nil || len(all) == 0 {
		return nil, nil, err
	}
	only, err := egress.GatewayOnly(s.settings)
	if err != nil {
		return nil, nil, err
	}
	acked, err := s.aiProviders.Acknowledged(ctx, user)
	if err != nil {
		return nil, nil, err
	}
	return aiproviders.Choosable(all, entitled[[]string](ents, "ai.ai_providers"), only), acked, nil
}

// aiViolations are the chosen providers a person may not choose now: turned
// off, around the gateway in gateway-only mode, or never acknowledged.
func (s *Server) aiViolations(ctx context.Context, user string, ents map[string]entitlements.Field, chosen []string) ([]entitlements.Violation, error) {
	if len(chosen) == 0 {
		return nil, nil
	}
	choosable, acked, err := s.aiChoosable(ctx, user, ents)
	if err != nil {
		return nil, err
	}
	var out []entitlements.Violation
	for _, id := range chosen {
		switch {
		case !slices.ContainsFunc(choosable, func(p aiproviders.Provider) bool { return p.ID == id }):
			out = append(out, entitlements.Violation{Field: "ai.ai_providers", Code: "not_entitled", Message: fmt.Sprintf("You may not choose the AI provider %s.", id)})
		case !slices.Contains(acked, id):
			out = append(out, entitlements.Violation{Field: "ai.ai_providers", Code: "invalid", Message: fmt.Sprintf("Tick the AI usage policy for %s before choosing it.", id)})
		}
	}
	return out, nil
}

// AcknowledgeAIPolicy records that the person ticked the AI usage policy
// for a provider they may choose (spec §12.11).
func (s *Server) AcknowledgeAIPolicy(ctx context.Context, request AcknowledgeAIPolicyRequestObject) (AcknowledgeAIPolicyResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return AcknowledgeAIPolicy401JSONResponse{unauthenticated}, nil
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	choosable, _, err := s.aiChoosable(ctx, session.UserID, ents)
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(choosable, func(p aiproviders.Provider) bool { return p.ID == request.Body.Provider }) {
		return AcknowledgeAIPolicy404JSONResponse{Error: "not_found", Message: "That is not an AI provider you may choose."}, nil
	}
	var text string
	if err := s.settings.Decode("ai.usage_ack_text", &text); err != nil {
		return nil, err
	}
	first, err := s.aiProviders.Acknowledge(ctx, session.UserID, request.Body.Provider, text)
	if err != nil {
		return nil, err
	}
	if first {
		s.record(ctx, audit.Event{Action: "ai_policy.acknowledge", TargetType: "ai_provider", TargetID: request.Body.Provider, Outcome: audit.Success,
			Details: map[string]any{"text": text}})
	}
	return AcknowledgeAIPolicy204Response{}, nil
}

// GetAIUsage is the per-provider usage (spec §12.11) of the igloos whose
// owners the caller's igloos.read_all role reaches.
func (s *Server) GetAIUsage(ctx context.Context, req GetAIUsageRequestObject) (GetAIUsageResponseObject, error) {
	days := 30
	if req.Params.Days != nil {
		days = *req.Params.Days
	}
	if days < 1 || days > 395 {
		return GetAIUsage400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Choose between 1 and 395 days."}}, nil
	}
	me, _ := currentSession(ctx)
	held, err := s.roles.Effective(ctx, me.UserID, me.Admin())
	if err != nil {
		return nil, err
	}
	var reach aiproviders.Reach
	var scopes []roles.Scope
	reach.Everywhere, reach.CostCentres, scopes = held.Reach("igloos.read_all")
	if reach.Groups, err = s.roles.GroupsIn(ctx, scopes); err != nil {
		return nil, err
	}
	y, m, d := time.Now().UTC().Date()
	uses, err := s.aiProviders.Usage(ctx, time.Date(y, m, d-days+1, 0, 0, 0, 0, time.UTC), reach)
	if err != nil {
		return nil, err
	}
	out := GetAIUsage200JSONResponse{Days: days, Usage: make([]AIUsage, len(uses))}
	for i, u := range uses {
		out.Usage[i] = AIUsage{Provider: u.Provider, IglooId: u.IglooID, IglooName: u.IglooName, OwnerId: u.OwnerID, OwnerName: u.OwnerName,
			Day: openapi_types.Date{Time: u.Day}, Requests: u.Requests, BytesUp: u.BytesUp, BytesDown: u.BytesDown}
	}
	return out, nil
}
