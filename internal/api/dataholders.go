package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// dataSourceFor returns the source by slug, with whether the person is one
// of its owners and holds permission across the firm (spec §8.1).
func (s *Server) dataSourceFor(ctx context.Context, slug, permission string) (src datasources.Source, owner, admin bool, err error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return src, false, false, err
	}
	src, err = s.dataSources.Get(ctx, slug)
	if err != nil {
		return src, false, false, err
	}
	return src, slices.Contains(src.Owners, session.UserID), held.Authorize(roles.Permission(permission), roles.Resource{}).Allowed, nil
}

var noSuchSource = dataRefused(http.StatusNotFound, "not_found", "There is no such data source.", "")

// GetDataSourceAccess lists who may use a source now, and how.
func (s *Server) GetDataSourceAccess(ctx context.Context, request GetDataSourceAccessRequestObject) (GetDataSourceAccessResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetDataSourceAccess401JSONResponse{unauthenticated}, nil
	}
	src, owner, admin, err := s.dataSourceFor(ctx, request.Source, "catalog.data.manage")
	if isNotFound(err) {
		return noSuchSource, nil
	}
	if err != nil {
		return nil, err
	}
	if !owner && !admin {
		_, held, err := s.actor(ctx)
		if err != nil {
			return nil, err
		}
		steward, err := s.dataAccess.Steward(ctx, src, session.UserID)
		if err != nil {
			return nil, err
		}
		if !steward && !held.Authorize("policies.read", roles.Resource{}).Allowed {
			return noSuchSource, nil
		}
	}
	people, err := s.dataHolders(ctx, []datasources.Source{src})
	if err != nil {
		return nil, err
	}
	return GetDataSourceAccess200JSONResponse{People: people[src.Slug]}, nil
}

// holderDays is how far back Who has access and the report add up bytes.
const holderDays = 30

// dataHolders lists, per source slug, who may use each source now and how:
// a rule needing no approval or a usable grant, with the person's igloos it
// is attached to, the last credential issued and the bytes of the last
// holderDays, sorted by name.
// shortcut: works out every active person's rules on each call, from the
// entitlement cache; fine to a few thousand people. Index the rules by
// source if owners' pages or the report grow slow.
func (s *Server) dataHolders(ctx context.Context, srcs []datasources.Source) (map[string][]DataAccessHolder, error) {
	grants := map[string][]datasources.Grant{}
	for _, src := range srcs {
		g, err := s.dataAccess.Holders(ctx, src)
		if err != nil {
			return nil, err
		}
		grants[src.Slug] = g
	}
	people, err := s.dataAccess.Active(ctx)
	if err != nil {
		return nil, err
	}
	facts, err := s.dataAccess.Facts(ctx, srcs, time.Now().AddDate(0, 0, -holderDays))
	if err != nil {
		return nil, err
	}
	g := datasources.GuardrailsFrom(s.settings.Decode)
	out := map[string][]DataAccessHolder{}
	var ids []string
	for _, person := range people {
		all, err := s.dataOptionsOf(ctx, person, srcs, g)
		if err != nil {
			return nil, err
		}
		barred, err := s.dataAccess.Barred(ctx, person, srcs...)
		if err != nil {
			return nil, err
		}
		for _, src := range srcs {
			if barred[src.Slug] {
				continue
			}
			opts := all[src.Slug]
			var mine []DataAccessHolder
			for _, o := range opts {
				if o.RequiresApproval == "none" {
					origin := DataRuleOrigin{Policy: o.From.Policy, Version: o.From.Version, PolicyId: optional(o.From.PolicyID), Group: optional(o.From.Group)}
					mine = append(mine, DataAccessHolder{Person: PersonRef{Id: uuidOf(person)}, Via: "rule", Mode: DataAccessHolderMode(o.Mode),
						AuthMode: DataAuthMode(o.AuthMode), Rule: &origin, ApprovedBy: []PersonRef{}})
					break
				}
			}
			for _, gr := range grants[src.Slug] {
				if gr.UserID != person || !datasources.Usable(gr, src, opts) {
					continue
				}
				gid := uuidOf(gr.ID)
				h := DataAccessHolder{Person: PersonRef{Id: uuidOf(person)}, Via: "request", Mode: DataAccessHolderMode(gr.Mode), AuthMode: DataAuthMode(gr.AuthMode),
					GrantId: &gid, ExpiresAt: &gr.ExpiresAt, ApprovedBy: []PersonRef{}}
				if gr.Rule == nil {
					h.Via = "owner_grant"
				} else {
					h.Rule = &DataRuleOrigin{Policy: gr.Rule.Policy, Version: gr.Rule.Version, PolicyId: optional(gr.Rule.PolicyID), Group: optional(gr.Rule.Group)}
				}
				for _, a := range gr.ApprovedBy {
					h.ApprovedBy = append(h.ApprovedBy, PersonRef{Id: uuidOf(a)})
					ids = append(ids, a)
				}
				mine = append(mine, h)
			}
			f := facts[src.ID][person]
			for i := range mine {
				mine[i].Igloos = []openapi_types.UUID{}
				for _, ig := range f.Igloos {
					mine[i].Igloos = append(mine[i].Igloos, uuidOf(ig))
				}
				mine[i].LastCredentialAt = f.LastIssued
				bytes := f.Bytes
				mine[i].Bytes30d = &bytes
			}
			if len(mine) > 0 {
				ids = append(ids, person)
			}
			out[src.Slug] = append(out[src.Slug], mine...)
		}
	}
	names, err := s.dataAccess.Names(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, src := range srcs {
		list := out[src.Slug]
		for i := range list {
			list[i].Person.Name = names[list[i].Person.Id.String()]
			for j := range list[i].ApprovedBy {
				list[i].ApprovedBy[j].Name = names[list[i].ApprovedBy[j].Id.String()]
			}
		}
		slices.SortStableFunc(list, func(a, b DataAccessHolder) int { return strings.Compare(a.Person.Name, b.Person.Name) })
		if list == nil {
			list = []DataAccessHolder{}
		}
		out[src.Slug] = list
	}
	return out, nil
}

// dataOptionsOf works out person's ways to use each of srcs now, by slug.
func (s *Server) dataOptionsOf(ctx context.Context, person string, srcs []datasources.Source, g datasources.Guardrails) (map[string][]datasources.Option, error) {
	fields, err := s.entitlements.For(ctx, person)
	if err != nil {
		return nil, err
	}
	rules, err := datasources.RulesOf(fields["data.data_access"])
	if err != nil {
		return nil, err
	}
	limits, err := datasources.LimitsOf(fields["data.data_access_restrict"])
	if err != nil {
		return nil, err
	}
	return datasources.Options(srcs, rules, limits, g), nil
}

// GrantDataAccess is an owner's direct grant.
func (s *Server) GrantDataAccess(ctx context.Context, request GrantDataAccessRequestObject) (GrantDataAccessResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GrantDataAccess401JSONResponse{unauthenticated}, nil
	}
	if time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	src, err := s.dataSources.Get(ctx, request.Source)
	if isNotFound(err) {
		return noSuchSource, nil
	}
	if err != nil {
		return nil, err
	}
	b := request.Body
	d := datasources.OwnerGrantDraft{UserID: b.UserId.String(), Mode: string(b.Mode), Days: b.Days, Reason: b.Reason}
	if b.AuthMode != nil {
		d.AuthMode = string(*b.AuthMode)
	}
	if b.Subpaths != nil {
		d.Subpaths = *b.Subpaths
	}
	g, err := s.dataAccess.Grant(ctx, session.UserID, src, d, datasources.GuardrailsFrom(s.settings.Decode))
	if ref, ok := dataRequestRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "data_grant.create", TargetType: "data_access_grant", TargetID: g.ID, Outcome: audit.Success,
		Details: map[string]any{"source": src.Slug, "user_id": g.UserID, "mode": g.Mode, "auth_mode": g.AuthMode, "subpaths": g.Subpaths, "expires_at": g.ExpiresAt, "reason": d.Reason}})
	s.tell(ctx, []string{g.UserID}, notify.Notice{Kind: notify.DataGrantChanged, Link: "/profile",
		Title: session.DisplayName + " gave you access to " + src.Name,
		Body:  fmt.Sprintf("%s access until %s.", modeWords[g.Mode], g.ExpiresAt.Format(time.DateOnly))})
	return GrantDataAccess201JSONResponse{Id: uuidOf(g.ID), Source: g.Source, Mode: DataGrantMode(g.Mode), AuthMode: DataAuthMode(g.AuthMode),
		Subpaths: nonNil(g.Subpaths), ApprovedAt: g.ApprovedAt, ExpiresAt: g.ExpiresAt}, nil
}

// RevokeDataGrant ends a grant in force.
func (s *Server) RevokeDataGrant(ctx context.Context, request RevokeDataGrantRequestObject) (RevokeDataGrantResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return RevokeDataGrant401JSONResponse{unauthenticated}, nil
	}
	src, owner, admin, err := s.dataSourceFor(ctx, request.Source, "catalog.data.manage")
	if isNotFound(err) {
		return noSuchSource, nil
	}
	if err != nil {
		return nil, err
	}
	if !owner && !admin {
		return dataRefused(http.StatusForbidden, "forbidden", "Only the source's owners and data catalogue admins revoke access.", ""), nil
	}
	if time.Since(session.AuthenticatedAt) > s.stepUpWindow() {
		return stepUpRequired, nil
	}
	g, err := s.dataAccess.Revoke(ctx, src, request.Id.String(), session.UserID)
	if ref, ok := dataRequestRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "data_grant.revoke", TargetType: "data_access_grant", TargetID: g.ID, Outcome: audit.Success,
		Details: map[string]any{"source": src.Slug, "user_id": g.UserID, "mode": g.Mode}})
	s.tell(ctx, []string{g.UserID}, notify.Notice{Kind: notify.DataGrantChanged, Link: "/profile", Severity: "warning",
		Title: session.DisplayName + " took away your access to " + src.Name, Body: modeWords[g.Mode] + " access ended."})
	return RevokeDataGrant204Response{}, nil
}

func isNotFound(err error) bool {
	var p *datasources.Problem
	return errors.As(err, &p) && p.Code == "not_found"
}

func (r refused) VisitGetDataSourceAccessResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGrantDataAccessResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitRevokeDataGrantResponse(w http.ResponseWriter) error     { return r.write(w) }
