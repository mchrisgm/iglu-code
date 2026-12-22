package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/packages"
)

// ListPackageRegistries lists the registry catalogue (spec §9.1).
func (s *Server) ListPackageRegistries(ctx context.Context, _ ListPackageRegistriesRequestObject) (ListPackageRegistriesResponseObject, error) {
	all, err := s.registries.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]PackageRegistry, len(all))
	for i, r := range all {
		out[i] = registryRow(r)
	}
	return ListPackageRegistries200JSONResponse{Registries: out}, nil
}

// GetPackageRegistry returns one registry.
func (s *Server) GetPackageRegistry(ctx context.Context, request GetPackageRegistryRequestObject) (GetPackageRegistryResponseObject, error) {
	r, err := s.registries.Get(ctx, request.Registry)
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetPackageRegistry200JSONResponse(registryRow(r)), nil
}

// CreatePackageRegistry adds a registry.
func (s *Server) CreatePackageRegistry(ctx context.Context, request CreatePackageRegistryRequestObject) (CreatePackageRegistryResponseObject, error) {
	b := request.Body
	r, err := s.registries.Create(ctx, b.Id, registryDraft(PackageRegistryDraft{Name: b.Name, Ecosystem: b.Ecosystem, Url: b.Url, Auth: b.Auth,
		SecretName: b.SecretName, CaBundle: b.CaBundle, TrustedHost: b.TrustedHost, PublicUpstream: b.PublicUpstream, Notes: b.Notes, Enabled: b.Enabled}))
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, registryEvent("package_registry.create", r))
	return CreatePackageRegistry201JSONResponse(registryRow(r)), nil
}

// ChangePackageRegistry replaces a registry.
func (s *Server) ChangePackageRegistry(ctx context.Context, request ChangePackageRegistryRequestObject) (ChangePackageRegistryResponseObject, error) {
	b := request.Body
	r, err := s.registries.Change(ctx, request.Registry, b.Version, registryDraft(PackageRegistryDraft{Name: b.Name, Ecosystem: b.Ecosystem,
		Url: b.Url, Auth: b.Auth, SecretName: b.SecretName, CaBundle: b.CaBundle, TrustedHost: b.TrustedHost, PublicUpstream: b.PublicUpstream, Notes: b.Notes, Enabled: b.Enabled}))
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, registryEvent("package_registry.change", r))
	return ChangePackageRegistry200JSONResponse(registryRow(r)), nil
}

// DeletePackageRegistry removes a registry.
func (s *Server) DeletePackageRegistry(ctx context.Context, request DeletePackageRegistryRequestObject) (DeletePackageRegistryResponseObject, error) {
	err := s.registries.Delete(ctx, request.Registry)
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "package_registry.delete", TargetType: "package_registry", TargetID: request.Registry, Outcome: audit.Success})
	return DeletePackageRegistry204Response{}, nil
}

func registryDraft(b PackageRegistryDraft) packages.RegistryDraft {
	d := packages.RegistryDraft{Name: b.Name, Ecosystem: string(b.Ecosystem), URL: b.Url, Enabled: b.Enabled == nil || *b.Enabled}
	if b.Auth != nil {
		d.Auth = string(*b.Auth)
	}
	if b.SecretName != nil {
		d.SecretName = *b.SecretName
	}
	if b.CaBundle != nil {
		d.CABundle = *b.CaBundle
	}
	if b.Notes != nil {
		d.Notes = *b.Notes
	}
	d.TrustedHost = b.TrustedHost != nil && *b.TrustedHost
	d.Public = b.PublicUpstream != nil && *b.PublicUpstream
	return d
}

// registryEvent records a registry as it now stands; the secret's name is
// not the secret.
func registryEvent(action string, r packages.Registry) audit.Event {
	return audit.Event{Action: action, TargetType: "package_registry", TargetID: r.ID, Outcome: audit.Success,
		Details: map[string]any{"name": r.Name, "version": r.Version, "ecosystem": r.Ecosystem, "url": r.URL, "auth": r.Auth,
			"secret_name": r.SecretName, "ca_bundle": r.CABundle, "trusted_host": r.TrustedHost, "public_upstream": r.Public, "enabled": r.Enabled}}
}

func registryRow(r packages.Registry) PackageRegistry {
	return PackageRegistry{Id: r.ID, Name: r.Name, Ecosystem: PackageEcosystem(r.Ecosystem), Url: r.URL, Host: r.Host,
		Auth: PackageRegistryAuth(r.Auth), SecretName: r.SecretName, CaBundle: r.CABundle, TrustedHost: r.TrustedHost, PublicUpstream: r.Public,
		Notes: r.Notes, Enabled: r.Enabled, Version: r.Version, UpdatedAt: r.UpdatedAt}
}

var packageRefusals = map[string]int{
	"not_found": http.StatusNotFound, "conflict": http.StatusConflict, "id_taken": http.StatusConflict,
	"name_taken": http.StatusConflict, "in_use": http.StatusConflict, "invalid": http.StatusUnprocessableEntity,
}

func packageRefusal(err error) (refused, bool) {
	var p *packages.Problem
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

func (r refused) VisitGetPackageRegistryResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreatePackageRegistryResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangePackageRegistryResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeletePackageRegistryResponse(w http.ResponseWriter) error { return r.write(w) }

// TestPackageRegistry asks the registry's index for a known address (§9.1).
func (s *Server) TestPackageRegistry(ctx context.Context, request TestPackageRegistryRequestObject) (TestPackageRegistryResponseObject, error) {
	r, err := s.registries.Get(ctx, request.Registry)
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	var bundle string
	if r.CABundle != "" {
		b, err := s.caBundles.Get(ctx, r.CABundle)
		if err != nil {
			return nil, err
		}
		bundle = b.PEM
	}
	got := packages.Probe(ctx, r, bundle)
	// An answer to this server is no success if the egress proxy would refuse igloos.
	if s.unreachable != nil {
		if why := s.unreachable(ctx, r.Host); why != "" {
			got.Reachable, got.Error = false, why
		}
	}
	outcome := audit.Success
	if !got.Reachable {
		outcome = audit.Failure
	}
	s.record(ctx, audit.Event{Action: "package_registry.test", TargetType: "package_registry", TargetID: r.ID, Outcome: outcome,
		Details: map[string]any{"url": got.URL, "status": got.Status, "error": got.Error}})
	out := RegistryTest{Url: got.URL, Reachable: got.Reachable, Status: got.Status, LatencyMs: int(got.Latency.Milliseconds()), Error: got.Error}
	if t := got.TLS; t != nil {
		out.Tls = &RegistryTLS{Version: t.Version, Cipher: t.Cipher, Subject: t.Subject, Issuer: t.Issuer, NotAfter: t.NotAfter, Verified: t.Verified, Problem: t.Problem}
	}
	return TestPackageRegistry200JSONResponse(out), nil
}

func (r refused) VisitTestPackageRegistryResponse(w http.ResponseWriter) error { return r.write(w) }
