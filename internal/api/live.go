package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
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
	reach, err := s.liveReach(ctx, session)
	if err != nil {
		return nil, err
	}
	snap, err := s.live.For(ctx, reach)
	if err != nil {
		slog.WarnContext(ctx, "live console unavailable", "event", "live.unavailable", "error", err.Error())
		return GetLiveSnapshot503JSONResponse{Error: "statistics_unavailable", Message: "The live statistics cannot be read right now. Trying again in a few seconds."}, nil
	}
	s.auditLiveOpen(ctx, session, reach)
	return liveSnapshot(snap), nil
}

// liveReach is whose igloos the session's roles let it watch. The guard has
// checked ops.live.view; a reach with nothing in it means it is gone.
func (s *Server) liveReach(ctx context.Context, session identity.Session) (live.Reach, error) {
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	if err != nil {
		return live.Reach{}, err
	}
	reach := live.Reach{Viewer: session.UserID}
	everywhere, centres, scopes := held.Reach("ops.live.view")
	reach.Everywhere, reach.CostCentres = everywhere, centres
	if reach.Groups, err = s.roles.GroupsIn(ctx, scopes); err != nil {
		return live.Reach{}, err
	}
	if !reach.Everywhere && len(reach.CostCentres)+len(reach.Groups) == 0 {
		return live.Reach{}, live.ErrLost
	}
	// Admin inspection across an information barrier needs a crossing (spec §5.9).
	if reach.Barred, err = s.barred(ctx, session); err != nil {
		return live.Reach{}, err
	}
	v, err := s.alertViewer(ctx, session, "alerts.read")
	if err != nil {
		return live.Reach{}, err
	}
	if v.Everywhere || len(v.CostCentres)+len(v.Groups) > 0 {
		reach.Alerts = &v
	}
	return reach, nil
}

// auditLiveOpen records the first look of a session at the console, with
// what its role reaches (spec §19.5).
func (s *Server) auditLiveOpen(ctx context.Context, session identity.Session, reach live.Reach) {
	if !s.liveOpened.first(session.Ref, time.Now()) {
		return
	}
	details := map[string]any{"everywhere": reach.Everywhere}
	if !reach.Everywhere {
		details["cost_centres"], details["groups"] = reach.CostCentres, reach.Groups
	}
	s.record(ctx, audit.Event{Action: "live.open", TargetType: "live_console", Outcome: audit.Success, Details: details})
}

// liveConsole is a console for the request's session: its reach is checked
// again every minute against a fresh read of the session, so signing out,
// suspension or a lost role ends it.
func (s *Server) liveConsole(ctx context.Context, session identity.Session, send func(context.Context, string, any) error) live.Console {
	fresh := s.liveSession(ctx, &session)
	return live.Console{
		Sampler: s.live, Send: send, Done: s.liveDone, Every: s.liveEvery, Recheck: s.liveRecheck, Changed: s.accessChanged,
		Activity: s.activityOf(session.UserID),
		Reach: func(ctx context.Context) (live.Reach, error) {
			if err := fresh(ctx); err != nil {
				return live.Reach{}, err
			}
			reach, err := s.liveReach(ctx, session)
			if err == nil {
				s.auditLiveOpen(ctx, session, reach)
			}
			return reach, err
		},
		Feed: s.live.Feed,
		Logs: func(ctx context.Context, topic string) (live.LogSource, error) { return s.liveLog(ctx, session, topic) },
	}
}

// ownConsole is an owner's live view: their own igloos, with the session
// read again every minute so signing out ends it. Watching one's own
// igloos is not audited.
func (s *Server) ownConsole(ctx context.Context, session identity.Session, send func(context.Context, string, any) error) live.Console {
	fresh := s.liveSession(ctx, &session)
	return live.Console{
		Sampler: s.live, Send: send, Done: s.liveDone, Every: s.liveEvery, Recheck: s.liveRecheck, Changed: s.accessChanged, Topics: live.OwnerTopics,
		Activity: s.activityOf(session.UserID),
		Reach: func(ctx context.Context) (live.Reach, error) {
			if err := fresh(ctx); err != nil {
				return live.Reach{}, err
			}
			return live.Reach{Owner: session.UserID}, nil
		},
	}
}

// liveSession returns a function that, from its second call on, reads the
// request's session again into *session, and returns live.ErrLost when it
// has ended.
func (s *Server) liveSession(ctx context.Context, session *identity.Session) func(context.Context) error {
	x := ctx.Value(exchangeKey{}).(exchange)
	first := true
	return func(ctx context.Context) error {
		if first {
			first = false
			return nil
		}
		c, err := x.r.Cookie(sessionCookie)
		if err != nil {
			return live.ErrLost
		}
		fresh, err := s.identity.Session(ctx, c.Value)
		if errors.Is(err, identity.ErrNoSession) {
			return live.ErrLost
		}
		if err != nil {
			return err
		}
		*session = fresh
		return nil
	}
}

// GetLiveSocket is the console's WebSocket (spec §19.5).
func (s *Server) GetLiveSocket(ctx context.Context, _ GetLiveSocketRequestObject) (GetLiveSocketResponseObject, error) {
	x := ctx.Value(exchangeKey{}).(exchange)
	session, _ := currentSession(ctx)
	// WebSockets are not covered by CORS: without this check any site could
	// open one with the person's cookie. Browsers always send Origin here.
	if !sameOrigin(x.r) {
		return GetLiveSocket403JSONResponse{Error: "bad_origin", Message: "This request did not come from Iglu's own pages."}, nil
	}
	if s.live == nil {
		return GetLiveSocket503JSONResponse{Error: "statistics_unavailable", Message: "The live console needs Proxmox, which is not connected."}, nil
	}
	leave, err := s.liveSeats.Take(session.UserID)
	if err != nil {
		return GetLiveSocket429JSONResponse(tooManyConsoles), nil
	}
	defer leave()
	s.serveLiveSocket(ctx, live.ParseTopics, func(send func(context.Context, string, any) error) live.Console {
		return s.liveConsole(ctx, session, send)
	})
	return nil, nil
}

// GetOwnLiveSocket is an owner's live view of their own igloos (spec
// §19.5): the console's protocol, without the host, logs or audit.
func (s *Server) GetOwnLiveSocket(ctx context.Context, _ GetOwnLiveSocketRequestObject) (GetOwnLiveSocketResponseObject, error) {
	x := ctx.Value(exchangeKey{}).(exchange)
	session, ok := currentSession(ctx)
	if !ok {
		return GetOwnLiveSocket401JSONResponse{ErrorJSONResponse(unauthenticated)}, nil
	}
	if !sameOrigin(x.r) {
		return GetOwnLiveSocket403JSONResponse{Error: "bad_origin", Message: "This request did not come from Iglu's own pages."}, nil
	}
	if s.live == nil {
		return GetOwnLiveSocket503JSONResponse{Error: "statistics_unavailable", Message: "Live figures need Proxmox, which is not connected."}, nil
	}
	leave, err := s.ownSeats.Take(session.UserID)
	if err != nil {
		return GetOwnLiveSocket429JSONResponse(tooManyConsoles), nil
	}
	defer leave()
	s.serveLiveSocket(ctx, func(asked []string) ([]string, error) { return live.ParseTopicsIn(live.OwnerTopics, asked) }, func(send func(context.Context, string, any) error) live.Console {
		return s.ownConsole(ctx, session, send)
	})
	return nil, nil
}

// serveLiveSocket upgrades the request and runs a console over it until
// either side ends; parse checks the topics the client subscribes to.
func (s *Server) serveLiveSocket(ctx context.Context, parse func([]string) ([]string, error), console func(send func(context.Context, string, any) error) live.Console) {
	x := ctx.Value(exchangeKey{}).(exchange)
	conn, err := websocket.Accept(x.w, x.r, nil) // the origin is checked above, and again by Accept
	if err != nil {
		return // Accept has answered the request
	}
	defer func() { _ = conn.CloseNow() }() // after Close this does nothing
	conn.SetReadLimit(4096)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	send := func(ctx context.Context, kind string, data any) error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return wsjson.Write(ctx, conn, liveMessage{Type: kind, Data: data})
	}
	control := make(chan live.Control)
	go func() {
		defer cancel()
		for {
			var m struct {
				Type   string   `json:"type"`
				Topics []string `json:"topics"`
				Hidden *bool    `json:"hidden"`
			}
			if err := wsjson.Read(ctx, conn, &m); err != nil {
				return
			}
			var ctl live.Control
			switch m.Type {
			case "subscribe":
				topics, err := parse(m.Topics)
				if err != nil {
					_ = send(ctx, "error", map[string]string{"error": "bad_topic", "message": err.Error()})
					continue
				}
				ctl.Topics = topics
			case "visibility":
				ctl.Hidden = m.Hidden
			default:
				_ = send(ctx, "error", map[string]string{"error": "bad_message", "message": "Send subscribe or visibility."})
				continue
			}
			select {
			case control <- ctl:
			case <-ctx.Done():
				return
			}
		}
	}()
	err = console(send).Run(ctx, control)
	switch {
	case errors.Is(err, live.ErrLost):
		_ = conn.Close(websocket.StatusPolicyViolation, "signed out or no longer allowed")
	case err == nil:
		_ = conn.Close(websocket.StatusGoingAway, "the server is stopping")
	case ctx.Err() == nil:
		slog.WarnContext(ctx, "live console ended", "event", "live.console_failed", "error", err.Error())
	}
}

// GetLiveStream is the console as Server-Sent Events, the WebSocket's
// fallback (spec §19.5). EventSource sends no Origin to its own server, and
// a page elsewhere cannot read the stream (CORS) nor send the Lax session
// cookie with it, so no origin check is needed.
func (s *Server) GetLiveStream(ctx context.Context, request GetLiveStreamRequestObject) (GetLiveStreamResponseObject, error) {
	x := ctx.Value(exchangeKey{}).(exchange)
	session, _ := currentSession(ctx)
	topics := live.DefaultTopics
	if request.Params.Topics != nil {
		var err error
		if topics, err = live.ParseTopics(strings.Split(*request.Params.Topics, ",")); err != nil {
			return GetLiveStream400JSONResponse{ErrorJSONResponse{Error: "bad_topic", Message: err.Error()}}, nil
		}
	}
	if s.live == nil {
		return GetLiveStream503JSONResponse{Error: "statistics_unavailable", Message: "The live console needs Proxmox, which is not connected."}, nil
	}
	leave, err := s.liveSeats.Take(session.UserID)
	if err != nil {
		return GetLiveStream429JSONResponse(tooManyConsoles), nil
	}
	defer leave()
	rc := http.NewResponseController(x.w)
	x.w.Header().Set("Content-Type", "text/event-stream")
	x.w.Header().Set("X-Accel-Buffering", "no") // proxies must not hold events back
	x.w.WriteHeader(http.StatusOK)
	send := func(_ context.Context, kind string, data any) error {
		body, err := json.Marshal(data)
		if err != nil {
			return err
		}
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second)) // not every writer has deadlines
		if _, err := fmt.Fprintf(x.w, "event: %s\ndata: %s\n\n", kind, body); err != nil {
			return err
		}
		return rc.Flush()
	}
	c := s.liveConsole(ctx, session, send)
	c.Topics, c.Hidden = topics, deref(request.Params.Hidden)
	if err := c.Run(ctx, nil); err != nil && !errors.Is(err, live.ErrLost) && ctx.Err() == nil {
		slog.WarnContext(ctx, "live stream ended", "event", "live.stream_failed", "error", err.Error())
	}
	return nil, nil
}

// liveMessage is one WebSocket message: its type and its data.
type liveMessage struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

var tooManyConsoles = Error{Error: "too_many_consoles", Message: "Too many live consoles are open. Close one and try again."}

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

// activityOf reads the person's own tutorial events (spec §29.3) for their
// live connection; nil without the learning service.
func (s *Server) activityOf(userID string) func(context.Context, int64) ([]any, int64, error) {
	if s.learning == nil {
		return nil
	}
	return func(ctx context.Context, after int64) ([]any, int64, error) {
		if after < 0 {
			latest, err := s.learning.LatestActivity(ctx)
			return nil, latest, err
		}
		got, next, err := s.learning.ActivitySince(ctx, userID, after)
		items := make([]any, len(got))
		for i, a := range got {
			items[i] = a
		}
		return items, next, err
	}
}
