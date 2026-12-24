package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/scim"
)

func (r refused) VisitCreateScimTokenResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitRevokeScimTokenResponse(w http.ResponseWriter) error { return r.write(w) }

func scimRefusal(err error) (refused, bool) {
	p, ok := errors.AsType[*scim.Problem](err)
	if !ok {
		return refused{}, false
	}
	r := refusals[p.Code]
	r.body.Message = p.Message
	return r, true
}

func scimToken(t scim.Token) (ScimToken, error) {
	out := ScimToken{Label: t.Label, Addresses: t.Addresses, CreatedAt: t.CreatedAt, CreatedBy: t.CreatedBy, ExpiresAt: t.ExpiresAt, LastUsedAt: t.LastUsedAt}
	return out, out.Id.UnmarshalText([]byte(t.ID))
}

// GetScimDirectory shows how the directory of the identity provider does
// (extension spec §36.8).
func (s *Server) GetScimDirectory(ctx context.Context, _ GetScimDirectoryRequestObject) (GetScimDirectoryResponseObject, error) {
	on, err := s.scim.Enabled()
	if err != nil {
		return nil, err
	}
	health, err := s.scim.Health(ctx)
	if err != nil {
		return nil, err
	}
	tokens, err := s.scim.Tokens(ctx)
	if err != nil {
		return nil, err
	}
	out := ScimDirectory{Address: s.baseURL + scim.Prefix, On: on, Issuer: s.scim.Issuer(), LastRequestAt: health.LastRequest, Silent: health.Silent,
		People: health.People, Inactive: health.Inactive, Bound: health.Bound, WithoutRecord: health.WithoutRecord, Groups: health.Groups, Tokens: make([]ScimToken, len(tokens)), TokensMax: scim.TokensMax,
		Errors: make([]ScimTrouble, len(health.Errors))}
	for i, t := range tokens {
		if out.Tokens[i], err = scimToken(t); err != nil {
			return nil, err
		}
	}
	for i, e := range health.Errors {
		out.Errors[i] = ScimTrouble{What: e.What, Times: e.Times, LastAt: e.LastAt}
	}
	return GetScimDirectory200JSONResponse(out), nil
}

// SearchScimGroups finds groups of the directory for a link or a role.
func (s *Server) SearchScimGroups(ctx context.Context, request SearchScimGroupsRequestObject) (SearchScimGroupsResponseObject, error) {
	const most = 50 // the limit in api/openapi.yaml
	groups, used, err := s.scim.Groups(ctx, deref(request.Params.Q), most)
	if err != nil {
		return nil, err
	}
	out := make([]DirectoryGroup, len(groups))
	for i, g := range groups {
		out[i] = DirectoryGroup{Id: g.ID, Name: g.Name, Members: g.Members}
	}
	return SearchScimGroups200JSONResponse{Groups: out, Used: used}, nil
}

// CreateScimToken lets the identity provider in with a token that the admin's
// browser made (extension spec §36.2).
func (s *Server) CreateScimToken(ctx context.Context, request CreateScimTokenRequestObject) (CreateScimTokenResponseObject, error) {
	me, _ := currentSession(ctx)
	t, err := s.scim.AddToken(ctx, me.UserID, scim.NewToken{Label: request.Body.Label, SHA256: request.Body.Sha256, Days: request.Body.Days, Addresses: request.Body.Addresses})
	if r, ok := scimRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	t.CreatedBy = me.DisplayName
	s.record(ctx, audit.Event{Action: "scim.token.create", TargetType: "scim_token", TargetID: t.ID, Outcome: audit.Success,
		Details: map[string]any{"label": t.Label, "addresses": t.Addresses, "expires_at": t.ExpiresAt}})
	out, err := scimToken(t)
	return CreateScimToken201JSONResponse(out), err
}

// RevokeScimToken ends a token at once.
func (s *Server) RevokeScimToken(ctx context.Context, request RevokeScimTokenRequestObject) (RevokeScimTokenResponseObject, error) {
	label, err := s.scim.RevokeToken(ctx, request.Token.String())
	if r, ok := scimRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "scim.token.revoke", TargetType: "scim_token", TargetID: request.Token.String(), Outcome: audit.Success,
		Details: map[string]any{"label": label}})
	return RevokeScimToken204Response{}, nil
}
