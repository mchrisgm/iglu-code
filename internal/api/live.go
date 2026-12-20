package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/live"
)

// GetLiveSnapshot is the live operations console's snapshot, and its polling
// fallback (spec §19.5). A scoped role sees only the igloos of the people it
// reaches; the guard has checked ops.live.view somewhere.
func (s *Server) GetLiveSnapshot(ctx context.Context, _ GetLiveSnapshotRequestObject) (GetLiveSnapshotResponseObject, error) {
	if s.live == nil {
		return GetLiveSnapshot503JSONResponse{Error: "statistics_unavailable", Message: "The live console needs Proxmox, which is not connected."}, nil
	}
	session, _ := currentSession(ctx)
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return nil, err
	}
	var reach live.Reach
	everywhere, centres, scopes := held.Reach("ops.live.view")
	reach.Everywhere, reach.CostCentres = everywhere, centres
	if reach.Groups, err = s.roles.GroupsIn(ctx, scopes); err != nil {
		return nil, err
	}
	snap, err := s.live.For(ctx, reach)
	if err != nil {
		slog.WarnContext(ctx, "live console unavailable", "event", "live.unavailable", "error", err.Error())
		return GetLiveSnapshot503JSONResponse{Error: "statistics_unavailable", Message: "The live statistics cannot be read right now. Trying again in a few seconds."}, nil
	}
	if s.liveOpened.first(session.Ref, time.Now()) {
		details := map[string]any{"everywhere": reach.Everywhere}
		if !reach.Everywhere {
			details["cost_centres"], details["groups"] = reach.CostCentres, reach.Groups
		}
		s.record(ctx, audit.Event{Action: "live.open", TargetType: "live_console", Outcome: audit.Success, Details: details})
	}
	return liveSnapshot(snap), nil
}

// liveSnapshot writes the live package's snapshot as it is: its JSON is the
// LiveSnapshot schema, which a test checks by decoding one into the
// generated type, and the WebSocket sends the same shape.
type liveSnapshot live.Snapshot

func (r liveSnapshot) VisitGetLiveSnapshotResponse(w http.ResponseWriter) error {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	return json.NewEncoder(w).Encode(r)
}

// openedConsoles remembers the sessions whose opening of the console is
// already audited: once per session, never per poll (spec §19.5).
type openedConsoles struct {
	mu sync.Mutex
	at map[string]time.Time // by session ref
}

// first reports whether this is the session's first look, and remembers it.
func (o *openedConsoles) first(ref string, now time.Time) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.at[ref]; ok {
		return false
	}
	if o.at == nil {
		o.at = map[string]time.Time{}
	}
	// shortcut: forgets sessions after a day so the map stays small; a session
	// that lives longer is audited again once a day. Admin sessions are shorter.
	for r, t := range o.at {
		if now.Sub(t) > 24*time.Hour {
			delete(o.at, r)
		}
	}
	o.at[ref] = now
	return true
}
