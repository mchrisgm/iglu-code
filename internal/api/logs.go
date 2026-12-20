package api

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListPlatformLogs is a page of Iglu's own log lines (spec §19.5): the newest
// from memory, older ones from platform_logs. The guard has checked
// ops.logs.read for the whole organisation.
func (s *Server) ListPlatformLogs(ctx context.Context, request ListPlatformLogsRequestObject) (ListPlatformLogsResponseObject, error) {
	p := request.Params
	if msg := badLogQuery(p.Q, p.Event); msg != "" {
		return ListPlatformLogs400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: msg}}, nil
	}
	limit, f := pageSize(p.Limit), logFilter((*string)(p.Level), p.Q)
	if p.Event != nil {
		f.Event = *p.Event
	}
	var lines []platformlog.Line
	switch {
	case s.platformLogs == nil:
	case p.Until == nil:
		lines = s.platformLogs.Ring.Before(0, limit, f.Keep())
	default:
		var err error
		if lines, err = s.platformLogs.Before(ctx, *p.Until, f, limit); err != nil {
			return nil, err
		}
	}
	out := ListPlatformLogs200JSONResponse{Lines: logLines(lines)}
	if len(lines) == limit {
		out.NextUntil = &lines[len(lines)-1].TS
	}
	return out, nil
}

// ListAuditLogLines is a page of audit events as log lines (spec §19.5). The
// guard has checked audit.read.
func (s *Server) ListAuditLogLines(ctx context.Context, request ListAuditLogLinesRequestObject) (ListAuditLogLinesResponseObject, error) {
	p := request.Params
	if msg := badLogQuery(p.Q, nil); msg != "" {
		return ListAuditLogLines400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: msg}}, nil
	}
	limit, f, before := pageSize(p.Limit), audit.Filter{To: p.Until}, int64(0)
	if p.Q != nil {
		f.Text = *p.Q
	}
	if p.Before != nil {
		before = *p.Before
	}
	entries, err := s.audit.Find(ctx, f, before, limit)
	if err != nil {
		return nil, err
	}
	lines := make([]platformlog.Line, len(entries))
	for i, e := range entries {
		lines[i] = auditLine(e)
	}
	out := ListAuditLogLines200JSONResponse{Lines: logLines(lines)}
	if len(entries) == limit {
		out.NextBefore = &entries[len(entries)-1].ID
	}
	return out, nil
}

// ListEgressLogs is a page of the egress proxy's decisions (spec §19.5),
// from memory only. The guard has checked ops.logs.read for the whole
// organisation.
func (s *Server) ListEgressLogs(_ context.Context, request ListEgressLogsRequestObject) (ListEgressLogsResponseObject, error) {
	p := request.Params
	if msg := badLogQuery(p.Q, nil); msg != "" {
		return ListEgressLogs400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: msg}}, nil
	}
	limit, keep := pageSize(p.Limit), logFilter((*string)(p.Level), p.Q).Keep()
	if p.Until != nil {
		until, matches := *p.Until, keep
		keep = func(l platformlog.Line) bool { return l.TS.Before(until) && matches(l) }
	}
	var lines []platformlog.Line
	if s.egressLogs != nil {
		lines = s.egressLogs.Before(deref(p.Before), limit, keep)
	}
	out := ListEgressLogs200JSONResponse{Lines: logLines(lines)}
	if len(lines) == limit {
		out.NextBefore = &lines[len(lines)-1].Seq
	}
	return out, nil
}

var logEvent = regexp.MustCompile(`^[a-z0-9_.]{0,64}$`)

// badLogQuery checks what the generated server does not: the search's and
// the event's length and form.
func badLogQuery(q, event *string) string {
	if q != nil && utf8.RuneCountInString(*q) > 200 {
		return "Search for at most 200 characters."
	}
	if event != nil && !logEvent.MatchString(*event) {
		return "An event is at most 64 lowercase letters, digits, dots and underscores."
	}
	return ""
}

func logFilter(level, q *string) platformlog.Filter {
	var f platformlog.Filter
	if level != nil {
		f.Levels = platformlog.AtLeast(*level)
	}
	if q != nil {
		f.Text = *q
	}
	return f
}

func pageSize(limit *int) int {
	if limit == nil || *limit < 1 || *limit > 1000 {
		return 200
	}
	return *limit
}

func logLines(lines []platformlog.Line) []LogLine {
	out := make([]LogLine, len(lines))
	for i, l := range lines {
		out[i] = LogLine{Seq: l.Seq, Ts: l.TS, Level: l.Level, Msg: l.Msg, Line: map[string]any{}}
		if l.Event != "" {
			out[i].Event = &l.Event
		}
		_ = json.Unmarshal(l.Raw, &out[i].Line) // written by Iglu as a JSON object
	}
	return out
}

// auditLine is an audit event as a log line: who did what to what, and how
// it went. Addresses and browsers stay on the audit page.
func auditLine(e audit.Entry) platformlog.Line {
	target := strings.TrimSpace(e.TargetType + " " + e.TargetID)
	level := "INFO"
	if e.Outcome != audit.Success {
		level = "WARN"
	}
	raw, _ := json.Marshal(map[string]any{ // strings and raw JSON: never fails
		"ts": e.TS, "action": e.Action, "actor": e.ActorName, "target": target, "outcome": e.Outcome,
		"request_id": e.RequestID, "details": e.Details,
	})
	return platformlog.Line{Seq: e.ID, TS: e.TS, Level: level, Event: e.Action,
		Msg: strings.TrimSpace(fmt.Sprintf("%s: %s %s (%s)", e.ActorName, e.Action, target, e.Outcome)), Raw: raw}
}

// auditTail is the audit log as a live log source.
type auditTail struct{ log *audit.Log }

func (a auditTail) Last(ctx context.Context) (int64, error) {
	newest, err := a.log.Find(ctx, audit.Filter{}, 0, 1)
	if err != nil || len(newest) == 0 {
		return 0, err
	}
	return newest[0].ID, nil
}

func (a auditTail) Since(ctx context.Context, after int64, max int) ([]platformlog.Line, int64, int, error) {
	entries, err := a.log.After(ctx, after, max)
	if err != nil || len(entries) == 0 {
		return nil, after, 0, err
	}
	lines := make([]platformlog.Line, len(entries))
	for i, e := range entries {
		lines[i] = auditLine(e)
	}
	return lines, entries[len(entries)-1].ID, 0, nil
}

// liveLogs are the log sources a session may follow on the console: each
// needs its permission for the whole organisation, as lines name anyone.
func (s *Server) liveLogs(ctx context.Context, held roles.Permissions) map[string]live.LogSource {
	out := map[string]live.LogSource{}
	if s.platformLogs != nil && held.Authorize("ops.logs.read", roles.Resource{}).Allowed {
		out["logs:platform"] = platformlog.Source{Ring: s.platformLogs.Ring}
		out["logs:provisioning"] = platformlog.Source{Ring: s.platformLogs.Ring, Keep: platformlog.Filter{Event: platformlog.ProvisionEvents}.Keep()}
	}
	if s.egressLogs != nil && held.Authorize("ops.logs.read", roles.Resource{}).Allowed {
		out["logs:egress"] = platformlog.Source{Ring: s.egressLogs}
	}
	if s.audit != nil && held.Authorize("audit.read", roles.Resource{}).Allowed {
		out["logs:audit"] = auditTail{s.audit}
	}
	return out
}
