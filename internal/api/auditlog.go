package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

var actionPrefix = regexp.MustCompile(`^[a-z_.]{1,100}$`)

// auditFilter reads the filters both audit routes share; "" problem means
// they are valid.
func auditFilter(actor *openapi_types.UUID, upn, action, targetType, targetID, outcome *string, from, to *time.Time, q *string) (audit.Filter, string) {
	f := audit.Filter{ActorUPN: deref(upn), ActionPrefix: deref(action), TargetType: deref(targetType), TargetID: deref(targetID),
		Outcome: deref(outcome), From: from, To: to, Text: deref(q)}
	if actor != nil {
		f.Actor = actor.String()
	}
	switch {
	case f.ActionPrefix != "" && !actionPrefix.MatchString(f.ActionPrefix):
		return f, "An action is lower-case letters, dots and underscores."
	case len(f.ActorUPN) > 320 || len(f.TargetType) > 50 || len(f.TargetID) > 200 || len(f.Text) > 200:
		return f, "A filter is too long."
	}
	return f, ""
}

func invalidFilter(message string) refused {
	return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: message}}
}

// ListAuditEvents searches the audit log (spec §21).
func (s *Server) ListAuditEvents(ctx context.Context, request ListAuditEventsRequestObject) (ListAuditEventsResponseObject, error) {
	p := request.Params
	f, problem := auditFilter(p.Actor, p.ActorUpn, p.Action, p.TargetType, p.TargetId, (*string)(p.Outcome), p.From, p.To, p.Q)
	limit := 50
	if p.Limit != nil {
		limit = *p.Limit
	}
	if problem == "" && (limit < 1 || limit > 200) {
		problem = "Ask for between 1 and 200 events."
	}
	if problem != "" {
		return invalidFilter(problem), nil
	}
	found, err := s.audit.Find(ctx, f, deref(p.Before), limit)
	if err != nil {
		return nil, err
	}
	out := ListAuditEvents200JSONResponse{Events: make([]AuditEvent, len(found))}
	for i, e := range found {
		if out.Events[i], err = auditEventOut(e); err != nil {
			return nil, err
		}
	}
	if len(found) == limit {
		out.NextBefore = &found[len(found)-1].ID
	}
	return out, nil
}

func auditEventOut(e audit.Entry) (AuditEvent, error) {
	out := AuditEvent{
		Id: e.ID, Ts: e.TS, Action: e.Action, TargetType: e.TargetType, TargetId: e.TargetID,
		Outcome: AuditEventOutcome(e.Outcome), RequestId: e.RequestID,
		Actor: AuditActor{Name: e.ActorName, Roles: e.Roles, Provider: e.Provider, SessionId: e.SessionID},
	}
	if out.Actor.Roles == nil {
		out.Actor.Roles = []string{}
	}
	if e.ActorUserID != "" {
		var id openapi_types.UUID
		if err := id.UnmarshalText([]byte(e.ActorUserID)); err != nil {
			return out, err
		}
		out.Actor.UserId = &id
	}
	if e.IP != "" {
		out.Actor.Ip = &e.IP
	}
	if e.UserAgent != "" {
		out.Actor.UserAgent = &e.UserAgent
	}
	return out, json.Unmarshal(e.Details, &out.Details)
}

// ExportAuditEvents streams every matching event as CSV or JSON (spec §21).
func (s *Server) ExportAuditEvents(ctx context.Context, request ExportAuditEventsRequestObject) (ExportAuditEventsResponseObject, error) {
	p := request.Params
	f, problem := auditFilter(p.Actor, p.ActorUpn, p.Action, p.TargetType, p.TargetId, (*string)(p.Outcome), p.From, p.To, p.Q)
	if problem != "" {
		return invalidFilter(problem), nil
	}
	format := string(p.Format)
	if format != "csv" && format != "json" {
		return invalidFilter("Choose csv or json."), nil
	}
	details := map[string]any{"format": format}
	for key, value := range map[string]string{"actor": f.Actor, "action": f.ActionPrefix, "target_type": f.TargetType,
		"target_id": f.TargetID, "outcome": f.Outcome, "q": f.Text} {
		if value != "" {
			details[key] = value
		}
	}
	if f.ActorUPN != "" {
		details["actor_upn"] = "given" // a UPN is personal; the filter is recorded, not its value
	}
	s.record(ctx, audit.Event{Action: "audit.export", Outcome: audit.Success, Details: details})
	return auditExport{ctx: ctx, log: s.audit, filter: f, format: format}, nil
}

// auditExport writes the export as the response streams, so it never sits
// whole in memory.
type auditExport struct {
	ctx    context.Context
	log    *audit.Log
	filter audit.Filter
	format string
}

func (x auditExport) VisitExportAuditEventsResponse(w http.ResponseWriter) error {
	name := "iglu-audit-" + time.Now().UTC().Format("20060102-150405") + "." + x.format
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	var err error
	if x.format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		err = x.csv(w)
	} else {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		err = x.json(w)
	}
	if err != nil {
		// The status is sent; a cut-short file is all that can be done.
		slog.ErrorContext(x.ctx, "audit export stopped", "event", "audit.export_stopped", "error", err.Error())
	}
	return nil
}

var csvHeader = []string{"id", "ts", "actor_user_id", "actor_name", "actor_roles", "auth_provider", "session_id", "ip", "user_agent",
	"action", "target_type", "target_id", "outcome", "request_id", "details"}

func (x auditExport) csv(w io.Writer) error {
	c := csv.NewWriter(w)
	if err := c.Write(csvHeader); err != nil {
		return err
	}
	err := x.log.Each(x.ctx, x.filter, func(e audit.Entry) error {
		row := []string{strconv.FormatInt(e.ID, 10), e.TS.UTC().Format(time.RFC3339Nano), e.ActorUserID, e.ActorName,
			strings.Join(e.Roles, ";"), e.Provider, e.SessionID, e.IP, e.UserAgent, e.Action, e.TargetType, e.TargetID,
			e.Outcome, e.RequestID, string(e.Details)}
		for i, cell := range row {
			row[i] = csvSafe(cell)
		}
		return c.Write(row)
	})
	c.Flush()
	if err != nil {
		return err
	}
	return c.Error()
}

// csvSafe keeps a spreadsheet from reading a cell as a formula.
func csvSafe(cell string) string {
	if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
		return "'" + cell
	}
	return cell
}

func (x auditExport) json(w io.Writer) error {
	if _, err := io.WriteString(w, "["); err != nil {
		return err
	}
	first := true
	err := x.log.Each(x.ctx, x.filter, func(e audit.Entry) error {
		out, err := auditEventOut(e)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		if !first {
			raw = append([]byte(","), raw...)
		}
		first = false
		_, err = w.Write(raw)
		return err
	})
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, "]\n")
	return err
}

// VerifyAuditChain checks the whole audit chain (spec §21).
func (s *Server) VerifyAuditChain(ctx context.Context, _ VerifyAuditChainRequestObject) (VerifyAuditChainResponseObject, error) {
	v, err := s.audit.Verify(ctx)
	if err != nil {
		return nil, err
	}
	out := VerifyAuditChain200JSONResponse{Ok: v.BrokenAt == 0, Checked: v.Checked}
	if v.BrokenAt != 0 {
		out.BrokenAt = &v.BrokenAt
	}
	return out, nil
}

func (r refused) VisitListAuditEventsResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitExportAuditEventsResponse(w http.ResponseWriter) error { return r.write(w) }
