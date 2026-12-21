package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
)

var noCredential = refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "You have no credentials stored for this source."}}

// credentialSources are the sources the person can see that take personal
// credentials (spec §8.2), by slug.
func (s *Server) credentialSources(ctx context.Context, user string) (map[string]datasources.Source, error) {
	out := map[string]datasources.Source{}
	if s.dataCheck == nil || s.dataCreds == nil {
		return out, nil
	}
	v, err := s.dataViewOf(ctx, user)
	if err != nil {
		return nil, err
	}
	for _, src := range v.Sources {
		_, granted := v.Grants[src.Slug]
		if src.Enabled && !v.Barred[src.Slug] && slices.Contains(src.AuthModes, "user_password") && (len(v.Options[src.Slug]) > 0 || granted || src.Discoverable) {
			out[src.Slug] = src
		}
	}
	return out, nil
}

func credentialRow(c datasources.Credential) DataCredential {
	return DataCredential{Source: c.Source, Username: c.Username, Remember: c.Remember, UpdatedAt: c.Updated}
}

// ListMyDataCredentials lists the sources that take personal credentials,
// with the person's own (spec §8.2, Profile → Data credentials).
func (s *Server) ListMyDataCredentials(ctx context.Context, _ ListMyDataCredentialsRequestObject) (ListMyDataCredentialsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyDataCredentials401JSONResponse{unauthenticated}, nil
	}
	sources, err := s.credentialSources(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := ListMyDataCredentials200JSONResponse{Sources: []DataCredentialSource{}}
	if len(sources) == 0 {
		return out, nil
	}
	creds, err := s.dataCreds.List(ctx, session.UserID, s.dataSources)
	if err != nil {
		return nil, err
	}
	for _, src := range sources {
		row := DataCredentialSource{Slug: src.Slug, Name: src.Name, Type: DataSourceType(src.Type), Environment: src.Environment, Classification: src.Classification}
		if i := slices.IndexFunc(creds, func(c datasources.Credential) bool { return c.Source == src.Slug }); i >= 0 {
			c := credentialRow(creds[i])
			row.Credential = &c
		}
		out.Sources = append(out.Sources, row)
	}
	slices.SortFunc(out.Sources, func(a, b DataCredentialSource) int { return strings.Compare(a.Slug, b.Slug) })
	return out, nil
}

// GetMyDataCredential returns the person's credential for one source.
func (s *Server) GetMyDataCredential(ctx context.Context, request GetMyDataCredentialRequestObject) (GetMyDataCredentialResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetMyDataCredential401JSONResponse{unauthenticated}, nil
	}
	sources, err := s.credentialSources(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	src, ok := sources[request.Source]
	if !ok {
		return noCredential, nil
	}
	c, err := s.dataCreds.Get(ctx, session.UserID, src)
	if r, ok := dataRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	return GetMyDataCredential200JSONResponse(credentialRow(c)), nil
}

// PutMyDataCredential stores the person's credential for a source, sealed,
// or for this session only.
func (s *Server) PutMyDataCredential(ctx context.Context, request PutMyDataCredentialRequestObject) (PutMyDataCredentialResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return PutMyDataCredential401JSONResponse(unauthenticated), nil
	}
	if s.dataCheck != nil && s.dataCreds != nil {
		// A source that exists but takes no personal credentials is refused as such.
		if src, err := s.dataSources.Get(ctx, request.Source); err == nil && src.Enabled && !slices.Contains(src.AuthModes, "user_password") {
			return refused{status: http.StatusForbidden, body: Error{Error: "not_allowed", Message: src.Name + " does not take personal credentials."}}, nil
		}
	}
	sources, err := s.credentialSources(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	src, ok := sources[request.Source]
	if !ok {
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such data source."}}, nil
	}
	b := request.Body
	password := ""
	if b.Password != nil {
		password = *b.Password
	}
	remember := b.Remember == nil || *b.Remember
	c, err := s.dataCreds.Put(ctx, session.UserID, session.Key, src, b.Username, password, remember)
	if r, ok := dataRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "data_credential.store", TargetType: "data_source", TargetID: src.ID, Outcome: audit.Success,
		Details: map[string]any{"source": src.Slug, "remember": remember}})
	return PutMyDataCredential200JSONResponse(credentialRow(c)), nil
}

// DeleteMyDataCredential deletes the person's credential for a source.
func (s *Server) DeleteMyDataCredential(ctx context.Context, request DeleteMyDataCredentialRequestObject) (DeleteMyDataCredentialResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return DeleteMyDataCredential401JSONResponse{unauthenticated}, nil
	}
	if s.dataCreds == nil {
		return noCredential, nil
	}
	// Deleting needs no visibility: access may have ended since it was stored.
	src, err := s.dataSources.Get(ctx, request.Source)
	if isNotFound(err) {
		return noCredential, nil
	}
	if err != nil {
		return nil, err
	}
	err = s.dataCreds.Delete(ctx, session.UserID, src)
	if r, ok := dataRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "data_credential.delete", TargetType: "data_source", TargetID: src.ID, Outcome: audit.Success,
		Details: map[string]any{"source": src.Slug}})
	return DeleteMyDataCredential204Response{}, nil
}

func (r refused) VisitGetMyDataCredentialResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitPutMyDataCredentialResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitDeleteMyDataCredentialResponse(w http.ResponseWriter) error { return r.write(w) }
