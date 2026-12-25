package api

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/accessrequests"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/collab"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// inTicket refuses a decision in Iglu on a request that only its ticket
// decides (spec §13.5).
func (s *Server) inTicket(ctx context.Context, kind, id string) (*refused, error) {
	if s.tickets == nil {
		return nil, nil
	}
	of, err := s.tickets.Of(ctx, kind, id)
	if err != nil || of[id] == nil || !of[id].Decides {
		return nil, err
	}
	message := "This request is decided in its ticket, which Iglu is still making. Try again in a minute."
	if n := of[id].Number; n != "" {
		message = "This request is decided in its ticket " + n + "."
	}
	return &refused{status: http.StatusConflict, body: Error{Error: "decided_in_ticket", Message: message}}, nil
}

// approvalTickets says which kind of request each kind of approval is about.
var approvalTickets = map[ApprovalKind]string{
	ApprovalKindAccess: ticketing.AccessRequest, ApprovalKindData: ticketing.DataAccessRequest, ApprovalKindDownload: ticketing.DownloadRequest,
	ApprovalKindDuplicate: ticketing.DownloadRequest, ApprovalKindExport: ticketing.DownloadRequest, ApprovalKindPublish: ticketing.DownloadRequest,
	ApprovalKindTransfer: ticketing.Transfer, ApprovalKindTemplate: ticketing.TeamTemplate, ApprovalKindChange: ticketing.ChangeRequest,
	ApprovalKindCrossing: ticketing.BarrierCrossing,
}

// decidedHere leaves out what only a ticket decides. A transfer stays: whoever
// is to get the igloo can still say no.
func (s *Server) decidedHere(ctx context.Context, all []Approval) ([]Approval, error) {
	if s.tickets == nil {
		return all, nil
	}
	ids := map[string][]string{}
	for _, a := range all {
		if a.Kind != ApprovalKindTransfer {
			kind := approvalTickets[a.Kind]
			ids[kind] = append(ids[kind], a.Id.String())
		}
	}
	elsewhere := map[string]bool{}
	for kind, of := range ids {
		tickets, err := s.tickets.Of(ctx, kind, of...)
		if err != nil {
			return nil, err
		}
		for id, x := range tickets {
			elsewhere[id] = x.Decides
		}
	}
	return slices.DeleteFunc(all, func(a Approval) bool { return elsewhere[a.Id.String()] }), nil
}

// DecideByTicket applies the decision that a request's ticket holds, as the
// person who made it there (spec §13.5). It checks what the pages check, apart
// from who may decide: that is up to the ticketing tool. The people in the
// request were ruled out before.
func (s *Server) DecideByTicket(ctx context.Context, d ticketing.Decision) error {
	by := identity.Session{UserID: d.UserID, DisplayName: d.Name}
	ctx = audit.WithClient(audit.WithSource(context.WithValue(ctx, sessionKey{}, by), "ticket"), d.Ticket)
	if d.UserID != "" {
		for _, p := range d.Parties {
			stop, err := s.barrierStop(ctx, by, p, barriers.Approve)
			if err != nil {
				return err
			}
			if stop != nil {
				return &ticketing.Problem{Code: "barrier", Message: "an information barrier stands between " + d.Name + " and the person who asked, so someone else has to decide it."}
			}
		}
	}
	var no *refused
	decide := func(ctx context.Context) (err error) {
		no, err = s.applyTicket(ctx, by, d)
		return err
	}
	var err error
	switch d.Kind {
	case ticketing.AccessRequest, ticketing.DataAccessRequest, ticketing.CollabInvite, ticketing.BarrierCrossing:
		err = s.together(ctx, decide)
	default: // does more than change the database, or sees to it itself
		err = decide(ctx)
	}
	if no != nil && no.body.Error == "busy" {
		return &ticketing.Fault{Message: "The igloo is busy just now, so it is not handed over yet."}
	}
	if err != nil || no == nil {
		return err
	}
	if slices.Contains([]string{"decided", "closed", "not_found"}, no.body.Error) {
		return &ticketing.Problem{Code: "decided", Message: no.body.Message}
	}
	return &ticketing.Problem{Code: no.body.Error, Message: no.body.Message}
}

func (s *Server) applyTicket(ctx context.Context, by identity.Session, d ticketing.Decision) (*refused, error) {
	why := "" // where a rejection needs a reason, and the ticket has it
	if !d.Approve {
		why = "Rejected in " + d.Ticket + "."
	}
	refusal := func(of func(error) (refused, bool), err error) (*refused, error) {
		if r, ok := of(err); ok {
			return &r, nil
		}
		return nil, err
	}
	switch d.Kind {
	case ticketing.AccessRequest:
		r, err := s.accessRequests.Decide(ctx, d.ID, accessrequests.Decider{UserID: d.UserID, Ticket: true}, d.Approve, "")
		if err != nil {
			return refusal(accessRefusal, err)
		}
		s.accessDecided(ctx, r)
		return nil, nil
	case ticketing.DataAccessRequest:
		r, g, err := s.dataAccess.DecideByTicket(ctx, d.ID, d.UserID, d.Approve)
		if err != nil {
			return refusal(dataRequestRefusal, err)
		}
		return nil, s.dataDecided(ctx, r, g, d.Name)
	case ticketing.DownloadRequest:
		_, err := s.decideDownload(ctx, d.ID, downloads.Approver{UserID: d.UserID, Ticket: true}, d.Approve, why)
		return refusal(downloadRefusal, err)
	case ticketing.Transfer:
		o, err := s.igloos.Offer(ctx, d.ID)
		if err != nil {
			return refusal(transferRefusal, err)
		}
		if !d.Approve && igloos.HandingOver(o) { // it counts if the igloo does not get there
			return &refused{body: Error{Error: "decided", Message: o.ToName + " has accepted the igloo, which is on its way."}}, nil
		}
		if !d.Approve {
			return refusal(transferRefusal, s.igloos.DeclineOffer(ctx, o, s.adminEvent(ctx)))
		}
		ig, err := s.igloos.Get(ctx, o.TransferOffer.IglooID.String())
		if err != nil {
			return nil, err
		}
		return s.handOver(ctx, by, o, ig)
	case ticketing.ChangeRequest:
		if d.Approve {
			_, no, err := s.applyChange(ctx, d.ID, d.UserID, "")
			return no, err
		}
		_, no, err := s.rejectChange(ctx, d.ID, d.UserID, "")
		return no, err
	case ticketing.TeamTemplate:
		_, err := s.igloos.DecidePublishingByTicket(ctx, d.ID, d.Approve, why, s.adminEvent(ctx))
		return refusal(teamTemplateRefusal, err)
	case ticketing.CollabInvite:
		r, err := s.collab.Decide(ctx, d.ID, d.UserID, d.Approve)
		if errors.Is(err, collab.ErrNotFound) {
			return &refused{body: Error{Error: "decided", Message: "The invitation has been decided or taken back already."}}, nil
		}
		if err != nil {
			return nil, err
		}
		return nil, s.collabDecided(ctx, r, d.Ticket)
	case ticketing.BarrierCrossing:
		c, err := s.barriers.Decide(ctx, d.ID, d.UserID, d.Approve, "")
		if err != nil {
			return refusal(crossingRefusal, err)
		}
		decision := DecideBarrierCrossingParamsDecisionReject
		if d.Approve {
			decision = DecideBarrierCrossingParamsDecisionApprove
		}
		s.crossingDecided(ctx, c, decision, "", d.Name)
		return nil, nil
	}
	return &refused{body: Error{Error: "unknown_kind", Message: "This version of Iglu does not know what the ticket is about."}}, nil
}

func (r refused) VisitJiraWebhookResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitServiceNowWebhookResponse(w http.ResponseWriter) error { return r.write(w) }

// ticketWebhook has a ticket read at once that a webhook names, if the webhook
// is of a connection of provider's.
func (s *Server) ticketWebhook(ctx context.Context, provider string, body io.Reader, proves func(secret string, raw []byte) bool, ticket func(raw []byte) string) (*refused, error) {
	if s.tickets == nil {
		return &noWebhook, nil
	}
	raw, err := io.ReadAll(body)
	if errors.As(err, new(*http.MaxBytesError)) {
		return &tooBigWebhook, nil
	}
	if err != nil {
		return nil, err
	}
	connection, err := s.tickets.WebhookOf(ctx, provider, ClientIP(ctx), func(secret string) bool { return proves(secret, raw) })
	if p := (*ticketing.Problem)(nil); errors.As(err, &p) {
		if p.Code == "not_found" {
			return &noWebhook, nil
		}
		return &unsignedWebhook, nil
	}
	if f := (*ticketing.Fault)(nil); errors.As(err, &f) {
		slog.WarnContext(ctx, "a webhook's secret could not be read", "event", "ticketing.webhook_secret_failed", "provider", provider, "error", f.Message)
		return &noWebhookSecret, nil
	}
	if err != nil {
		return nil, err
	}
	id := ticket(raw)
	if id == "" {
		return &unreadWebhook, nil
	}
	return nil, s.tickets.Changed(ctx, connection, id)
}

// JiraWebhook takes the events of a Jira webhook. Jira signs them in the way
// WebSub does.
// https://developer.atlassian.com/cloud/jira/platform/webhooks/
func (s *Server) JiraWebhook(ctx context.Context, request JiraWebhookRequestObject) (JiraWebhookResponseObject, error) {
	no, err := s.ticketWebhook(ctx, ticketing.JiraCloud, request.Body, func(secret string, raw []byte) bool {
		return signedWith(secret, deref(request.Params.XHubSignature), raw)
	}, func(raw []byte) string {
		var event struct {
			Issue struct {
				ID string `json:"id"`
			} `json:"issue"`
		}
		_ = json.Unmarshal(raw, &event) // without an id it is refused
		return event.Issue.ID
	})
	if no != nil || err != nil {
		return no, err
	}
	return JiraWebhook202Response{}, nil
}

// ServiceNowWebhook takes what an outbound REST message of ServiceNow sends,
// as docs/admin/ticketing.md sets it up.
func (s *Server) ServiceNowWebhook(ctx context.Context, request ServiceNowWebhookRequestObject) (ServiceNowWebhookResponseObject, error) {
	no, err := s.ticketWebhook(ctx, ticketing.ServiceNow, request.Body, func(secret string, _ []byte) bool {
		return hmac.Equal([]byte(secret), []byte(deref(request.Params.XIgluWebhookSecret)))
	}, func(raw []byte) string {
		var event struct {
			ID     string `json:"sys_id"`
			Number string `json:"number"`
		}
		_ = json.Unmarshal(raw, &event) // without either it is refused
		if event.ID != "" {
			return event.ID
		}
		return event.Number
	})
	if no != nil || err != nil {
		return no, err
	}
	return ServiceNowWebhook202Response{}, nil
}
