package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
)

// workspaceLogsFor is how long one workspace log session may stay open.
const workspaceLogsFor = time.Hour

// StreamWorkspaceLogs relays one unit's journal from inside a running igloo
// (spec §19.5). Each call is a session: audited with its reason before any
// line is sent, and told to the owner unless it is a security investigation
// by someone holding forensics.export.
func (s *Server) StreamWorkspaceLogs(ctx context.Context, request StreamWorkspaceLogsRequestObject) (StreamWorkspaceLogsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return StreamWorkspaceLogs401JSONResponse(unauthenticated), nil
	}
	var unit, reason string
	var since time.Time
	investigation := false
	if b := request.Body; b != nil {
		unit, reason = b.Unit, strings.TrimSpace(b.Reason)
		investigation = deref(b.SecurityInvestigation)
		since = deref(b.Since)
	}
	if !agentapi.LogUnit.MatchString(unit) {
		return StreamWorkspaceLogs400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Choose iglu-agent, code-server, iglu-static, iglu-site-NAME or iglu-job-NAME."}}, nil
	}
	if n := utf8.RuneCountInString(reason); n < 10 || n > 500 || !utf8.ValidString(reason) {
		return StreamWorkspaceLogs400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Give a reason of 10 to 500 characters."}}, nil
	}
	if since.After(time.Now()) {
		return StreamWorkspaceLogs400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: "Read from a time in the past."}}, nil
	}
	id := request.Id.String()
	ig, see, may, err := s.iglooFor(ctx, session, id, "ops.logs.read_workspace")
	switch {
	case err != nil:
		return nil, err
	case !see:
		return StreamWorkspaceLogs404JSONResponse(noIgloo.body), nil
	case !may:
		return StreamWorkspaceLogs403JSONResponse{Error: "forbidden", Message: "Denied: reading an igloo's logs needs ops.logs.read_workspace for its owner."}, nil
	}
	if investigation {
		if _, _, mayInvestigate, err := s.iglooFor(ctx, session, id, "forensics.export"); err != nil {
			return nil, err
		} else if !mayInvestigate {
			return StreamWorkspaceLogs403JSONResponse{Error: "forbidden", Message: "Denied: only forensics.export holders may read logs without telling the owner."}, nil
		}
	}
	if ig.WorkspaceKind == igloos.KindWindowsVM {
		return StreamWorkspaceLogs409JSONResponse{Error: "windows", Message: "Iglu cannot read the logs of a Windows igloo. Its Event Viewer has them."}, nil
	}
	if ig.Status != "running" {
		return StreamWorkspaceLogs409JSONResponse{Error: "not_running", Message: "The igloo is not running, so its logs cannot be read."}, nil
	}

	notified := false
	if !investigation && s.notify != nil {
		n, err := s.notify.Send(ctx, []string{ig.OwnerID.String()}, notify.Notice{
			Kind: notify.IglooWorkspaceLogs, Severity: "warning", Link: "/igloos/" + ig.ID.String(),
			Title: session.DisplayName + " is reading the logs of " + ig.Name, Body: unit + ": " + reason,
		})
		if err != nil {
			return nil, err
		}
		notified = n > 0
	}
	details := map[string]any{"owner": ig.OwnerID.String(), "unit": unit, "reason": reason, "security_investigation": investigation, "notified": notified}
	if !since.IsZero() {
		details["since"] = since.UTC().Format(time.RFC3339)
	}
	s.record(ctx, audit.Event{Action: "workspace_logs.open", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success, Details: details})
	s.streamUnit(ctx, ig, unit, since, s.mayStill(id, "ops.logs.read_workspace"))
	return nil, nil
}

// mayStill asks iglooFor again, for a stream that goes on.
func (s *Server) mayStill(id, permission string) func(context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		session, _ := currentSession(ctx)
		_, _, may, err := s.iglooFor(ctx, session, id, permission)
		return may, err
	}
}

// watched is the ctx of a stream from an igloo. It lasts an hour at most, and
// ends when the reader's session does or when may, asked with that session as
// it is then, says no: every minute and as soon as somebody's access changes,
// as for the live console.
func (s *Server) watched(ctx context.Context, may func(context.Context) (bool, error)) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, workspaceLogsFor)
	session, _ := currentSession(ctx)
	allowed := func() bool {
		fresh, err := s.identity.SessionByKey(ctx, session.Key)
		ok := false
		if err == nil {
			ok, err = may(context.WithValue(ctx, sessionKey{}, fresh))
		}
		if err != nil && !errors.Is(err, identity.ErrNoSession) && ctx.Err() == nil {
			slog.ErrorContext(ctx, "a stream's reader could not be checked again, so it ends", "event", "stream.recheck_failed", "error", err.Error())
		}
		return ok && err == nil
	}
	go func() {
		defer cancel()
		tick := time.NewTicker(cmp.Or(s.liveRecheck, time.Minute))
		defer tick.Stop()
		for {
			var changed <-chan struct{}
			if s.accessChanged != nil {
				changed = s.accessChanged() // before the check, so a change meanwhile is not missed
			}
			if !allowed() {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-changed:
			case <-tick.C:
			}
		}
	}()
	return ctx, cancel
}

// streamUnit writes one unit's journal from inside ig as JSON lines until
// the agent's stream ends, the reader leaves or loses the right to it (may),
// or an hour passes.
func (s *Server) streamUnit(ctx context.Context, ig igloos.Igloo, unit string, since time.Time, may func(context.Context) (bool, error)) {
	x := ctx.Value(exchangeKey{}).(exchange)
	rc := http.NewResponseController(x.w)
	x.w.Header().Set("Content-Type", "application/x-ndjson")
	x.w.Header().Set("X-Accel-Buffering", "no")
	x.w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(x.w)
	var seq int64
	write := func(l agentapi.LogLine) error {
		seq++
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second)) // not every writer has deadlines
		if err := enc.Encode(LogLine{Seq: seq, Ts: l.TS, Level: l.Level, Msg: l.Msg, Line: map[string]any{"ts": l.TS, "level": l.Level, "unit": l.Unit, "msg": l.Msg}}); err != nil {
			return err
		}
		return rc.Flush()
	}
	streamCtx, cancel := s.watched(ctx, may)
	defer cancel()
	err := s.igloos.WorkspaceLogs(streamCtx, ig, unit, since, write)
	if err != nil && streamCtx.Err() == nil {
		slog.WarnContext(ctx, "a workspace log stream ended", "event", "workspace_logs.failed", "error", err.Error())
		msg := "The igloo's agent stopped answering."
		var refused *agentapi.Refused
		if errors.As(err, &refused) {
			msg = "The igloo's agent refused: " + refused.Message
		}
		_ = write(agentapi.LogLine{TS: time.Now().UTC(), Level: "ERROR", Unit: unit, Msg: msg})
	}
}
