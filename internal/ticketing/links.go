package ticketing

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Shown is what a request shows of its ticket.
type Shown struct {
	Provider, Number, URL, State string
	SyncedAt                     *time.Time
	// Pending: the ticketing tool does not have it yet.
	Pending bool
	// Decides: the request is decided in the ticket only.
	Decides bool
	// Decision is the one Iglu took from the ticket, and DecidedBy who made it.
	Decision, DecidedBy string
	// Problem is what is wrong with the ticket, in words.
	Problem string
}

// Of returns the tickets of requests of a kind, by the requests' ids. Those
// without a ticket are left out.
func (s *Service) Of(ctx context.Context, kind string, ids ...string) (map[string]*Shown, error) {
	out := map[string]*Shown{}
	var of []pgtype.UUID
	for _, id := range ids {
		var u pgtype.UUID
		if u.Scan(id) == nil {
			of = append(of, u)
		}
	}
	if len(of) == 0 {
		return out, nil
	}
	rows, err := store.New(s.pool).TicketsOf(ctx, store.TicketsOfParams{Kind: kind, Ids: of})
	if err != nil {
		return nil, fmt.Errorf("ticketing: tickets of requests: %w", err)
	}
	for _, r := range rows {
		x := &Shown{Provider: r.Provider, Number: r.Number, URL: r.Url, State: r.State, Pending: r.Number == "" && r.Problem == "",
			Decides: r.Decides, Decision: r.Decision, DecidedBy: r.DecidedBy, Problem: r.Problem}
		if r.SyncedAt.Valid {
			x.SyncedAt = &r.SyncedAt.Time
		}
		out[r.ObjectID.String()] = x
	}
	return out, nil
}

// Decides says whether requests of a kind are decided in their tickets only.
func (s *Service) Decides(ctx context.Context, kind string) (bool, error) {
	m, err := s.Mapping(ctx, kind)
	if err != nil || m.ApprovalSource != InTicket {
		return false, err
	}
	return s.Makes(ctx, kind)
}

// Makes says whether requests of a kind become tickets just now.
func (s *Service) Makes(ctx context.Context, kind string) (bool, error) {
	m, err := s.Mapping(ctx, kind)
	if err != nil || !m.CreateTicket {
		return false, err
	}
	c, err := s.Connection(ctx, m.Connection)
	return c.Enabled, err
}

// For says of one kind whether requests become tickets just now, and whether
// only those decide them.
func (s *Service) For(kind string) func(ctx context.Context) (makes, decides bool, err error) {
	return func(ctx context.Context) (makes, decides bool, err error) {
		if makes, err = s.Makes(ctx, kind); err != nil || !makes {
			return false, false, err
		}
		decides, err = s.Decides(ctx, kind)
		return makes, decides, err
	}
}

// Exempt says whether changes of a kind get no ticket and are decided in Iglu
// alone: those to ticketing itself, so that a broken tool cannot keep Iglu from
// being set right (D-715). The view ticket_requests leaves the same ones out.
func Exempt(changeKind string) bool {
	return changeKind == "ticket_integration" || changeKind == "ticket_mapping"
}

// Waiting is a ticket in the retry queue: one still to be made, or one whose
// last step failed.
type Waiting struct {
	ID, Kind, ObjectID         string
	Connection, ConnectionName string
	Provider, Number, URL      string
	Tries                      int
	NextAt, CreatedAt          time.Time
	Error                      string
}

// queueShown is how much of the retry queue the page lists.
const queueShown = 200

// RetryQueue lists the tickets that wait longest, and counts them all.
func (s *Service) RetryQueue(ctx context.Context) ([]Waiting, int, error) {
	q := store.New(s.pool)
	rows, err := q.TicketRetryQueue(ctx, queueShown)
	if err != nil {
		return nil, 0, fmt.Errorf("ticketing: retry queue: %w", err)
	}
	n, err := q.TicketQueueLength(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("ticketing: retry queue: %w", err)
	}
	out := make([]Waiting, len(rows))
	for i, r := range rows {
		out[i] = Waiting{ID: r.ID.String(), Kind: r.ObjectType, ObjectID: r.ObjectID.String(), Connection: r.ConnectionID, ConnectionName: r.ConnectionName,
			Provider: r.Provider, Number: r.Number, URL: r.Url, Tries: int(r.Tries), NextAt: r.NextAt.Time, CreatedAt: r.CreatedAt.Time, Error: r.LastError}
	}
	return out, int(n), nil
}

// Retry makes a ticket's next try due now.
func (s *Service) Retry(ctx context.Context, id string) error {
	gone := &Problem{Code: "not_found", Message: "That ticket no longer waits for a try."}
	var u pgtype.UUID
	if u.Scan(id) != nil {
		return gone
	}
	n, err := store.New(s.pool).RetryTicketLink(ctx, u)
	if err != nil {
		return fmt.Errorf("ticketing: retry: %w", err)
	}
	if n == 0 {
		return gone
	}
	return nil
}
