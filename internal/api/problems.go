package api

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/problems"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// Report a problem (spec §13.5): a person reads the diagnostics before they
// send them, and helpdesk or a ticket takes the report from there.

const helpPeople roles.Permission = "igloos.support_access"

var noProblem = &refused{status: http.StatusNotFound, body: Error{Error: "not_found", Message: "There is no such problem report."}}

func problemRefusal(err error) *refused {
	switch {
	case errors.Is(err, problems.ErrNotFound):
		return noProblem
	case errors.Is(err, problems.ErrTooMany):
		return &refused{status: http.StatusConflict, body: Error{Error: "too_many", Message: "You have 20 open reports. Wait until some of them are closed."}}
	case errors.Is(err, problems.ErrClosed):
		return &refused{status: http.StatusConflict, body: Error{Error: "closed", Message: "This report is closed already."}}
	}
	return nil
}

func (r refused) VisitStartProblemReportResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitSendProblemReportResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r refused) VisitGetProblemReportResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitCloseProblemReportResponse(w http.ResponseWriter) error { return r.write(w) }

func problemReport(r problems.Report) ProblemReport {
	out := ProblemReport{Id: mustUUID(r.ID), User: NamedRef{Id: mustUUID(r.UserID), Name: r.UserName}, IglooName: r.IglooName, Description: r.Description,
		Diagnostics: optional(r.Diagnostics), Status: ProblemReportStatus(r.Status), CreatedAt: r.CreatedAt, ClosedAt: r.ClosedAt,
		ClosedBy: optional(r.ClosedBy), ClosedNote: optional(r.ClosedNote)}
	if r.IglooID != "" {
		out.IglooId = new(mustUUID(r.IglooID))
	}
	return out
}

func problemTicket(r *ProblemReport) (openapi_types.UUID, **RequestTicket) { return r.Id, &r.Ticket }

func (s *Server) problemReports(ctx context.Context, all []problems.Report) ([]ProblemReport, error) {
	out := make([]ProblemReport, len(all)) // never null in JSON
	for i, r := range all {
		out[i] = problemReport(r)
	}
	return out, withTickets(ctx, s, ticketing.ProblemReport, out, problemTicket)
}

// ListMyProblemReports lists what the signed-in person reported.
func (s *Server) ListMyProblemReports(ctx context.Context, _ ListMyProblemReportsRequestObject) (ListMyProblemReportsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListMyProblemReports401JSONResponse{unauthenticated}, nil
	}
	mine, err := s.problems.Mine(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out, err := s.problemReports(ctx, mine)
	return ListMyProblemReports200JSONResponse{Reports: out}, err
}

// StartProblemReport gathers the diagnostics into the person's draft.
func (s *Server) StartProblemReport(ctx context.Context, request StartProblemReportRequestObject) (StartProblemReportResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return StartProblemReport401JSONResponse{unauthenticated}, nil
	}
	var about *igloos.Igloo
	if id := request.Body.IglooId; id != nil {
		if s.igloos == nil {
			return nil, errNoIgloos
		}
		ig, err := s.igloos.Get(ctx, id.String())
		if errors.Is(err, igloos.ErrNotFound) || err == nil && ig.OwnerID.String() != session.UserID {
			return StartProblemReport404JSONResponse{Error: "not_found", Message: "You have no igloo with that id."}, nil
		}
		if err != nil {
			return nil, err
		}
		about = &ig
	}
	browser := ""
	if x, ok := ctx.Value(exchangeKey{}).(exchange); ok {
		browser = truncate(x.r.UserAgent(), 512)
	}
	r, err := s.problems.Start(ctx, session.UserID, browser, s.igloos, about)
	if no := problemRefusal(err); no != nil {
		return no, nil
	}
	return StartProblemReport201JSONResponse(problemReport(r)), err
}

// SendProblemReport sends the draft, and tells helpdesk where no ticket does.
func (s *Server) SendProblemReport(ctx context.Context, request SendProblemReportRequestObject) (SendProblemReportResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return SendProblemReport401JSONResponse{unauthenticated}, nil
	}
	r, err := s.problems.Send(ctx, session.UserID, request.Report.String(), request.Body.Description)
	if errors.Is(err, problems.ErrText) {
		return SendProblemReport422JSONResponse{Error: "invalid", Message: "Describe the problem in up to 4,000 characters.", Details: &map[string]any{"field": "description"}}, nil
	}
	if no := problemRefusal(err); no != nil {
		return no, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "problem_report.send", TargetType: "problem_report", TargetID: r.ID, Outcome: audit.Success, Details: map[string]any{"igloo": r.IglooID}})
	s.tellHelpdesk(ctx, session, r)
	r.Diagnostics = "" // they have just read them
	out, err := withTicket(ctx, s, ticketing.ProblemReport, problemReport(r), problemTicket)
	return SendProblemReport200JSONResponse(out), err
}

// tellHelpdesk tells whoever may help this person, unless the report becomes a
// ticket, which has its own readers. The report is sent whatever goes wrong here.
func (s *Server) tellHelpdesk(ctx context.Context, session identity.Session, r problems.Report) {
	if s.notify == nil {
		return
	}
	ticket, err := false, error(nil)
	if s.tickets != nil {
		ticket, err = s.tickets.Makes(ctx, ticketing.ProblemReport)
	}
	if err == nil && ticket {
		return
	}
	var helpers []string
	if err == nil {
		helpers, err = s.roles.HoldersAbout(ctx, helpPeople, session.UserID, "")
	}
	if err == nil {
		helpers, err = s.sameSide(ctx, session.UserID, without(helpers, session.UserID))
	}
	if err != nil {
		slog.ErrorContext(ctx, "cannot list who to tell", "event", "notify.recipients_failed", "error", err.Error())
		return
	}
	s.tell(ctx, helpers, notify.Notice{Kind: notify.ProblemReported, Link: "/admin/problems/" + r.ID,
		Title: session.DisplayName + " reported a problem", Body: aboutProblem(r) + clipped(r.Description)})
}

func aboutProblem(r problems.Report) string {
	if r.IglooName == "" {
		return ""
	}
	return r.IglooName + ": "
}

// clipped keeps a person's text inside a notice's body.
func clipped(s string) string {
	if r := []rune(s); len(r) > 500 {
		return string(r[:500]) + "…"
	}
	return s
}

// helps answers whether the caller may help a person: whether their role
// reaches the person, and no information barrier stands between them.
func (s *Server) helps(ctx context.Context) (func(person string) (bool, error), error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	return func(person string) (bool, error) {
		if may, ok := known[person]; ok {
			return may, nil
		}
		on, err := s.roles.ResourceOf(ctx, person)
		if err != nil {
			return false, err
		}
		stop, err := s.barrierBetween(ctx, session, person)
		if err != nil {
			return false, err
		}
		known[person] = stop == nil && held.Authorize(helpPeople, on).Allowed
		return known[person], nil
	}, nil
}

// ListProblemReports lists the reports of the people the caller may help.
// shortcut: it looks through the last 1,000 in a status; page the list once a
// firm keeps more open than that.
func (s *Server) ListProblemReports(ctx context.Context, request ListProblemReportsRequestObject) (ListProblemReportsResponseObject, error) {
	all, err := s.problems.In(ctx, string(cmp.Or(deref(request.Params.Status), ListProblemReportsParamsStatusOpen)), 1000)
	if err != nil {
		return nil, err
	}
	helps, err := s.helps(ctx)
	if err != nil {
		return nil, err
	}
	reach := []problems.Report{}
	for _, r := range all {
		may, err := helps(r.UserID)
		if err != nil {
			return nil, err
		}
		if may && len(reach) < 200 {
			reach = append(reach, r)
		}
	}
	out, err := s.problemReports(ctx, reach)
	return ListProblemReports200JSONResponse{Reports: out}, err
}

// problemFor reads a report that was sent, if the caller may help its author.
func (s *Server) problemFor(ctx context.Context, id string) (problems.Report, error) {
	r, err := s.problems.Get(ctx, id)
	if err != nil {
		return r, err
	}
	helps, err := s.helps(ctx)
	if err != nil {
		return r, err
	}
	may, err := helps(r.UserID)
	if err != nil {
		return r, err
	}
	if r.Status == "draft" || !may {
		session, _ := currentSession(ctx)
		if _, err := s.barrierStop(ctx, session, r.UserID, barriers.Inspect); err != nil { // an attempt across a barrier is kept
			return r, err
		}
		return problems.Report{}, problems.ErrNotFound
	}
	return r, nil
}

// GetProblemReport reads one report, diagnostics included.
func (s *Server) GetProblemReport(ctx context.Context, request GetProblemReportRequestObject) (GetProblemReportResponseObject, error) {
	r, err := s.problemFor(ctx, request.Report.String())
	if no := problemRefusal(err); no != nil {
		return no, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "problem_report.view", TargetType: "problem_report", TargetID: r.ID, Outcome: audit.Success, Details: map[string]any{"user": r.UserID, "igloo": r.IglooID}})
	out, err := withTicket(ctx, s, ticketing.ProblemReport, problemReport(r), problemTicket)
	return GetProblemReport200JSONResponse(out), err
}

// CloseProblemReport closes a report with a note to its author.
func (s *Server) CloseProblemReport(ctx context.Context, request CloseProblemReportRequestObject) (CloseProblemReportResponseObject, error) {
	r, err := s.problemFor(ctx, request.Report.String())
	if err == nil {
		session, _ := currentSession(ctx)
		r, err = s.problems.Close(ctx, r.ID, session.UserID, deref(request.Body.Note))
	}
	if errors.Is(err, problems.ErrText) {
		return CloseProblemReport422JSONResponse{Error: "invalid", Message: "Keep the note to 1,000 characters.", Details: &map[string]any{"field": "note"}}, nil
	}
	if no := problemRefusal(err); no != nil {
		return no, nil
	}
	if err != nil {
		return nil, err
	}
	s.problemClosed(ctx, r)
	out, err := withTicket(ctx, s, ticketing.ProblemReport, problemReport(r), problemTicket)
	return CloseProblemReport200JSONResponse(out), err
}

// ProblemSolved closes a report whose ticket was closed (spec §13.5). One that
// is closed or gone needs nothing.
func (s *Server) ProblemSolved(ctx context.Context, report, ticket string) error {
	r, err := s.problems.Close(ctx, report, "", "Closed in "+ticket+".")
	if errors.Is(err, problems.ErrClosed) || errors.Is(err, problems.ErrNotFound) {
		return nil
	}
	if err == nil {
		s.problemClosed(audit.WithClient(audit.WithSource(ctx, "ticket"), ticket), r)
	}
	return err
}

func (s *Server) problemClosed(ctx context.Context, r problems.Report) {
	s.record(ctx, audit.Event{Action: "problem_report.close", TargetType: "problem_report", TargetID: r.ID, Outcome: audit.Success, Details: map[string]any{"user": r.UserID, "igloo": r.IglooID}})
	if session, ok := currentSession(ctx); ok && session.UserID == r.UserID {
		return
	}
	s.tell(ctx, []string{r.UserID}, notify.Notice{Kind: notify.ProblemClosed, Link: "/requests",
		Title: "Your problem report was closed", Body: cmp.Or(clipped(r.ClosedNote), aboutProblem(r)+clipped(r.Description))})
}
