package api

import (
	"context"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/mock"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

var noMockTicket = Error{Error: "not_found", Message: "There is nothing at this address."}

// ListMockTickets lists the tickets of the simulated tools (spec §30).
func (s *Server) ListMockTickets(ctx context.Context, _ ListMockTicketsRequestObject) (ListMockTicketsResponseObject, error) {
	if s.mockTickets == nil {
		return ListMockTickets404JSONResponse(noMockTicket), nil
	}
	if _, ok := currentSession(ctx); !ok {
		return ListMockTickets401JSONResponse{unauthenticated}, nil
	}
	out := []MockTicket{}
	for _, t := range slices.Backward(s.mockTickets.Tickets()) {
		row := MockTicket{Provider: TicketProvider(t.Tool), Target: t.Target, Number: t.Number, State: t.State, Fields: t.Texts(), Comments: append([]string{}, t.Comments...), Files: []string{}}
		if state := row.Fields["state"]; state != "" {
			row.State = state
		}
		for _, f := range t.Files {
			row.Files = append(row.Files, f.Name)
		}
		out = append(out, row)
	}
	return ListMockTickets200JSONResponse{Tickets: out}, nil
}

// ChangeMockTicket acts in a simulated tool as a person would, and then does
// what the tool's webhook does.
func (s *Server) ChangeMockTicket(ctx context.Context, request ChangeMockTicketRequestObject) (ChangeMockTicketResponseObject, error) {
	if s.mockTickets == nil || request.Body == nil {
		return ChangeMockTicket404JSONResponse(noMockTicket), nil
	}
	if _, ok := currentSession(ctx); !ok {
		return ChangeMockTicket401JSONResponse{unauthenticated}, nil
	}
	all := s.mockTickets.Tickets()
	i := slices.IndexFunc(all, func(t ticketing.FakeTicket) bool { return t.Number == request.Number })
	if i < 0 {
		return ChangeMockTicket404JSONResponse{Error: "not_found", Message: "There is no ticket with that number."}, nil
	}
	by := ticketing.Person{Name: "Someone at the service desk"}
	for _, p := range mock.People(identity.Microsoft) {
		if p.Code == deref(request.Body.By) {
			by = ticketing.Person{Name: p.Name, Logins: []string{p.Login}}
		}
	}
	var err error
	switch request.Body.Do {
	case ChangeMockTicketJSONBodyDoApprove:
		err = s.mockTickets.Decide(request.Number, by, "approved")
	case ChangeMockTicketJSONBodyDoReject:
		err = s.mockTickets.Decide(request.Number, by, "rejected")
	case ChangeMockTicketJSONBodyDoClose:
		err = s.mockTickets.Close(request.Number, map[bool]string{true: "closed", false: "Done"}[all[i].Tool == ticketing.ServiceNow])
	}
	if err != nil {
		return nil, err
	}
	connections, err := s.tickets.Connections(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range connections {
		if err := s.tickets.Changed(ctx, c.ID, request.Number); err != nil {
			return nil, err
		}
	}
	return ChangeMockTicket204Response{}, nil
}
