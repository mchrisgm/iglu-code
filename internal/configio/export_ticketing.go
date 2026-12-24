package configio

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// TicketIntegrationFile is a connection to a ticketing tool (spec §13.5), its
// secrets by their names in the secrets store only.
type TicketIntegrationFile struct {
	ID               string   `json:"id" yaml:"id"`
	Provider         string   `json:"provider" yaml:"provider"`
	Name             string   `json:"name" yaml:"name"`
	BaseURL          string   `json:"base_url" yaml:"base_url"`
	Auth             string   `json:"auth" yaml:"auth"`
	Username         string   `json:"username,omitempty" yaml:"username,omitempty"`
	CloudID          string   `json:"cloud_id,omitempty" yaml:"cloud_id,omitempty"`
	SecretRef        string   `json:"secret_ref" yaml:"secret_ref"`
	WebhookSecretRef string   `json:"webhook_secret_ref,omitempty" yaml:"webhook_secret_ref,omitempty"`
	WebhookIPs       []string `json:"webhook_ips,omitempty" yaml:"webhook_ips,omitempty"`
	Enabled          bool     `json:"enabled" yaml:"enabled"`
}

// TicketMappingFile is what one kind of request becomes in a ticketing tool.
type TicketMappingFile struct {
	Kind           string            `json:"kind" yaml:"kind"`
	CreateTicket   bool              `json:"create_ticket" yaml:"create_ticket"`
	Connection     string            `json:"connection" yaml:"connection"`
	Target         string            `json:"target" yaml:"target"`
	Category       string            `json:"category,omitempty" yaml:"category,omitempty"`
	Fields         map[string]string `json:"fields" yaml:"fields"`
	ApprovalSource string            `json:"approval_source" yaml:"approval_source"`
	StateField     string            `json:"state_field,omitempty" yaml:"state_field,omitempty"`
	ApprovedStates []string          `json:"approved_states,omitempty" yaml:"approved_states,omitempty"`
	RejectedStates []string          `json:"rejected_states,omitempty" yaml:"rejected_states,omitempty"`
	ClosedState    string            `json:"closed_state,omitempty" yaml:"closed_state,omitempty"`
	CloseFields    map[string]string `json:"close_fields,omitempty" yaml:"close_fields,omitempty"`
}

func (e *Exporter) ticketConnectionFiles(ctx context.Context, only string) ([]file, error) {
	list, err := ticketing.New(e.Pool, "", nil).Connections(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]file, 0, len(list))
	for _, c := range list {
		if only != "" && c.ID != only {
			continue
		}
		f := &TicketIntegrationFile{ID: c.ID, Provider: c.Provider, Name: c.Name, BaseURL: c.BaseURL, Auth: c.Auth, Username: c.Username, CloudID: c.CloudID,
			SecretRef: c.SecretRef, WebhookSecretRef: c.WebhookSecretRef, Enabled: c.Enabled}
		for _, p := range c.WebhookIPs {
			f.WebhookIPs = append(f.WebhookIPs, p.String())
		}
		out = append(out, file{kind: "ticket_integrations", path: "ticket-integrations/" + c.ID, object: f})
	}
	return out, nil
}

// ticketMappingFiles are the mappings somebody has written; the kinds without
// one make no tickets.
func (e *Exporter) ticketMappingFiles(ctx context.Context, only string) ([]file, error) {
	list, err := ticketing.New(e.Pool, "", nil).Mappings(ctx)
	if err != nil {
		return nil, err
	}
	var out []file
	for _, m := range list {
		if m.Version == 0 || only != "" && m.Kind != only {
			continue
		}
		out = append(out, file{kind: "ticket_mappings", path: "ticket-mappings/" + m.Kind, object: &TicketMappingFile{Kind: m.Kind, CreateTicket: m.CreateTicket,
			Connection: m.Connection, Target: m.Target, Category: m.Category, Fields: m.Fields, ApprovalSource: m.ApprovalSource, StateField: m.StateField,
			ApprovedStates: m.ApprovedStates, RejectedStates: m.RejectedStates, ClosedState: m.ClosedState, CloseFields: m.CloseFields}})
	}
	return out, nil
}
