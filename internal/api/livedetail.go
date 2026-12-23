package api

import (
	"context"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/datasources"
)

// recentRequests is how much of a site's access log the drawer shows.
const recentRequests = 20

// GetIglooLiveDetail is the drawer's data attachments and hosted sites
// (spec §19.5): connections and requests this hour, and the access-log tail
// for those who may read the Edge log source.
func (s *Server) GetIglooLiveDetail(ctx context.Context, request GetIglooLiveDetailRequestObject) (GetIglooLiveDetailResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIglooLiveDetail401JSONResponse{unauthenticated}, nil
	}
	ig, see, may, err := s.iglooFor(ctx, session, request.Id.String(), "ops.live.view")
	switch {
	case err != nil:
		return nil, err
	case !see || s.live == nil:
		return GetIglooLiveDetail404JSONResponse(noIgloo.body), nil
	case !may:
		return GetIglooLiveDetail403JSONResponse{Error: "forbidden", Message: "Denied: the live console needs ops.live.view for the igloo's owner."}, nil
	}
	_, _, logs, err := s.iglooFor(ctx, session, request.Id.String(), "ops.logs.read")
	if err != nil {
		return nil, err
	}
	d, err := s.live.Detail(ctx, ig.ID)
	if err != nil {
		return nil, err
	}
	out := GetIglooLiveDetail200JSONResponse{Data: make([]LiveIglooData, 0, len(d.Data)), Sites: make([]LiveIglooSite, 0, len(d.Sites))}
	var open map[string]int
	if s.openData != nil && s.dataSources != nil {
		open = s.openData(ig.ID.String())
	}
	for _, r := range d.Data {
		row := LiveIglooData{Slug: r.Slug, Name: r.Name, Prod: r.Prod, Mode: r.Mode, Connections: r.Connections}
		if open != nil {
			src, err := s.dataSources.Get(ctx, r.Slug)
			if err != nil {
				return nil, err
			}
			// Only the egress proxy knows what is open; a source reached directly has no count.
			if slices.ContainsFunc(src.Targets, func(t datasources.Target) bool { return t.Proxied }) {
				n := open[r.Slug]
				row.Open = &n
			}
		}
		out.Data = append(out.Data, row)
	}
	for _, r := range d.Sites {
		site := LiveIglooSite{Id: r.SiteID.Bytes, Name: r.Name, Exposure: LiveIglooSiteExposure(r.Exposure), State: r.State, Address: r.Address, Requests: r.Requests, Errors: r.Errors}
		if logs && s.hosting != nil {
			recent := []SiteRequest{}
			tail, err := s.hosting.Tail(ctx, r.SiteID, recentRequests)
			if err != nil {
				return nil, err
			}
			for _, l := range tail {
				recent = append(recent, SiteRequest{At: l.At, Method: l.Method, Path: l.Path, Status: l.Status, Ms: l.Ms, Viewer: l.Viewer})
			}
			site.Recent = &recent
		}
		out.Sites = append(out.Sites, site)
	}
	return out, nil
}
