package api

import (
	"context"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/packages"
)

// ListCABundles lists the CA bundle catalogue (spec §9.1).
func (s *Server) ListCABundles(ctx context.Context, _ ListCABundlesRequestObject) (ListCABundlesResponseObject, error) {
	all, err := s.caBundles.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CABundle, len(all))
	for i, b := range all {
		out[i] = bundleRow(b)
	}
	return ListCABundles200JSONResponse{Bundles: out}, nil
}

// GetCABundle returns one bundle.
func (s *Server) GetCABundle(ctx context.Context, request GetCABundleRequestObject) (GetCABundleResponseObject, error) {
	b, err := s.caBundles.Get(ctx, request.Bundle)
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetCABundle200JSONResponse(bundleRow(b)), nil
}

// CreateCABundle adds a bundle.
func (s *Server) CreateCABundle(ctx context.Context, request CreateCABundleRequestObject) (CreateCABundleResponseObject, error) {
	b, err := s.caBundles.Create(ctx, request.Body.Id, bundleDraft(request.Body.Name, request.Body.Pem, request.Body.Notes))
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, bundleEvent("ca_bundle.create", b))
	return CreateCABundle201JSONResponse(bundleRow(b)), nil
}

// ChangeCABundle replaces a bundle.
func (s *Server) ChangeCABundle(ctx context.Context, request ChangeCABundleRequestObject) (ChangeCABundleResponseObject, error) {
	b, err := s.caBundles.Change(ctx, request.Bundle, request.Body.Version, bundleDraft(request.Body.Name, request.Body.Pem, request.Body.Notes))
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, bundleEvent("ca_bundle.change", b))
	return ChangeCABundle200JSONResponse(bundleRow(b)), nil
}

// DeleteCABundle removes a bundle.
func (s *Server) DeleteCABundle(ctx context.Context, request DeleteCABundleRequestObject) (DeleteCABundleResponseObject, error) {
	err := s.caBundles.Delete(ctx, request.Bundle)
	if ref, ok := packageRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "ca_bundle.delete", TargetType: "ca_bundle", TargetID: request.Bundle, Outcome: audit.Success})
	return DeleteCABundle204Response{}, nil
}

func bundleDraft(name, pem string, notes *string) packages.CABundleDraft {
	d := packages.CABundleDraft{Name: name, PEM: pem}
	if notes != nil {
		d.Notes = *notes
	}
	return d
}

// bundleEvent records which certificates a bundle now trusts, by fingerprint.
func bundleEvent(action string, b packages.CABundle) audit.Event {
	prints := make([]string, len(b.Certificates))
	for i, c := range b.Certificates {
		prints[i] = c.Fingerprint
	}
	return audit.Event{Action: action, TargetType: "ca_bundle", TargetID: b.ID, Outcome: audit.Success,
		Details: map[string]any{"name": b.Name, "version": b.Version, "fingerprints": prints}}
}

func bundleRow(b packages.CABundle) CABundle {
	certs := make([]CACertificate, len(b.Certificates))
	for i, c := range b.Certificates {
		certs[i] = CACertificate{Subject: c.Subject, Issuer: c.Issuer, NotBefore: c.NotBefore, NotAfter: c.NotAfter, Fingerprint: c.Fingerprint, Ca: c.CA}
	}
	return CABundle{Id: b.ID, Name: b.Name, Pem: b.PEM, Certificates: certs, Notes: b.Notes, Version: b.Version, UpdatedAt: b.UpdatedAt}
}

func (r refused) VisitGetCABundleResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateCABundleResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeCABundleResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeleteCABundleResponse(w http.ResponseWriter) error { return r.write(w) }
