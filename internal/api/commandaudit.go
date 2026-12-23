package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ListCommandEvents reads the commands typed in igloos' terminals for a
// command auditor (spec §12.13). The read is audited before it is answered.
func (s *Server) ListCommandEvents(ctx context.Context, request ListCommandEventsRequestObject) (ListCommandEventsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListCommandEvents401JSONResponse{Error: "unauthenticated", Message: "Sign in first."}, nil
	}
	p := request.Params
	reason, err := url.PathUnescape(p.IgluReadReason)
	if err != nil {
		return invalidFilter("The reason is not percent-encoded."), nil
	}
	q := commandaudit.Query{From: p.From, To: time.Now(), Limit: 100, Reason: reason}
	for id, into := range map[*openapi_types.UUID]*string{p.User: &q.User, p.Igloo: &q.Igloo, p.Before: &q.Before} {
		if id != nil {
			*into = id.String()
		}
	}
	if p.To != nil {
		q.To = *p.To
	}
	if p.Limit != nil {
		q.Limit = *p.Limit
	}
	rows, err := s.commands.Read(ctx, q, audit.Event{Actor: s.auditActor(ctx, session), RequestID: RequestID(ctx)})
	var why commandaudit.Invalid
	switch {
	case errors.As(err, &why):
		return invalidFilter(why.Error()), nil
	case err != nil:
		return nil, err
	}
	out := ListCommandEvents200JSONResponse{Events: make([]CommandEvent, len(rows))}
	for i, r := range rows {
		typed := r.SessionUserID
		if !typed.Valid {
			typed = r.UserID
		}
		out.Events[i] = CommandEvent{Id: r.ID.Bytes, At: r.At.Time, IglooId: r.IglooID.Bytes, IglooName: r.IglooName, UserId: typed.Bytes, UserName: r.UserName, OwnerId: r.UserID.Bytes, OwnerName: r.OwnerName,
			Tty: r.Tty, Cwd: r.Cwd, ExitCode: int(r.ExitCode), Command: r.Command}
	}
	if len(rows) == q.Limit {
		out.NextBefore = &out.Events[len(rows)-1].Id
	}
	return out, nil
}

// ListCommandIgloos lists the igloos a command auditor can choose from.
func (s *Server) ListCommandIgloos(ctx context.Context, request ListCommandIgloosRequestObject) (ListCommandIgloosResponseObject, error) {
	user := ""
	if request.Params.User != nil {
		user = request.Params.User.String()
	}
	rows, err := s.commands.IglooList(ctx, user, deref(request.Params.Q))
	if err != nil {
		return nil, err
	}
	var out ListCommandIgloos200JSONResponse
	out.Igloos = make([]struct {
		Id        openapi_types.UUID `json:"id"`
		Name      string             `json:"name"`
		OwnerName string             `json:"owner_name"`
	}, len(rows))
	for i, r := range rows {
		out.Igloos[i].Id, out.Igloos[i].Name, out.Igloos[i].OwnerName = r.IglooID.Bytes, r.IglooName, r.OwnerName
	}
	return out, nil
}

func (r refused) VisitListCommandEventsResponse(w http.ResponseWriter) error { return r.write(w) }

func (r refused) VisitAskForCommandsResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitDecideCommandRequestResponse(w http.ResponseWriter) error { return r.write(w) }

// commandRefusal is the answer to a request for commands that cannot be made
// or decided.
func commandRefusal(err error) (refused, bool) {
	var why commandaudit.Invalid
	switch {
	case errors.As(err, &why):
		return refused{status: http.StatusUnprocessableEntity, body: Error{Error: "invalid", Message: why.Error()}}, true
	case errors.Is(err, commandaudit.ErrNotFound):
		return refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such person or request."}}, true
	case errors.Is(err, commandaudit.ErrConflict):
		return refused{status: http.StatusConflict, body: Error{Error: "conflict", Message: err.Error()}}, true
	}
	return refused{}, false
}

func commandRequestOut(r store.CommandExportsRow) CommandExportRequest {
	out := CommandExportRequest{Id: r.ID.Bytes, Subject: PersonRef{Id: r.SubjectID.Bytes, Name: r.SubjectName}, RequestedBy: PersonRef{Id: r.RequestedBy.Bytes, Name: r.RequestedByName},
		Reason: r.Reason, Status: CommandExportRequestStatusWaiting, CreatedAt: r.CreatedAt.Time, Comment: r.Comment}
	if r.DecidedByName != "" {
		out.DecidedByName = &r.DecidedByName
	}
	if !r.DecidedAt.Valid {
		return out
	}
	out.DecidedAt = &r.DecidedAt.Time
	until := r.DecidedAt.Time.Add(commandaudit.ApprovalLife)
	switch {
	case !r.Approved.Bool:
		out.Status = CommandExportRequestStatusDeclined
	case r.UsedAt.Valid:
		out.Status = CommandExportRequestStatusUsed
	case time.Now().After(until):
		out.Status = CommandExportRequestStatusExpired
	default:
		out.Status, out.ValidUntil = CommandExportRequestStatusApproved, &until
	}
	return out
}

// AskForCommands asks the command auditors to let the officer's export of a
// person's data hold what they typed (spec §21.1).
func (s *Server) AskForCommands(ctx context.Context, request AskForCommandsRequestObject) (AskForCommandsResponseObject, error) {
	session, _ := currentSession(ctx)
	person := request.User.String()
	r, err := s.commands.Ask(ctx, person, session.UserID, request.Body.Reason)
	if no, ok := commandRefusal(err); ok {
		return no, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "command_audit.export_ask", TargetType: "user", TargetID: person, Outcome: audit.Success,
		Details: map[string]any{"request": r.ID.String(), "reason": r.Reason}})
	auditors := slices.DeleteFunc(s.holders(ctx, "command_audit.read", session.UserID), func(id string) bool { return id == person })
	s.tell(ctx, auditors, notify.Notice{Kind: notify.CommandsAsked, Link: "/admin/command-audit",
		Title: r.RequestedByName + " asks for the commands of " + r.SubjectName, Body: "For an export of their personal data: " + r.Reason})
	return AskForCommands201JSONResponse(commandRequestOut(r)), nil
}

// GetCommandRequest is the officer's latest request about a person.
func (s *Server) GetCommandRequest(ctx context.Context, request GetCommandRequestRequestObject) (GetCommandRequestResponseObject, error) {
	session, _ := currentSession(ctx)
	rows, err := s.commands.Requests(ctx, request.User.String(), session.UserID)
	if err != nil {
		return nil, err
	}
	var out GetCommandRequest200JSONResponse
	if len(rows) > 0 { // one that waits is newer than any answered
		r := commandRequestOut(rows[0])
		out.Request = &r
	}
	return out, nil
}

// ListCommandRequests lists the officers' requests for the command auditors.
func (s *Server) ListCommandRequests(ctx context.Context, _ ListCommandRequestsRequestObject) (ListCommandRequestsResponseObject, error) {
	rows, err := s.commands.Requests(ctx, "", "")
	if err != nil {
		return nil, err
	}
	out := ListCommandRequests200JSONResponse{Requests: make([]CommandExportRequest, len(rows))}
	for i, r := range rows {
		out.Requests[i] = commandRequestOut(r)
	}
	return out, nil
}

// DecideCommandRequest is a command auditor's answer to an officer.
func (s *Server) DecideCommandRequest(ctx context.Context, request DecideCommandRequestRequestObject) (DecideCommandRequestResponseObject, error) {
	session, _ := currentSession(ctx)
	r, err := s.commands.Decide(ctx, request.Id.String(), session.UserID, request.Body.Approve, deref(request.Body.Comment))
	if no, ok := commandRefusal(err); ok {
		return no, nil
	}
	if err != nil {
		return nil, err
	}
	action, n := "command_audit.export_approve", notify.Notice{Kind: notify.CommandsDecided, Link: "/admin/privacy", Title: "You may export the commands of " + r.SubjectName,
		Body: session.DisplayName + " agreed. Your next export of their data holds them, if you make it within 7 days."}
	if !request.Body.Approve {
		action, n.Severity, n.Title, n.Body = "command_audit.export_decline", "warning", "The commands of "+r.SubjectName+" stay out of your export", session.DisplayName+" declined."
	}
	if r.Comment != "" {
		n.Body += " They wrote: " + r.Comment
	}
	s.record(ctx, audit.Event{Action: action, TargetType: "user", TargetID: r.SubjectID.String(), Outcome: audit.Success,
		Details: map[string]any{"request": r.ID.String(), "requested_by": r.RequestedBy.String(), "comment": r.Comment}})
	s.tell(ctx, []string{r.RequestedBy.String()}, n)
	return DecideCommandRequest200JSONResponse(commandRequestOut(r)), nil
}
