package ticketing

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Decision is what someone decided about a request in its ticket (spec §13.5).
type Decision struct {
	Kind, ID string
	Approve  bool
	// UserID is who decided, or "" for someone Iglu does not know. Name is what
	// Iglu or else the ticketing tool calls them.
	UserID, Name string
	// Ticket is the ticket's number.
	Ticket string
	// Parties are the people in the request. None of them decided it.
	Parties []string
}

// decide has Iglu take what the ticket says, or answers on the ticket why it
// does not, and returns the event of either. It answers a decision once: one that Iglu refused counts again
// only after the ticket changed.
func (w *work) decide(ctx context.Context, seen sight, row store.TicketRequestRow) ([]audit.Event, error) {
	key := fmt.Sprintf("%x", sha256.Sum256(fmt.Append(nil, seen.Decision, seen.By)))
	if key == w.l.Refused {
		return nil, nil
	}
	d, no, err := w.decider(ctx, seen, row)
	if err != nil {
		return nil, err
	}
	if no == nil {
		err = w.Decide(ctx, d)
		if errors.As(err, &no) && no.Code == "decided" {
			return nil, nil // in Iglu, a moment ago
		}
		if err != nil && no == nil {
			return nil, fmt.Errorf("ticketing: take the decision of %s: %w", w.l.Number, err)
		}
	}
	outcome, details := audit.Success, map[string]any{"decision": seen.Decision}
	if no != nil {
		outcome, details["error"] = audit.Denied, no.Code
		w.l.Refused, w.l.Problem = key, "Iglu did not take this decision: "+no.Message
		w.l.Comment = joined(w.l.Comment, w.l.Problem)
	} else {
		w.l.Decision, w.l.Refused, w.l.Problem = seen.Decision, "", ""
		if d.UserID == "" {
			w.l.DecidedBy = clip(d.Name, 200)
		} else if err := w.l.DeciderID.Scan(d.UserID); err != nil {
			return nil, fmt.Errorf("ticketing: decider: %w", err)
		}
	}
	e := w.event("ticket.decide", outcome, details)
	e.Actor = audit.Actor{UserID: d.UserID, Display: d.Name}
	return []audit.Event{e}, nil
}

// decider picks whose decision it is: that of anyone who is not in the request
// themselves (separation of duties, spec §33). An approval needs someone the
// tool shows an address or a sign-in name of, as Iglu cannot otherwise tell
// them from the person who asked. When nobody's counts it says why, and names
// the last one it looked at.
func (w *work) decider(ctx context.Context, seen sight, row store.TicketRequestRow) (Decision, *Problem, error) {
	d := Decision{Kind: w.l.ObjectType, ID: w.l.ObjectID.String(), Approve: seen.Decision == Approved, Ticket: w.l.Number}
	for _, p := range row.Parties {
		d.Parties = append(d.Parties, p.String())
	}
	q := store.New(w.pool)
	parties, err := q.TicketParties(ctx, row.Parties)
	if err != nil {
		return d, nil, fmt.Errorf("ticketing: people of a request: %w", err)
	}
	no := &Problem{Code: "unknown_decider", Message: "the ticketing tool does not say who it was, with an address or a sign-in name, so Iglu cannot tell whether it was the person who asked."}
	for _, by := range seen.By {
		if len(by.Logins) == 0 {
			continue
		}
		names := make([]string, len(by.Logins))
		for i, l := range by.Logins {
			names[i] = strings.ToLower(l)
		}
		known, err := q.FindUsersByNames(ctx, names)
		if err != nil {
			return d, nil, fmt.Errorf("ticketing: find who decided: %w", err)
		}
		d.UserID, d.Name = "", by.Name
		if len(known) > 0 {
			d.UserID, d.Name = known[0].ID.String(), known[0].DisplayName
		}
		// Someone Iglu does not know may be the requester under another
		// address: a name they share is enough to ask for someone else.
		part := slices.ContainsFunc(parties, func(name string) bool { return len(known) == 0 && sameName(name, by.Name) }) ||
			slices.ContainsFunc(known, func(u store.FindUsersByNamesRow) bool { return slices.Contains(row.Parties, u.ID) })
		switch {
		case part:
			no = &Problem{Code: "own_request", Message: d.Name + " is part of the request, so someone else has to decide it."}
		case slices.ContainsFunc(known, func(u store.FindUsersByNamesRow) bool { return u.Status != "active" }):
			no = &Problem{Code: "suspended", Message: "the Iglu account of " + d.Name + " is suspended, so someone else has to decide it."}
		default:
			return d, nil, nil
		}
	}
	if !d.Approve && no.Code == "unknown_decider" {
		if len(seen.By) > 0 {
			d.Name = seen.By[0].Name
		}
		return d, nil, nil
	}
	return d, no, nil
}

func sameName(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// Changed makes the next look at a ticket due now, because its tool says that
// it changed, and wakes the worker. ticket is its id there or its number. What
// the tool says about it is not believed: Iglu looks itself.
func (s *Service) Changed(ctx context.Context, connection, ticket string) error {
	if err := store.New(s.pool).TicketChanged(ctx, store.TicketChangedParams{ConnectionID: connection, Ticket: ticket}); err != nil {
		return fmt.Errorf("ticketing: a ticket changed: %w", err)
	}
	return nil
}

// WebhookOf says which connection a webhook of a provider's comes from. proves
// says whether the webhook knows a connection's secret, and from is the address
// it comes from.
func (s *Service) WebhookOf(ctx context.Context, provider string, from netip.Addr, proves func(secret string) bool) (string, error) {
	all, err := s.Connections(ctx)
	if err != nil {
		return "", err
	}
	no := &Problem{Code: "not_found", Message: "There is nothing at this address."}
	var unread error
	for _, c := range all {
		if !c.Enabled || c.WebhookSecretRef == "" || (c.Provider == ServiceNow) != (provider == ServiceNow) {
			continue
		}
		no = &Problem{Code: "forbidden", Message: "The webhook's secret is not the one Iglu has, or it comes from an address that is not listed."}
		if len(c.WebhookIPs) > 0 && !slices.ContainsFunc(c.WebhookIPs, func(p netip.Prefix) bool { return p.Contains(from.Unmap()) }) {
			continue
		}
		secret, err := s.secret(ctx, c.WebhookSecretRef)
		if err != nil {
			unread = err
		} else if proves(secret) {
			return c.ID, nil
		}
	}
	if unread != nil {
		return "", unread
	}
	return "", no
}
