package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/hosting"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

var (
	noSite     = Error{Error: "not_found", Message: "There is no such site."}
	errNoHosts = errors.New("api: hosting is not set up")
)

// ownSite returns the caller's own site, or false (spec §24.6: a site's
// page is its owner's).
func (s *Server) ownSite(ctx context.Context, id string) (hosting.Site, hosting.Limits, identity.Session, bool, error) {
	session, ok := currentSession(ctx)
	if !ok || s.hosting == nil {
		return hosting.Site{}, hosting.Limits{}, session, false, nil
	}
	site, l, err := s.hosting.Get(ctx, id)
	if errors.Is(err, hosting.ErrNotFound) || err == nil && site.OwnerID.String() != session.UserID {
		return hosting.Site{}, hosting.Limits{}, session, false, nil
	}
	return site, l, session, err == nil, err
}

// refusal turns a rule's refusal into the 409 body, or passes other errors on.
func siteRefusal(err error) (Error, bool) {
	var r *hosting.Refusal
	if errors.As(err, &r) {
		return Error{Error: r.Code, Message: r.Message}, true
	}
	return Error{}, false
}

// ListIglooSites lists the owner's igloo's sites (spec §24.6).
func (s *Server) ListIglooSites(ctx context.Context, request ListIglooSitesRequestObject) (ListIglooSitesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListIglooSites401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see || ig.OwnerID.String() != session.UserID || s.hosting == nil {
		return ListIglooSites404JSONResponse(noIgloo.body), nil
	}
	sites, l, err := s.hosting.Of(ctx, ig.ID)
	if err != nil {
		return nil, err
	}
	out := ListIglooSites200JSONResponse{Sites: []Site{}, Limits: limits(l)}
	if len(l.Locked) > 0 {
		locked, err := s.gateTutorials(ctx, ig.OwnerID.String(), l.Locked)
		if err != nil {
			return nil, err
		}
		for i := range locked {
			locked[i].Passed = false // the limits say these are still to pass
		}
		out.Limits.LockedTutorials = &locked
	}
	for _, site := range sites {
		out.Sites = append(out.Sites, s.siteOut(ctx, site))
	}
	return out, nil
}

// CreateIglooSite hosts a site from the owner's igloo.
func (s *Server) CreateIglooSite(ctx context.Context, request CreateIglooSiteRequestObject) (CreateIglooSiteResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return CreateIglooSite401JSONResponse(Error(unauthenticated)), nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see || ig.OwnerID.String() != session.UserID || s.hosting == nil {
		return CreateIglooSite404JSONResponse(noIgloo.body), nil
	}
	site, err := s.hosting.Create(ctx, s.auditActor(ctx, session), ig.ID, draft(*request.Body))
	if body, refused := siteRefusal(err); refused {
		return CreateIglooSite409JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	return CreateIglooSite201JSONResponse(s.siteOut(ctx, site)), nil
}

// CheckSiteName says whether the caller may use a name.
func (s *Server) CheckSiteName(ctx context.Context, request CheckSiteNameRequestObject) (CheckSiteNameResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return CheckSiteName401JSONResponse{unauthenticated}, nil
	}
	if s.hosting == nil {
		return nil, errNoHosts
	}
	site := ""
	if request.Params.Site != nil {
		site = request.Params.Site.String()
	}
	n, err := s.hosting.CheckName(ctx, session.UserID, site, request.Name)
	if err != nil {
		return nil, err
	}
	out := CheckSiteName200JSONResponse{Name: n.Name, Available: n.Available, Address: n.Address}
	if n.Problem != "" {
		out.Problem = &n.Problem
	}
	return out, nil
}

// GetSite is the owner's site page (spec §24.6).
func (s *Server) GetSite(ctx context.Context, request GetSiteRequestObject) (GetSiteResponseObject, error) {
	site, _, _, ok, err := s.ownSite(ctx, request.Site.String())
	if err != nil {
		return nil, err
	}
	if !ok {
		if _, signed := currentSession(ctx); !signed {
			return GetSite401JSONResponse{unauthenticated}, nil
		}
		return GetSite404JSONResponse(noSite), nil
	}
	d, err := s.hosting.Detail(ctx, site)
	if err != nil {
		return nil, err
	}
	out := GetSite200JSONResponse{Site: s.siteOut(ctx, site), Viewers: []struct {
		FirstSeen time.Time          `json:"first_seen"`
		LastSeen  time.Time          `json:"last_seen"`
		Name      string             `json:"name"`
		Requests  int64              `json:"requests"`
		UserId    openapi_types.UUID `json:"user_id"`
	}{}, Hours: []struct {
		Errors   int64     `json:"errors"`
		Hour     time.Time `json:"hour"`
		Requests int64     `json:"requests"`
	}{}, Requests: []SiteRequest{}, Versions: []SiteVersion{}}
	for _, v := range d.Viewers {
		out.Viewers = append(out.Viewers, struct {
			FirstSeen time.Time          `json:"first_seen"`
			LastSeen  time.Time          `json:"last_seen"`
			Name      string             `json:"name"`
			Requests  int64              `json:"requests"`
			UserId    openapi_types.UUID `json:"user_id"`
		}{v.FirstSeen.Time, v.LastSeen.Time, v.DisplayName, v.Requests, v.UserID.Bytes})
	}
	for _, h := range d.Hours {
		out.Hours = append(out.Hours, struct {
			Errors   int64     `json:"errors"`
			Hour     time.Time `json:"hour"`
			Requests int64     `json:"requests"`
		}{h.Errors, h.Hour, h.Requests})
	}
	for _, r := range d.Requests {
		out.Requests = append(out.Requests, SiteRequest{At: r.At, Method: r.Method, Path: r.Path, Status: r.Status, Ms: r.Ms, Viewer: r.Viewer})
	}
	for _, v := range d.Versions {
		sv := SiteVersion{Number: v.Number, Files: v.Files, Bytes: v.Bytes, CreatedAt: v.CreatedAt, CreatedBy: v.CreatedBy, Live: v.Live}
		if v.Diffed {
			sv.Added, sv.Changed, sv.Removed = &v.Added, &v.Changed, &v.Removed
		}
		out.Versions = append(out.Versions, sv)
	}
	if d.Level != "" {
		out.PublishLevel = new(SiteDetailPublishLevel(d.Level))
	}
	if w := d.Waiting; w != nil {
		out.Waiting = &struct {
			CreatedAt time.Time          `json:"created_at"`
			ExpiresAt time.Time          `json:"expires_at"`
			Files     int                `json:"files"`
			Id        openapi_types.UUID `json:"id"`
		}{w.CreatedAt.Time, w.ExpiresAt.Time, int(w.FileCount), w.ID.Bytes}
	}
	return out, nil
}

// UpdateSite changes the owner's site.
func (s *Server) UpdateSite(ctx context.Context, request UpdateSiteRequestObject) (UpdateSiteResponseObject, error) {
	site, _, session, ok, err := s.ownSite(ctx, request.Site.String())
	if err != nil {
		return nil, err
	}
	if !ok {
		if _, signed := currentSession(ctx); !signed {
			return UpdateSite401JSONResponse(Error(unauthenticated)), nil
		}
		return UpdateSite404JSONResponse(noSite), nil
	}
	updated, err := s.hosting.Update(ctx, s.auditActor(ctx, session), site.ID.String(), draft(*request.Body))
	if body, refused := siteRefusal(err); refused {
		return UpdateSite409JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	return UpdateSite200JSONResponse(s.siteOut(ctx, updated)), nil
}

// RevokeSite ends the owner's site.
func (s *Server) RevokeSite(ctx context.Context, request RevokeSiteRequestObject) (RevokeSiteResponseObject, error) {
	site, _, session, ok, err := s.ownSite(ctx, request.Site.String())
	if err != nil {
		return nil, err
	}
	if !ok {
		if _, signed := currentSession(ctx); !signed {
			return RevokeSite401JSONResponse{unauthenticated}, nil
		}
		return RevokeSite404JSONResponse(noSite), nil
	}
	if err := s.hosting.Revoke(ctx, s.auditActor(ctx, session), site.ID.String(), "Ended by its owner."); err != nil {
		return nil, err
	}
	return RevokeSite204Response{}, nil
}

// PauseSite takes the owner's site offline.
func (s *Server) PauseSite(ctx context.Context, request PauseSiteRequestObject) (PauseSiteResponseObject, error) {
	out, status, err := s.pause(ctx, request.Site.String(), true)
	switch status {
	case 401:
		return PauseSite401JSONResponse{unauthenticated}, err
	case 404:
		return PauseSite404JSONResponse(noSite), err
	case 409:
		return PauseSite409JSONResponse(out.(Error)), err
	}
	return PauseSite200JSONResponse(out.(Site)), err
}

// ResumeSite puts the owner's paused site back.
func (s *Server) ResumeSite(ctx context.Context, request ResumeSiteRequestObject) (ResumeSiteResponseObject, error) {
	out, status, err := s.pause(ctx, request.Site.String(), false)
	switch status {
	case 401:
		return ResumeSite401JSONResponse{unauthenticated}, err
	case 404:
		return ResumeSite404JSONResponse(noSite), err
	case 409:
		return ResumeSite409JSONResponse(out.(Error)), err
	}
	return ResumeSite200JSONResponse(out.(Site)), err
}

func (s *Server) pause(ctx context.Context, id string, paused bool) (any, int, error) {
	site, _, session, ok, err := s.ownSite(ctx, id)
	if err != nil {
		return nil, 500, err
	}
	if !ok {
		if _, signed := currentSession(ctx); !signed {
			return nil, 401, nil
		}
		return nil, 404, nil
	}
	updated, err := s.hosting.Pause(ctx, s.auditActor(ctx, session), site.ID.String(), paused)
	if body, refused := siteRefusal(err); refused {
		return body, 409, nil
	}
	if err != nil {
		return nil, 500, err
	}
	return s.siteOut(ctx, updated), 200, nil
}

// draft reads an owner's request.
func draft(in SiteDraft) hosting.Draft {
	d := hosting.Draft{Name: in.Name, Type: in.Type, ExpiresAt: in.ExpiresAt}
	if in.Port != nil {
		d.Port = *in.Port
	}
	if in.Folder != nil {
		d.Folder = *in.Folder
	}
	if in.Process != nil {
		d.Process = &hosting.Process{Argv: in.Process.Argv}
		if in.Process.Workdir != nil {
			d.Process.Workdir = *in.Process.Workdir
		}
		if in.Process.Env != nil {
			d.Process.Env = *in.Process.Env
		}
	}
	if in.Exposure != nil {
		d.Exposure = *in.Exposure
	}
	if in.Audience != nil {
		for _, u := range in.Audience.Users {
			d.Audience.Users = append(d.Audience.Users, u.String())
		}
		for _, g := range in.Audience.Groups {
			d.Audience.Groups = append(d.Audience.Groups, g.String())
		}
	}
	d.KeepAwake, d.WakeOnRequest = deref(in.KeepAwake), deref(in.WakeOnRequest)
	d.PassIdentity, d.AllowEmbed = deref(in.PassIdentity), deref(in.AllowEmbed)
	d.IncludeCollaborators = deref(in.IncludeCollaborators)
	d.IndexFile = deref(in.IndexFile)
	d.NoFallback = in.SpaFallback != nil && !*in.SpaFallback
	if in.HealthPath != nil {
		d.HealthPath = *in.HealthPath
	}
	if in.CspSources != nil {
		d.CSPSources = *in.CspSources
	}
	return d
}

// siteOut is a site as the API shows it, with its plain-language summary.
func (s *Server) siteOut(ctx context.Context, site hosting.Site) Site {
	out := Site{
		Id: site.ID.Bytes, IglooId: site.IglooID.Bytes, OwnerId: site.OwnerID.Bytes, Name: site.Name, Address: site.Address, Type: site.Type,
		Exposure: site.Exposure, EffectiveExposure: site.Effective, Audience: SiteAudience{Users: []openapi_types.UUID{}, Groups: []openapi_types.UUID{}},
		KeepAwake: site.KeepAwake, WakeOnRequest: site.WakeOnRequest, HealthPath: site.HealthPath, PassIdentity: site.PassIdentity,
		AllowEmbed: site.AllowEmbed, CspSources: site.CSP, IncludeCollaborators: &site.IncludeCollaborators, IndexFile: &site.IndexFile, SpaFallback: &site.SpaFallback, State: site.State, StateReason: site.StateReason, CreatedAt: site.CreatedAt.Time,
	}
	if site.Port.Valid {
		out.Port = new(int(site.Port.Int32))
	}
	if site.Folder.Valid {
		out.Folder = &site.Folder.String
	}
	if site.Process != nil {
		p := SiteProcess{Argv: site.Process.Argv}
		if site.Process.Workdir != "" {
			p.Workdir = &site.Process.Workdir
		}
		if len(site.Process.Env) > 0 {
			p.Env = &site.Process.Env
		}
		out.Process = &p
	}
	if site.ExpiresAt.Valid {
		out.ExpiresAt = &site.ExpiresAt.Time
	}
	if site.LiveVersion.Valid {
		out.LiveVersion = new(int(site.LiveVersion.Int32))
	}
	if len(site.Warnings) > 0 {
		warnings := make([]DownloadFinding, len(site.Warnings))
		for i, f := range site.Warnings {
			warnings[i] = DownloadFinding{File: f.File, Rule: f.Rule, Line: f.Line, Masked: f.Masked}
		}
		out.DlpWarnings = &warnings
	}
	var groupNames []string
	for _, u := range site.Audience.Users {
		var id pgtype.UUID
		if id.Scan(u) == nil {
			out.Audience.Users = append(out.Audience.Users, id.Bytes)
		}
	}
	for _, g := range site.Audience.Groups {
		var id pgtype.UUID
		if id.Scan(g) == nil {
			out.Audience.Groups = append(out.Audience.Groups, id.Bytes)
		}
		if s.groups != nil {
			if got, err := s.groups.Get(ctx, g); err == nil {
				groupNames = append(groupNames, got.Name)
			}
		}
	}
	out.Summary = hosting.Summary(site.Effective, groupNames, len(site.Audience.Users), site.ExpiresAt.Time)
	if s.home != nil {
		out.Summary = strings.Replace(out.Summary, ", on the firm network", "", 1)
	}
	if site.IncludeCollaborators && site.Effective == "private" {
		out.Summary = strings.Replace(out.Summary, "only you", "you and the project's collaborators", 1)
	}
	return out
}

func limits(l hosting.Limits) HostingLimits {
	out := HostingLimits{Enabled: l.Enabled, Types: orEmpty(l.Types), ManagedProcesses: l.ManagedProcesses, MaxExposure: l.MaxExposure,
		Audience: l.Audience, AudienceGroups: orEmpty(l.AudienceGroups), Ports: orEmpty(l.Ports), MaxSites: l.MaxSites, Sites: l.Sites,
		MaxDays: l.MaxDays, KeepAwake: l.KeepAwake, WakeOnRequest: l.WakeOnRequest, DefaultExposure: l.DefaultExposure,
		CspSources: orEmpty(l.CSPSources), Zone: l.Zone, InProject: l.InProject}
	if l.ExposureWhy != "" {
		out.ExposureWhy = &l.ExposureWhy
	}
	return out
}

func orEmpty(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// returnCookie brings someone back to a hosted site's sign-in after they
// sign in (spec §24.6, step 1). It holds only a /sites/open path.
const returnCookie = "__Host-iglu-return"

// OpenSite mints a site ticket for a signed-in viewer, or sends them to
// sign in first.
func (s *Server) OpenSite(ctx context.Context, request OpenSiteRequestObject) (OpenSiteResponseObject, error) {
	to := func(location string) (OpenSiteResponseObject, error) {
		return OpenSite303Response{Headers: OpenSite303ResponseHeaders{Location: &location}}, nil
	}
	next := deref(request.Params.Next)
	session, ok := currentSession(ctx)
	if !ok {
		back := "/sites/open?" + url.Values{"name": {request.Params.Name}, "next": {next}}.Encode()
		setCookie(ctx, returnCookie, back, loginTTL)
		return to("/sign-in")
	}
	if s.hosting == nil {
		return to("/sites/not-found")
	}
	x := ctx.Value(exchangeKey{}).(exchange)
	address, err := s.hosting.Open(ctx, s.auditActor(ctx, session), session.Key, x.r.UserAgent(), request.Params.Name, next, nil)
	if errors.Is(err, hosting.ErrNotFound) {
		return to("/sites/not-found")
	}
	if err != nil {
		return nil, err
	}
	return to(address)
}

// returnTo is where a finished sign-in goes: back to a site's sign-in when
// one sent the person, else the dashboard.
func returnTo(ctx context.Context) string {
	x := ctx.Value(exchangeKey{}).(exchange)
	c, err := x.cookie(returnCookie)
	if err != nil {
		return "/"
	}
	setCookie(ctx, returnCookie, "", -1)
	if strings.HasPrefix(c.Value, "/sites/open?") && !strings.ContainsAny(c.Value, "\\\r\n") {
		return c.Value
	}
	return "/"
}

// InspectSite opens any site for an admin with hosting.inspect.
func (s *Server) InspectSite(ctx context.Context, request InspectSiteRequestObject) (InspectSiteResponseObject, error) {
	if s.hosting == nil {
		return InspectSite404JSONResponse(noSite), nil
	}
	reason, ok := reasonOf(request.Body.Reason)
	if !ok {
		return InspectSite400JSONResponse{ErrorJSONResponse{Error: "invalid", Message: "Give a reason: it is audited, and the owner is told unless it is a security investigation."}}, nil
	}
	site, _, err := s.hosting.Get(ctx, request.Site.String())
	if errors.Is(err, hosting.ErrNotFound) {
		return InspectSite404JSONResponse(noSite), nil
	}
	if err != nil {
		return nil, err
	}
	session, _ := currentSession(ctx)
	x := ctx.Value(exchangeKey{}).(exchange)
	address, err := s.hosting.Open(ctx, s.auditActor(ctx, session), session.Key, x.r.UserAgent(), site.Name, "/",
		&hosting.Inspect{Reason: reason, Security: deref(request.Body.SecurityInvestigation)})
	if errors.Is(err, hosting.ErrNotFound) {
		return InspectSite404JSONResponse(noSite), nil
	}
	if err != nil {
		return nil, err
	}
	return InspectSite200JSONResponse{Url: address}, nil
}

// ListIglooPorts lists the servers running in the owner's igloo that a live
// port site could host (spec §24.2).
func (s *Server) ListIglooPorts(ctx context.Context, request ListIglooPortsRequestObject) (ListIglooPortsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListIglooPorts401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see || ig.OwnerID.String() != session.UserID || s.hosting == nil {
		return ListIglooPorts404JSONResponse(noIgloo.body), nil
	}
	got, err := s.igloos.ListeningPorts(ctx, ig)
	switch {
	case errors.Is(err, igloos.ErrNotRunning):
		return ListIglooPorts409JSONResponse{Error: "not_running", Message: "Start the igloo to see the servers running in it."}, nil
	case err != nil:
		slog.WarnContext(ctx, "an igloo's agent did not list its ports", "event", "igloo_ports.failed", "error", err.Error())
		return ListIglooPorts502JSONResponse{Error: "agent_unavailable", Message: "The igloo's agent did not answer. Try again in a moment."}, nil
	}
	out := ListIglooPorts200JSONResponse{Ports: []DetectedPort{}}
	for _, l := range got.Ports {
		if !hosting.Hostable(l.Port) {
			continue
		}
		local := l.Address == "127.0.0.1" || l.Address == "::1"
		if n := len(out.Ports); n > 0 && out.Ports[n-1].Port == l.Port {
			out.Ports[n-1].BoundToLocalhost = out.Ports[n-1].BoundToLocalhost && local
			continue
		}
		out.Ports = append(out.Ports, DetectedPort{Port: l.Port, Process: l.Process, BoundToLocalhost: local})
	}
	return out, nil
}

// PublishSite copies a snapshot site's folder into a new live version.
func (s *Server) PublishSite(ctx context.Context, request PublishSiteRequestObject) (PublishSiteResponseObject, error) {
	site, _, session, ok, err := s.ownSite(ctx, request.Site.String())
	switch {
	case err != nil:
		return nil, err
	case !ok && session.UserID == "":
		return PublishSite401JSONResponse{unauthenticated}, nil
	case !ok:
		return PublishSite404JSONResponse(noSite), nil
	}
	ig, err := s.igloos.Get(ctx, site.IglooID.String())
	if err != nil {
		return nil, err
	}
	unreachable := false
	fetch := func(ctx context.Context, folder string, maxBytes int64, maxFiles int) (io.ReadCloser, error) {
		stream, err := s.igloos.SnapshotFolder(ctx, ig, agentapi.SnapshotRequest{Folder: folder, MaxBytes: maxBytes, MaxFiles: maxFiles})
		var refused *agentapi.Refused
		switch {
		case errors.As(err, &refused):
			return nil, &hosting.Refusal{Code: "folder", Message: refused.Message}
		case errors.Is(err, igloos.ErrNotRunning):
			return nil, &hosting.Refusal{Code: "igloo_unavailable", Message: "Start the igloo to publish from it."}
		case err != nil:
			unreachable = true
		}
		return stream, err
	}
	reason := ""
	if request.Body != nil {
		reason = deref(request.Body.Justification)
	}
	updated, waiting, err := s.hosting.Publish(ctx, s.auditActor(ctx, session), site.ID.String(), reason, fetch)
	if body, refused := siteRefusal(err); refused {
		return PublishSite409JSONResponse(body), nil
	}
	if r, refused := s.downloadRefused(ctx, err, site.IglooID.String(), site.Name); refused {
		return r, nil
	}
	if unreachable {
		slog.WarnContext(ctx, "a snapshot could not be copied from the igloo", "event", "site.publish_failed", "error", err.Error())
		return PublishSite502JSONResponse{Error: "agent_unavailable", Message: "The igloo's agent did not answer. Try again in a moment."}, nil
	}
	if err != nil {
		return nil, err
	}
	if waiting != nil {
		s.record(ctx, downloadEvent("download.request", *waiting))
		return PublishSite202JSONResponse(downloadRow(*waiting)), nil
	}
	return PublishSite200JSONResponse(s.siteOut(ctx, updated)), nil
}

// RollbackSite serves an earlier version of the owner's snapshot site.
func (s *Server) RollbackSite(ctx context.Context, request RollbackSiteRequestObject) (RollbackSiteResponseObject, error) {
	site, _, session, ok, err := s.ownSite(ctx, request.Site.String())
	switch {
	case err != nil:
		return nil, err
	case !ok && session.UserID == "":
		return RollbackSite401JSONResponse{unauthenticated}, nil
	case !ok:
		return RollbackSite404JSONResponse(noSite), nil
	}
	updated, err := s.hosting.Rollback(ctx, s.auditActor(ctx, session), site.ID.String(), request.Number)
	if body, refused := siteRefusal(err); refused {
		return RollbackSite409JSONResponse(body), nil
	}
	if err != nil {
		return nil, err
	}
	return RollbackSite200JSONResponse(s.siteOut(ctx, updated)), nil
}

// ListSiteAudienceCandidates lists whom the igloo's owner may share its sites with.
func (s *Server) ListSiteAudienceCandidates(ctx context.Context, request ListSiteAudienceCandidatesRequestObject) (ListSiteAudienceCandidatesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListSiteAudienceCandidates401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see || ig.OwnerID.String() != session.UserID || s.hosting == nil {
		return ListSiteAudienceCandidates404JSONResponse(noIgloo.body), nil
	}
	var named []string
	if request.Params.Named != nil && *request.Params.Named != "" {
		named = strings.Split(*request.Params.Named, ",")
	}
	found, err := s.hosting.Candidates(ctx, ig.ID, deref(request.Params.Q), named)
	if err != nil {
		return nil, err
	}
	out := ListSiteAudienceCandidates200JSONResponse{Candidates: []AudienceCandidate{}}
	for _, c := range found {
		var id pgtype.UUID
		_ = id.Scan(c.ID) // ids from the database
		out.Candidates = append(out.Candidates, AudienceCandidate{Id: openapi_types.UUID(id.Bytes), Name: c.Name, Kind: AudienceCandidateKind(c.Kind)})
	}
	return out, nil
}

// StreamSiteLogs follows the owner's site's managed process's journal.
func (s *Server) StreamSiteLogs(ctx context.Context, request StreamSiteLogsRequestObject) (StreamSiteLogsResponseObject, error) {
	site, _, session, ok, err := s.ownSite(ctx, request.Site.String())
	_, signed := currentSession(ctx)
	switch {
	case err != nil:
		return nil, err
	case !signed:
		return StreamSiteLogs401JSONResponse{unauthenticated}, nil
	case !ok:
		return StreamSiteLogs404JSONResponse(noSite), nil
	case site.Process == nil:
		return StreamSiteLogs409JSONResponse{Error: "no_process", Message: "Iglu runs no process for this site, so it has no logs here."}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, site.IglooID.String(), "igloos.control")
	if err != nil || !see {
		return StreamSiteLogs404JSONResponse(noSite), err
	}
	if ig.Status != "running" {
		return StreamSiteLogs409JSONResponse{Error: "not_running", Message: "Start the igloo to read the site's logs."}, nil
	}
	s.streamUnit(ctx, ig, "iglu-site-"+site.ID.String(), time.Time{}, func(ctx context.Context) (bool, error) {
		_, _, _, ok, err := s.ownSite(ctx, request.Site.String())
		return ok, err
	})
	return nil, nil
}

// ListSharedSites is "Shared with me": others' sites the person may open.
func (s *Server) ListSharedSites(ctx context.Context, _ ListSharedSitesRequestObject) (ListSharedSitesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListSharedSites401JSONResponse{unauthenticated}, nil
	}
	var out ListSharedSites200JSONResponse
	out.Sites = make([]struct {
		Address  string                                          `json:"address"`
		Exposure ListSharedSites200JSONResponseBodySitesExposure `json:"exposure"`
		Id       openapi_types.UUID                              `json:"id"`
		Name     string                                          `json:"name"`
		Owner    string                                          `json:"owner"`
	}, 0)
	if s.hosting == nil {
		return out, nil
	}
	sites, err := s.hosting.Shared(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	for _, v := range sites {
		out.Sites = append(out.Sites, struct {
			Address  string                                          `json:"address"`
			Exposure ListSharedSites200JSONResponseBodySitesExposure `json:"exposure"`
			Id       openapi_types.UUID                              `json:"id"`
			Name     string                                          `json:"name"`
			Owner    string                                          `json:"owner"`
		}{Address: v.Address, Exposure: ListSharedSites200JSONResponseBodySitesExposure(v.Effective), Id: v.ID.Bytes, Name: v.Name, Owner: v.Owner})
	}
	return out, nil
}
