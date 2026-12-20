package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/secrets"
)

// ListCatalogSecrets lists the secrets catalogue (spec §12.10).
func (s *Server) ListCatalogSecrets(ctx context.Context, _ ListCatalogSecretsRequestObject) (ListCatalogSecretsResponseObject, error) {
	all, err := s.secretsCatalog.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]CatalogSecret, len(all))
	for i, c := range all {
		out[i] = catalogSecretRow(c)
	}
	return ListCatalogSecrets200JSONResponse{Secrets: out}, nil
}

// GetCatalogSecret returns one entry.
func (s *Server) GetCatalogSecret(ctx context.Context, request GetCatalogSecretRequestObject) (GetCatalogSecretResponseObject, error) {
	c, err := s.secretsCatalog.Get(ctx, request.Secret)
	if ref, ok := secretRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetCatalogSecret200JSONResponse(catalogSecretRow(c)), nil
}

// CreateCatalogSecret adds an entry.
func (s *Server) CreateCatalogSecret(ctx context.Context, request CreateCatalogSecretRequestObject) (CreateCatalogSecretResponseObject, error) {
	b := request.Body
	c, err := s.secretsCatalog.Create(ctx, b.Id, catalogDraft(b.Name, b.KeyvaultSecretName, b.EnvVar, b.Description, b.Owner, b.Classification))
	if ref, ok := secretRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, catalogSecretEvent("secret_catalog.create", c))
	return CreateCatalogSecret201JSONResponse(catalogSecretRow(c)), nil
}

// ChangeCatalogSecret replaces an entry.
func (s *Server) ChangeCatalogSecret(ctx context.Context, request ChangeCatalogSecretRequestObject) (ChangeCatalogSecretResponseObject, error) {
	b := request.Body
	c, err := s.secretsCatalog.Change(ctx, request.Secret, b.Version, catalogDraft(b.Name, b.KeyvaultSecretName, b.EnvVar, b.Description, b.Owner, b.Classification))
	if ref, ok := secretRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, catalogSecretEvent("secret_catalog.change", c))
	return ChangeCatalogSecret200JSONResponse(catalogSecretRow(c)), nil
}

// DeleteCatalogSecret removes an entry.
func (s *Server) DeleteCatalogSecret(ctx context.Context, request DeleteCatalogSecretRequestObject) (DeleteCatalogSecretResponseObject, error) {
	err := s.secretsCatalog.Delete(ctx, request.Secret)
	if ref, ok := secretRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "secret_catalog.delete", TargetType: "secret", TargetID: request.Secret, Outcome: audit.Success})
	return DeleteCatalogSecret204Response{}, nil
}

func catalogDraft(name, vault, env string, description, owner *string, class *SecretClassification) secrets.Draft {
	d := secrets.Draft{Name: name, VaultName: vault, EnvVar: env}
	if description != nil {
		d.Description = *description
	}
	if owner != nil {
		d.Owner = *owner
	}
	if class != nil {
		d.Classification = string(*class)
	}
	return d
}

// catalogSecretEvent records names only: there is no value to leak, and the
// vault name says where one lives.
func catalogSecretEvent(action string, c secrets.Secret) audit.Event {
	return audit.Event{Action: action, TargetType: "secret", TargetID: c.ID, Outcome: audit.Success,
		Details: map[string]any{"name": c.Name, "keyvault_secret_name": c.VaultName, "env_var": c.EnvVar, "classification": c.Classification, "owner": c.Owner, "version": c.Version}}
}

func catalogSecretRow(c secrets.Secret) CatalogSecret {
	return CatalogSecret{Id: c.ID, Name: c.Name, Description: c.Description, KeyvaultSecretName: c.VaultName, EnvVar: c.EnvVar,
		Owner: c.Owner, OwnerName: c.OwnerName, Classification: SecretClassification(c.Classification), Version: c.Version, UpdatedAt: c.UpdatedAt}
}

var secretRefusals = map[string]int{"not_found": http.StatusNotFound, "invalid": http.StatusUnprocessableEntity,
	"id_taken": http.StatusConflict, "name_taken": http.StatusConflict, "env_var_taken": http.StatusConflict, "conflict": http.StatusConflict}

func secretRefusal(err error) (refused, bool) { return secretRefusalIn(err, secretRefusals) }

func secretRefusalIn(err error, statuses map[string]int) (refused, bool) {
	var p *secrets.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: statuses[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetCatalogSecretResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateCatalogSecretResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeCatalogSecretResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitDeleteCatalogSecretResponse(w http.ResponseWriter) error { return r.write(w) }
