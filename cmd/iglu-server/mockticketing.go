package main

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// seedMockTicketing connects the simulated ServiceNow and Jira (spec §30):
// problem reports become incidents, data requests are decided in Iglu or on
// their ticket, and team templates get an issue for the record.
func seedMockTicketing(ctx context.Context, pool *pgxpool.Pool) error {
	tickets := ticketing.New(pool, "", nil) // it only writes, so it needs no tool
	if there, err := tickets.Connections(ctx); err != nil || len(there) > 0 {
		return err
	}
	for id, c := range map[string]struct {
		provider string
		d        ticketing.ConnectionDraft
	}{
		"servicenow": {ticketing.ServiceNow, ticketing.ConnectionDraft{Name: "ServiceNow", BaseURL: "https://servicenow.firm.example", Auth: ticketing.OAuth, Username: "iglu",
			SecretRef: "ticketing-secret", WebhookSecretRef: "ticketing-webhooks", WebhookIPs: []string{"203.0.113.0/24"}, Enabled: true}},
		"jira": {ticketing.JiraCloud, ticketing.ConnectionDraft{Name: "Jira", BaseURL: "https://jira.firm.example", Auth: ticketing.Basic, Username: "iglu@firm.example",
			SecretRef: "ticketing-secret", Enabled: true}},
	} {
		if _, err := tickets.CreateConnection(ctx, id, c.provider, c.d); err != nil {
			return fmt.Errorf("mock ticketing connection %s: %w", id, err)
		}
	}
	const line, about = "{request.type}: {request.summary}", "{request.summary}\n\nReason: {request.justification}\n\nRequested by {requester.name} ({requester.upn})\nIn Iglu: {link}"
	now := map[string]string{"short_description": line, "description": about}
	for _, m := range []ticketing.Mapping{
		{Kind: ticketing.ProblemReport, Connection: "servicenow", Target: "incident", Category: "software", Fields: now, ApprovalSource: ticketing.InIglu, ClosedState: "closed"},
		{Kind: ticketing.DataAccessRequest, Connection: "servicenow", Target: "sc_request", Fields: now, ApprovalSource: ticketing.Either, StateField: "approval",
			ApprovedStates: []string{"approved"}, RejectedStates: []string{"rejected"}, ClosedState: "closed"},
		{Kind: ticketing.TeamTemplate, Connection: "jira", Target: "PLAT", Category: "Task", Fields: map[string]string{"summary": line, "description": about},
			ApprovalSource: ticketing.InIglu, ClosedState: "Done"},
	} {
		m.CreateTicket = true
		if _, err := tickets.PutMapping(ctx, m); err != nil {
			return fmt.Errorf("mock ticket mapping %s: %w", m.Kind, err)
		}
	}
	return nil
}
