package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/audit"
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
