package api

import (
	"context"
	"errors"
	"net/http"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/status"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// ListTicketConnections lists the connections to ticketing tools (spec §13.5).
func (s *Server) ListTicketConnections(ctx context.Context, _ ListTicketConnectionsRequestObject) (ListTicketConnectionsResponseObject, error) {
	all, err := s.tickets.Connections(ctx)
	if err != nil {
		return nil, err
	}
	out := ListTicketConnections200JSONResponse{Connections: make([]TicketConnection, len(all))}
	for i, c := range all {
		out.Connections[i] = ticketConnectionRow(c)
	}
	return out, nil
}

// GetTicketConnection returns one.
func (s *Server) GetTicketConnection(ctx context.Context, request GetTicketConnectionRequestObject) (GetTicketConnectionResponseObject, error) {
	c, err := s.tickets.Connection(ctx, request.Connection)
	if ref, ok := ticketRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetTicketConnection200JSONResponse(ticketConnectionRow(c)), nil
}

// CreateTicketConnection adds one.
func (s *Server) CreateTicketConnection(ctx context.Context, request CreateTicketConnectionRequestObject) (CreateTicketConnectionResponseObject, error) {
	b := request.Body
	c, err := s.tickets.CreateConnection(ctx, b.Id, string(b.Provider), ticketing.ConnectionDraft{Name: b.Name, BaseURL: b.BaseUrl, Auth: string(b.Auth),
		Username: deref(b.Username), CloudID: deref(b.CloudId), SecretRef: b.SecretRef, WebhookSecretRef: deref(b.WebhookSecretRef),
		WebhookIPs: deref(b.WebhookIps), Enabled: b.Enabled})
	if ref, ok := ticketRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, ticketConnectionEvent("ticket_integration.create", c))
	return CreateTicketConnection201JSONResponse(ticketConnectionRow(c)), nil
}

// ChangeTicketConnection replaces one.
func (s *Server) ChangeTicketConnection(ctx context.Context, request ChangeTicketConnectionRequestObject) (ChangeTicketConnectionResponseObject, error) {
	b := request.Body
	c, err := s.tickets.ChangeConnection(ctx, request.Connection, b.Version, ticketing.ConnectionDraft{Name: b.Name, BaseURL: b.BaseUrl, Auth: string(b.Auth),
		Username: deref(b.Username), CloudID: deref(b.CloudId), SecretRef: b.SecretRef, WebhookSecretRef: deref(b.WebhookSecretRef),
		WebhookIPs: deref(b.WebhookIps), Enabled: b.Enabled})
	if ref, ok := ticketRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, ticketConnectionEvent("ticket_integration.change", c))
	return ChangeTicketConnection200JSONResponse(ticketConnectionRow(c)), nil
}

// TestTicketConnection signs in to a connection's tool.
func (s *Server) TestTicketConnection(ctx context.Context, request TestTicketConnectionRequestObject) (TestTicketConnectionResponseObject, error) {
	as, err := s.tickets.Test(ctx, request.Connection)
	if ref, ok := ticketRefusal(err); ok {
		return ref, nil
	}
	out := TestTicketConnection200JSONResponse{Ok: err == nil, Message: "Signed in as " + as + "."}
	event := audit.Event{Action: "ticket_integration.test", TargetType: "ticket_integration", TargetID: request.Connection, Outcome: audit.Success}
	if f := (*ticketing.Fault)(nil); errors.As(err, &f) {
		out.Message, event.Outcome, event.Details = f.Message, audit.Failure, map[string]any{"error": f.Message}
	} else if err != nil {
		return nil, err
	}
	s.record(ctx, event)
	return out, nil
}

// ListTicketMappings lists what each kind of request becomes.
func (s *Server) ListTicketMappings(ctx context.Context, _ ListTicketMappingsRequestObject) (ListTicketMappingsResponseObject, error) {
	all, err := s.tickets.Mappings(ctx)
	if err != nil {
		return nil, err
	}
	out := ListTicketMappings200JSONResponse{Mappings: make([]TicketMapping, len(all)), Placeholders: ticketing.Placeholders()}
	for i, m := range all {
		out.Mappings[i] = ticketMappingRow(m)
	}
	return out, nil
}

// GetTicketMapping returns one kind's.
func (s *Server) GetTicketMapping(ctx context.Context, request GetTicketMappingRequestObject) (GetTicketMappingResponseObject, error) {
	m, err := s.tickets.Mapping(ctx, string(request.Kind))
	if ref, ok := ticketRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	return GetTicketMapping200JSONResponse(ticketMappingRow(m)), nil
}

// PutTicketMapping writes one kind's.
func (s *Server) PutTicketMapping(ctx context.Context, request PutTicketMappingRequestObject) (PutTicketMappingResponseObject, error) {
	b := request.Body
	m, err := s.tickets.PutMapping(ctx, ticketing.Mapping{Kind: string(request.Kind), Version: b.Version, CreateTicket: b.CreateTicket, Connection: b.Connection,
		Target: b.Target, Category: deref(b.Category), Fields: b.Fields, ApprovalSource: string(b.ApprovalSource), StateField: deref(b.StateField),
		ApprovedStates: deref(b.ApprovedStates), RejectedStates: deref(b.RejectedStates), ClosedState: deref(b.ClosedState), CloseFields: deref(b.CloseFields)})
	if ref, ok := ticketRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "ticket_mapping.change", TargetType: "ticket_mapping", TargetID: m.Kind, Outcome: audit.Success,
		Details: map[string]any{"create_ticket": m.CreateTicket, "connection": m.Connection, "target": m.Target, "approval_source": m.ApprovalSource, "version": m.Version}})
	return PutTicketMapping200JSONResponse(ticketMappingRow(m)), nil
}

// PreviewTicketMapping shows the ticket of a sample request.
func (s *Server) PreviewTicketMapping(ctx context.Context, request PreviewTicketMappingRequestObject) (PreviewTicketMappingResponseObject, error) {
	b := request.Body
	p, err := s.tickets.Preview(ctx, ticketing.Mapping{Kind: string(b.Kind), CreateTicket: b.CreateTicket, Connection: b.Connection,
		Target: b.Target, Category: deref(b.Category), Fields: b.Fields, ApprovalSource: string(b.ApprovalSource), StateField: deref(b.StateField),
		ApprovedStates: deref(b.ApprovedStates), RejectedStates: deref(b.RejectedStates), ClosedState: deref(b.ClosedState), CloseFields: deref(b.CloseFields)})
	if ref, ok := ticketRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	out := PreviewTicketMapping200JSONResponse{Connection: p.Connection.Name, Provider: TicketProvider(p.Connection.Provider), Target: p.Target, Category: p.Category, Fields: p.Fields}
	if text, ok := p.Fields["description"].(string); ok {
		out.DescriptionHtml = string(status.Markdown(text))
	}
	return out, nil
}

// ExportTicketConnection exports a connection as YAML.
func (s *Server) ExportTicketConnection(ctx context.Context, r ExportTicketConnectionRequestObject) (ExportTicketConnectionResponseObject, error) {
	return s.exportObject(ctx, "ticket_integrations", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportTicketConnectionResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ExportTicketMapping exports what one kind of request becomes as YAML.
func (s *Server) ExportTicketMapping(ctx context.Context, r ExportTicketMappingRequestObject) (ExportTicketMappingResponseObject, error) {
	return s.exportObject(ctx, "ticket_mappings", r.Slug, configio.ObjectOptions{Format: formatOf(r.Params.Format)})
}

func (a exportAnswer) VisitExportTicketMappingResponse(w http.ResponseWriter) error {
	return a.answer.write(w)
}

// ListTicketRetryQueue lists the tickets that wait for another try.
func (s *Server) ListTicketRetryQueue(ctx context.Context, _ ListTicketRetryQueueRequestObject) (ListTicketRetryQueueResponseObject, error) {
	waiting, total, err := s.tickets.RetryQueue(ctx)
	if err != nil {
		return nil, err
	}
	out := ListTicketRetryQueue200JSONResponse{Tickets: make([]WaitingTicket, len(waiting)), Total: total}
	for i, w := range waiting {
		out.Tickets[i] = WaitingTicket{Id: uuidOf(w.ID), Kind: TicketKind(w.Kind), Connection: w.Connection, ConnectionName: w.ConnectionName, Provider: TicketProvider(w.Provider),
			Number: optional(w.Number), Url: optional(w.URL), Tries: w.Tries, NextAt: w.NextAt, CreatedAt: w.CreatedAt, Error: w.Error}
	}
	return out, nil
}

// RetryTicket makes a waiting ticket's next try due now.
func (s *Server) RetryTicket(ctx context.Context, request RetryTicketRequestObject) (RetryTicketResponseObject, error) {
	err := s.tickets.Retry(ctx, request.Ticket.String())
	if ref, ok := ticketRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "ticket.retry", TargetType: "ticket", TargetID: request.Ticket.String(), Outcome: audit.Success})
	return RetryTicket202Response{}, nil
}

// withTickets gives each row the ticket of its request (spec §13.5). of says
// which request a row is, and where its ticket goes.
func withTickets[T any](ctx context.Context, s *Server, kind string, rows []T, of func(*T) (openapi_types.UUID, **RequestTicket)) error {
	if s.tickets == nil || len(rows) == 0 {
		return nil
	}
	ids := make([]string, len(rows))
	for i := range rows {
		id, _ := of(&rows[i])
		ids[i] = id.String()
	}
	tickets, err := s.tickets.Of(ctx, kind, ids...)
	if err != nil {
		return err
	}
	for i := range rows {
		if x := tickets[ids[i]]; x != nil {
			_, at := of(&rows[i])
			*at = &RequestTicket{Provider: TicketProvider(x.Provider), Number: optional(x.Number), Url: optional(x.URL), State: optional(x.State), SyncedAt: x.SyncedAt,
				Pending: x.Pending, Decides: x.Decides, Decision: (*RequestTicketDecision)(optional(x.Decision)), DecidedBy: optional(x.DecidedBy), Problem: optional(x.Problem)}
		}
	}
	return nil
}

// withTicket is withTickets for one row.
func withTicket[T any](ctx context.Context, s *Server, kind string, row T, of func(*T) (openapi_types.UUID, **RequestTicket)) (T, error) {
	one := []T{row}
	err := withTickets(ctx, s, kind, one, of)
	return one[0], err
}

func downloadTicket(r *DownloadRequest) (openapi_types.UUID, **RequestTicket) { return r.Id, &r.Ticket }
func changeTicket(r *ChangeRequest) (openapi_types.UUID, **RequestTicket)     { return r.Id, &r.Ticket }
func publishTicket(r *TemplatePublish) (openapi_types.UUID, **RequestTicket)  { return r.Id, &r.Ticket }

func ticketConnectionEvent(action string, c ticketing.Connection) audit.Event {
	return audit.Event{Action: action, TargetType: "ticket_integration", TargetID: c.ID, Outcome: audit.Success,
		Details: map[string]any{"name": c.Name, "provider": c.Provider, "base_url": c.BaseURL, "auth": c.Auth, "enabled": c.Enabled, "version": c.Version}}
}

func ticketConnectionRow(c ticketing.Connection) TicketConnection {
	ips := make([]string, len(c.WebhookIPs))
	for i, p := range c.WebhookIPs {
		ips[i] = p.String()
	}
	return TicketConnection{Id: c.ID, Provider: TicketProvider(c.Provider), Name: c.Name, BaseUrl: c.BaseURL, Auth: TicketConnectionAuth(c.Auth), Username: c.Username,
		CloudId: c.CloudID, SecretRef: c.SecretRef, WebhookSecretRef: c.WebhookSecretRef, WebhookIps: ips, Enabled: c.Enabled, Version: c.Version, UpdatedAt: c.UpdatedAt}
}

func ticketMappingRow(m ticketing.Mapping) TicketMapping {
	out := TicketMapping{Kind: TicketKind(m.Kind), CreateTicket: m.CreateTicket, Connection: m.Connection, Target: m.Target, Category: m.Category,
		Fields: m.Fields, ApprovalSource: TicketMappingApprovalSource(m.ApprovalSource), StateField: m.StateField, ApprovedStates: append([]string{}, m.ApprovedStates...),
		RejectedStates: append([]string{}, m.RejectedStates...), ClosedState: m.ClosedState, CloseFields: m.CloseFields, Version: m.Version}
	if m.Version > 0 {
		out.UpdatedAt = &m.UpdatedAt
	}
	return out
}

func ticketRefusal(err error) (refused, bool) {
	var p *ticketing.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	code := p.Code
	if code == "conflict" {
		code = "stale"
	}
	r := refused{status: packageRefusals[p.Code], body: Error{Error: code, Message: p.Message}}
	if p.Field != "" {
		r.details = map[string]any{"field": p.Field}
	}
	return r, true
}

func (r refused) VisitGetTicketConnectionResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitCreateTicketConnectionResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeTicketConnectionResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitTestTicketConnectionResponse(w http.ResponseWriter) error   { return r.write(w) }
func (r refused) VisitRetryTicketResponse(w http.ResponseWriter) error            { return r.write(w) }
func (r refused) VisitGetTicketMappingResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitPutTicketMappingResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitPreviewTicketMappingResponse(w http.ResponseWriter) error   { return r.write(w) }
