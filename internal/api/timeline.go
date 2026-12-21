package api

import (
	"context"
)

// GetIglooTimeline lists what happened to an igloo, newest first (spec
// §19.3). Open to whoever may see the igloo.
func (s *Server) GetIglooTimeline(ctx context.Context, request GetIglooTimelineRequestObject) (GetIglooTimelineResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetIglooTimeline401JSONResponse{unauthenticated}, nil
	}
	ig, see, _, err := s.iglooFor(ctx, session, request.Id.String(), "igloos.control")
	if err != nil {
		return nil, err
	}
	if !see {
		return GetIglooTimeline404JSONResponse(noIgloo.body), nil
	}
	limit, before := 50, int64(0)
	if request.Params.Limit != nil {
		limit = min(max(*request.Params.Limit, 1), 200)
	}
	if request.Params.Before != nil {
		before = max(*request.Params.Before, 0)
	}
	got, err := s.igloos.Timeline(ctx, ig, before, limit)
	if err != nil {
		return nil, err
	}
	out := GetIglooTimeline200JSONResponse{Events: make([]TimelineEvent, len(got))}
	for i, e := range got {
		ev := TimelineEvent{At: e.At, Kind: TimelineEventKind(e.Kind),
			By: optional(e.By), Action: optional(e.Action), Error: optional(e.Error), Repo: optional(e.Repo), What: optional(e.What)}
		if e.ID != 0 {
			ev.Id = &e.ID
		}
		if len(e.Keys) > 0 {
			ev.Keys = &e.Keys
		}
		out.Events[i] = ev
	}
	// The "created" entry has no ID and nothing is older than it.
	if len(got) == limit && got[len(got)-1].ID != 0 {
		next := got[len(got)-1].ID
		out.NextBefore = &next
	}
	return out, nil
}
