package api

import (
	"context"
	"errors"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListAdminSites is Admin → Hosting (spec §24.8).
func (s *Server) ListAdminSites(ctx context.Context, request ListAdminSitesRequestObject) (ListAdminSitesResponseObject, error) {
	if s.hosting == nil {
		return ListAdminSites200JSONResponse{Sites: []AdminSite{}}, nil
	}
	filter := ""
	if request.Params.Filter != nil {
		filter = *request.Params.Filter
	}
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	var reach hosting.Reach
	var scopes []roles.Scope
	reach.Everywhere, reach.CostCentres, scopes = held.Reach("hosting.read_all")
	if reach.Groups, err = s.roles.GroupsIn(ctx, scopes); err != nil {
		return nil, err
	}
	all, err := s.hosting.All(ctx, filter, reach)
	if err != nil {
		return nil, err
	}
	barred, err := s.barredThings(ctx, session)
	if err != nil {
		return nil, err
	}
	out := ListAdminSites200JSONResponse{Sites: []AdminSite{}}
	for _, a := range all {
		if barred(a.OwnerID.String(), barriers.Site, a.ID.String()) { // admin inspection needs a crossing (spec §5.9)
			continue
		}
		out.Sites = append(out.Sites, s.adminSite(ctx, a))
	}
	return out, nil
}

func (s *Server) adminSite(ctx context.Context, a hosting.AdminSite) AdminSite {
	v := s.siteOut(ctx, a.Site)
	return AdminSite{Id: v.Id, IglooId: v.IglooId, OwnerId: v.OwnerId, Name: v.Name, Address: v.Address, Type: v.Type, Port: v.Port, Folder: v.Folder,
		Process: v.Process, Exposure: v.Exposure, EffectiveExposure: v.EffectiveExposure, Audience: v.Audience, ExpiresAt: v.ExpiresAt,
		KeepAwake: v.KeepAwake, WakeOnRequest: v.WakeOnRequest, HealthPath: v.HealthPath, PassIdentity: v.PassIdentity, AllowEmbed: v.AllowEmbed,
		CspSources: v.CspSources, State: v.State, StateReason: v.StateReason, LiveVersion: v.LiveVersion, CreatedAt: v.CreatedAt, Summary: v.Summary,
		OwnerName: a.OwnerName, IglooName: a.IglooName, ProjectName: a.ProjectName, IncludeCollaborators: v.IncludeCollaborators, IndexFile: v.IndexFile, SpaFallback: v.SpaFallback, Viewers7d: a.Viewers7d, ExposureWhy: a.ExposureWhy}
}

// adminSiteAfter answers an admin's change with the site as it is now.
func (s *Server) adminSiteAfter(ctx context.Context, id string, err error) (AdminSite, *Error, error) {
	if errors.Is(err, hosting.ErrNotFound) {
		return AdminSite{}, &noSite, nil
	}
	if body, refused := siteRefusal(err); refused {
		return AdminSite{}, &body, nil
	}
	if err != nil {
		return AdminSite{}, nil, err
	}
	a, err := s.hosting.AdminView(ctx, id)
	if errors.Is(err, hosting.ErrNotFound) {
		return AdminSite{}, &noSite, nil
	}
	return s.adminSite(ctx, a), nil, err
}

func reasonOf(r string) (string, bool) {
	r = strings.TrimSpace(r)
	return r, r != ""
}

// NarrowSite lowers a site's exposure or brings its end forward.
func (s *Server) NarrowSite(ctx context.Context, request NarrowSiteRequestObject) (NarrowSiteResponseObject, error) {
	if s.hosting == nil {
		return NarrowSite404JSONResponse(noSite), nil
	}
	reason, ok := reasonOf(request.Body.Reason)
	if !ok {
		return NarrowSite400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: "Give a reason: the owner is told."}}, nil
	}
	session, _ := currentSession(ctx)
	id := request.Site.String()
	err := s.hosting.Narrow(ctx, s.auditActor(ctx, session), id, deref(request.Body.Exposure), request.Body.ExpiresAt, reason)
	a, refused, err := s.adminSiteAfter(ctx, id, err)
	switch {
	case err != nil:
		return nil, err
	case refused != nil && refused.Error == "not_found":
		return NarrowSite404JSONResponse(*refused), nil
	case refused != nil:
		return NarrowSite409JSONResponse(*refused), nil
	}
	return NarrowSite200JSONResponse(a), nil
}

// AdminRevokeSite ends any site.
func (s *Server) AdminRevokeSite(ctx context.Context, request AdminRevokeSiteRequestObject) (AdminRevokeSiteResponseObject, error) {
	if s.hosting == nil {
		return AdminRevokeSite404JSONResponse(noSite), nil
	}
	reason, ok := reasonOf(request.Body.Reason)
	if !ok {
		return AdminRevokeSite400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: "Give a reason: the owner is told."}}, nil
	}
	session, _ := currentSession(ctx)
	err := s.hosting.AdminRevoke(ctx, s.auditActor(ctx, session), request.Site.String(), reason)
	if errors.Is(err, hosting.ErrNotFound) {
		return AdminRevokeSite404JSONResponse(noSite), nil
	}
	if err != nil {
		return nil, err
	}
	return AdminRevokeSite204Response{}, nil
}

// SuspendSite holds a site offline.
func (s *Server) SuspendSite(ctx context.Context, request SuspendSiteRequestObject) (SuspendSiteResponseObject, error) {
	if s.hosting == nil {
		return SuspendSite404JSONResponse(noSite), nil
	}
	reason, ok := reasonOf(request.Body.Reason)
	if !ok {
		return SuspendSite400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: "Give a reason: the owner is told."}}, nil
	}
	session, _ := currentSession(ctx)
	id := request.Site.String()
	a, refused, err := s.adminSiteAfter(ctx, id, s.hosting.Suspend(ctx, s.auditActor(ctx, session), id, reason, true))
	switch {
	case err != nil:
		return nil, err
	case refused != nil:
		return SuspendSite404JSONResponse(*refused), nil
	}
	return SuspendSite200JSONResponse(a), nil
}

// UnsuspendSite lifts an admin's suspension.
func (s *Server) UnsuspendSite(ctx context.Context, request UnsuspendSiteRequestObject) (UnsuspendSiteResponseObject, error) {
	if s.hosting == nil {
		return UnsuspendSite404JSONResponse(noSite), nil
	}
	session, _ := currentSession(ctx)
	id := request.Site.String()
	a, refused, err := s.adminSiteAfter(ctx, id, s.hosting.Suspend(ctx, s.auditActor(ctx, session), id, "", false))
	switch {
	case err != nil:
		return nil, err
	case refused != nil && refused.Error == "not_found":
		return UnsuspendSite404JSONResponse(*refused), nil
	case refused != nil:
		return UnsuspendSite409JSONResponse(*refused), nil
	}
	return UnsuspendSite200JSONResponse(a), nil
}

// ListSiteNames lists the names not free to take.
func (s *Server) ListSiteNames(ctx context.Context, _ ListSiteNamesRequestObject) (ListSiteNamesResponseObject, error) {
	out := ListSiteNames200JSONResponse{Names: []HeldSiteName{}, Builtin: hosting.Builtin()}
	if s.hosting == nil {
		return out, nil
	}
	names, err := s.hosting.Names(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		out.Names = append(out.Names, heldName(n.Name, n.Kind, n.Reason, n.OwnerGroup.Bytes, n.OwnerGroup.Valid, n.GroupName.String, n.CreatedAt.Time, n.Until.Time, n.Until.Valid))
	}
	return out, nil
}

// ReserveSiteName keeps a name for everyone or one team.
func (s *Server) ReserveSiteName(ctx context.Context, request ReserveSiteNameRequestObject) (ReserveSiteNameResponseObject, error) {
	if s.hosting == nil {
		return nil, errNoHosts
	}
	session, _ := currentSession(ctx)
	group := ""
	if request.Body.Group != nil {
		group = request.Body.Group.String()
	}
	n, err := s.hosting.Reserve(ctx, s.auditActor(ctx, session), request.Body.Name, group, strings.TrimSpace(deref(request.Body.Reason)))
	if body, refused := siteRefusal(err); refused {
		if body.Error == "invalid" {
			return ReserveSiteName400JSONResponse{ErrorJSONResponse(body)}, nil
		}
		return ReserveSiteName409JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	return ReserveSiteName201JSONResponse(heldName(n.Name, n.Kind, n.Reason, n.OwnerGroup.Bytes, n.OwnerGroup.Valid, n.GroupName.String, n.CreatedAt.Time, n.Until.Time, n.Until.Valid)), nil
}

// ReleaseSiteName frees a held name.
func (s *Server) ReleaseSiteName(ctx context.Context, request ReleaseSiteNameRequestObject) (ReleaseSiteNameResponseObject, error) {
	if s.hosting == nil {
		return nil, errNoHosts
	}
	session, _ := currentSession(ctx)
	err := s.hosting.Release(ctx, s.auditActor(ctx, session), request.Name)
	if errors.Is(err, hosting.ErrNotFound) {
		return ReleaseSiteName404JSONResponse{Error: "not_found", Message: "That name is not held."}, nil
	}
	if err != nil {
		return nil, err
	}
	return ReleaseSiteName204Response{}, nil
}

func heldName(name, kind, reason string, group [16]byte, grouped bool, groupName string, created, until time.Time, ends bool) HeldSiteName {
	out := HeldSiteName{Name: name, Kind: kind, Reason: reason, CreatedAt: created}
	if grouped {
		g := openapi_types.UUID(group)
		out.Group, out.GroupName = &g, &groupName
	}
	if ends {
		out.Until = &until
	}
	return out
}
