package api

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListPlatformLogs is a page of Iglu's own log lines (spec §19.5): the newest
// from memory, older ones from platform_logs.
func (s *Server) ListPlatformLogs(ctx context.Context, request ListPlatformLogsRequestObject) (ListPlatformLogsResponseObject, error) {
	p := request.Params
	if msg := badLogQuery(p.Q, p.Event); msg != "" {
		return ListPlatformLogs400JSONResponse{ErrorJSONResponse{Error: "bad_request", Message: msg}}, nil
	}
	if may, err := s.mayReadLogs(ctx, "ops.logs.read", iglooParam(p.Igloo)); err != nil {
		return nil, err
	} else if !may {
		return ListPlatformLogs403JSONResponse(noLogs), nil
	}
	limit, f := pageSize(p.Limit), logFilter((*string)(p.Level), p.Q, p.Igloo)
	if p.Event != nil {
		f.Event = *p.Event
	}
	var lines []platformlog.Line
	var err error
	switch {
	case s.platformLogs == nil:
	case p.Until == nil:
		lines, err = platformlog.Source{Ring: s.platformLogs.Ring, Keep: f.Keep()}.Before(ctx, 0, limit)
	default:
		lines, err = s.platformLogs.Before(ctx, *p.Until, f, limit)
	}
	if err != nil {
		return nil, err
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
	if may, err := s.mayReadLogs(ctx, "audit.read", iglooParam(p.Igloo)); err != nil {
		return nil, err
	} else if !may {
		return ListAuditLogLines403JSONResponse(noLogs), nil
	}
	limit, f, before := pageSize(p.Limit), aboutIgloo(iglooParam(p.Igloo)), int64(0)
	f.To = p.Until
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

// ListEgressLogs is a page of the egress proxy's decisions (spec §19.5).
func (s *Server) ListEgressLogs(ctx context.Context, request ListEgressLogsRequestObject) (ListEgressLogsResponseObject, error) {
	page, bad, no, err := s.ringPage(ctx, s.egressLogs, request.Params)
	switch {
	case err != nil:
		return nil, err
	case bad != nil:
		return ListEgressLogs400JSONResponse{*bad}, nil
	case no != nil:
		return ListEgressLogs403JSONResponse(*no), nil
	}
	return ListEgressLogs200JSONResponse(page), nil
}

// ListDataLogs is a page of the data broker's answers and connections to
// data sources (spec §19.5).
func (s *Server) ListDataLogs(ctx context.Context, request ListDataLogsRequestObject) (ListDataLogsResponseObject, error) {
	page, bad, no, err := s.ringPage(ctx, s.dataLogs, ListEgressLogsParams(request.Params))
	switch {
	case err != nil:
		return nil, err
	case bad != nil:
		return ListDataLogs400JSONResponse{*bad}, nil
	case no != nil:
		return ListDataLogs403JSONResponse(*no), nil
	}
	return ListDataLogs200JSONResponse(page), nil
}

// ListEdgeLogs is a page of the requests to hosted sites (spec §19.5).
func (s *Server) ListEdgeLogs(ctx context.Context, request ListEdgeLogsRequestObject) (ListEdgeLogsResponseObject, error) {
	page, bad, no, err := s.ringPage(ctx, s.edgeLogs, ListEgressLogsParams(request.Params))
	switch {
	case err != nil:
		return nil, err
	case bad != nil:
		return ListEdgeLogs400JSONResponse{*bad}, nil
	case no != nil:
		return ListEdgeLogs403JSONResponse(*no), nil
	}
	return ListEdgeLogs200JSONResponse(page), nil
}

// ringPage is a page of a source kept only in memory, or why there is none:
// a malformed question, or logs the session may not read.
func (s *Server) ringPage(ctx context.Context, ring *platformlog.Ring, p ListEgressLogsParams) (page LogPage, bad *ErrorJSONResponse, no *Error, err error) {
	if msg := badLogQuery(p.Q, nil); msg != "" {
		return page, &ErrorJSONResponse{Error: "bad_request", Message: msg}, nil, nil
	}
	if may, err := s.mayReadLogs(ctx, "ops.logs.read", iglooParam(p.Igloo)); err != nil {
		return page, nil, nil, err
	} else if !may {
		return page, nil, &noLogs, nil
	}
	limit, keep := pageSize(p.Limit), logFilter((*string)(p.Level), p.Q, p.Igloo).Keep()
	if p.Until != nil {
		until, matches := *p.Until, keep
		keep = func(l platformlog.Line) bool { return l.TS.Before(until) && matches(l) }
	}
	var lines []platformlog.Line
	if ring != nil {
		if lines, err = (platformlog.Source{Ring: ring, Keep: keep}).Before(ctx, deref(p.Before), limit); err != nil {
			return page, nil, nil, err
		}
	}
	page.Lines = logLines(lines)
	if len(lines) == limit {
		page.NextBefore = &lines[len(lines)-1].Seq
	}
	return page, nil, nil, nil
}

var noLogs = Error{Error: "forbidden", Message: "Denied: these logs need ops.logs.read or audit.read for the whole organisation, or for the igloo's owner when you ask for one igloo's."}

// mayReadLogs says whether the session's roles let it read a source that
// needs permission: of the whole organisation, as lines name anyone, or of
// one igloo when its id is given. For one's own igloo only the whole
// organisation will do: its lines can say who is looking into it.
func (s *Server) mayReadLogs(ctx context.Context, permission, igloo string) (bool, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return false, nil
	}
	return s.sessionReadsLogs(ctx, session, permission, igloo)
}

func (s *Server) sessionReadsLogs(ctx context.Context, session identity.Session, permission, igloo string) (bool, error) {
	if igloo != "" {
		// iglooFor asks about the owner's place in the organisation and barriers.
		ig, _, may, err := s.iglooFor(ctx, session, igloo, permission)
		if err != nil || !may {
			return false, err
		}
		if ig.OwnerID.String() != session.UserID {
			return true, nil
		}
	}
	held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
	return err == nil && held.Authorize(roles.Permission(permission), roles.Resource{}).Allowed, err
}

func iglooParam(id *LogIgloo) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// aboutIgloo are the audit events done to one igloo, or every event for "".
func aboutIgloo(id string) audit.Filter {
	if id == "" {
		return audit.Filter{}
	}
	return audit.Filter{TargetType: "igloo", TargetID: id}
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

func logFilter(level, q *string, igloo *LogIgloo) platformlog.Filter {
	f := platformlog.Filter{Igloo: iglooParam(igloo)}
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
type auditTail struct {
	log *audit.Log
	of  audit.Filter
}

func (a auditTail) Last(ctx context.Context) (int64, error) {
	newest, err := a.log.Find(ctx, audit.Filter{}, 0, 1)
	if err != nil || len(newest) == 0 {
		return 0, err
	}
	return newest[0].ID, nil
}

func (a auditTail) Since(ctx context.Context, after int64, max int) ([]platformlog.Line, int64, int, error) {
	entries, err := a.log.After(ctx, a.of, after, max)
	if err != nil || len(entries) == 0 {
		return nil, after, 0, err
	}
	lines := make([]platformlog.Line, len(entries))
	for i, e := range entries {
		lines[i] = auditLine(e)
	}
	return lines, entries[len(entries)-1].ID, 0, nil
}

// liveLog is the log source behind a console's topic, nil when the session
// may not read it or this server keeps none.
func (s *Server) liveLog(ctx context.Context, session identity.Session, topic string) (live.LogSource, error) {
	topic, igloo := live.LogTopic(topic)
	permission, f := "ops.logs.read", platformlog.Filter{Igloo: igloo}
	var ring *platformlog.Ring
	switch topic {
	case "logs:platform", "logs:provisioning":
		if s.platformLogs != nil {
			ring = s.platformLogs.Ring
		}
		if topic == "logs:provisioning" {
			f.Event = platformlog.ProvisionEvents
		}
	case "logs:egress":
		ring = s.egressLogs
	case "logs:data":
		ring = s.dataLogs
	case "logs:edge":
		ring = s.edgeLogs
	case "logs:audit":
		permission = "audit.read"
	}
	may, err := s.sessionReadsLogs(ctx, session, permission, igloo)
	if err != nil || !may {
		return nil, err
	}
	switch {
	case topic == "logs:audit" && s.audit != nil:
		return auditTail{s.audit, aboutIgloo(igloo)}, nil
	case ring == nil:
		return nil, nil
	case f.Event == "" && igloo == "":
		return platformlog.Source{Ring: ring}, nil
	}
	return platformlog.Source{Ring: ring, Keep: f.Keep()}, nil
}
