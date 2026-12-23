package ticketing

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// PassEvery is how often the tickets that are due are tended.
	PassEvery = 10 * time.Second
	// lookEvery is how often a ticket that decides is read (spec §13.5),
	// lookSeldom one that is only shown.
	lookEvery  = 2 * time.Minute
	lookSeldom = time.Hour
	// lease is how long a server has for one ticket, longer than all the calls
	// that it can take.
	lease = 5 * time.Minute
	// The waits between tries double from firstRetry to lastRetry, and never
	// end: a request must reach the tool once it is back.
	firstRetry = 30 * time.Second
	lastRetry  = 10 * time.Minute
)

// Pass notes a ticket for every request that needs one, and does what is due
// for each connection: makes tickets, reads them and closes them. One
// connection that is down holds up no other.
func (s *Service) Pass(ctx context.Context) error {
	q := store.New(s.pool)
	if err := q.DropUnmadeTicketLinks(ctx); err != nil {
		return fmt.Errorf("ticketing: forget the tickets nobody will make: %w", err)
	}
	if err := q.SweepTicketLinks(ctx); err != nil {
		return fmt.Errorf("ticketing: note the tickets to make: %w", err)
	}
	if err := q.WakeTicketLinks(ctx); err != nil {
		return fmt.Errorf("ticketing: find the finished requests: %w", err)
	}
	connections, err := s.Connections(ctx)
	if err != nil {
		return err
	}
	all, err := s.Mappings(ctx)
	if err != nil {
		return err
	}
	mappings := map[string]Mapping{}
	for _, m := range all {
		mappings[m.Kind] = m
	}
	errs := make([]error, len(connections))
	var running sync.WaitGroup
	for i, c := range connections {
		if c.Enabled {
			running.Go(func() { errs[i] = s.tend(ctx, c, mappings) })
		}
	}
	running.Wait()
	return errors.Join(errs...)
}

// tend does what is due for one connection, one ticket after the other.
// shortcut: at some calls of a second or less each this is far quicker than
// people ask; run several at once if a connection ever falls behind.
func (s *Service) tend(ctx context.Context, c Connection, mappings map[string]Mapping) error {
	q := store.New(s.pool)
	for ctx.Err() == nil {
		now := s.Now()
		l, err := q.ClaimTicketLink(ctx, store.ClaimTicketLinkParams{ConnectionID: c.ID, Now: at(now), Lease: at(now.Add(lease))})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("ticketing: claim a ticket: %w", err)
		}
		m := mappings[l.ObjectType]
		if !m.CreateTicket || m.Connection != c.ID {
			m = Mapping{Kind: l.ObjectType} // it is mapped elsewhere or nowhere by now
		}
		w := &work{Service: s, tool: s.tool(c), c: c, m: m, l: l}
		err = w.advance(ctx)
		var f *Fault
		if errors.As(err, &f) {
			err = w.failed(ctx, f)
		}
		if err != nil || f != nil && f.Down {
			return err
		}
	}
	return nil
}

func at(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// work is one ticket being tended.
type work struct {
	*Service
	tool tool
	c    Connection
	m    Mapping // without a connection when the ticket's is not the mapping's
	l    store.TicketLink
}

func (w *work) ticket() Ticket {
	return Ticket{ID: w.l.TicketID, Number: w.l.Number, URL: w.l.Url, Target: w.l.Target}
}

// advance takes a ticket as far as it can go now. What is done is kept after
// each step, so that a later failure repeats none of it.
func (w *work) advance(ctx context.Context) error {
	r, row, err := w.request(ctx, w.l.ObjectType, w.l.ObjectID)
	if err != nil {
		return err
	}
	if w.l.TicketID == "" {
		if err := w.create(ctx, r, w.m.Connection != "" && (row.Open || row.Settled)); err != nil || w.l.TicketID == "" {
			return err
		}
	}
	if w.l.ObjectType == ProblemReport && !w.l.Attached {
		if err := w.attach(ctx); err != nil {
			return w.orGone(ctx, err)
		}
	}
	if !row.Open && !w.l.Closing {
		words := outcome(r)
		if w.l.Decision != "" {
			words = "Iglu took this decision: " + w.l.Decision + "."
		}
		w.l.Closing, w.l.Comment = true, joined(w.l.Comment, words)
	}
	if w.l.Comment != "" {
		if err := w.tool.comment(ctx, w.c, w.ticket(), w.l.Comment); err != nil {
			return w.orGone(ctx, err)
		}
		w.l.Comment = ""
		if err := w.keep(ctx); err != nil {
			return err
		}
	}
	if w.l.Closing {
		return w.finish(ctx, r)
	}
	return w.look(ctx, row)
}

// attach gives the ticket of a problem report its diagnostics, just as the
// person who sent them saw them.
func (w *work) attach(ctx context.Context) error {
	text, err := store.New(w.pool).ProblemDiagnostics(ctx, w.l.ObjectID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("ticketing: read the diagnostics: %w", err)
	}
	if text != "" {
		if err := w.tool.attach(ctx, w.c, w.ticket(), "iglu-diagnostics.txt", "text/plain", []byte(text)); err != nil {
			return err
		}
	}
	w.l.Attached = true
	return w.keep(ctx)
}

func joined(a, b string) string {
	if a == "" {
		return b
	}
	return a + "\n\n" + b
}

// outcome tells the ticket how its request ended.
func outcome(r Request) string {
	words := r.Outcome + " in Iglu"
	if r.DecidedBy != "" {
		words += " by " + r.DecidedBy
	}
	words += "."
	if r.Comment != "" {
		words += " " + r.Comment
	}
	return words
}

// create makes the ticket, or forgets it when nobody needs one any more.
func (w *work) create(ctx context.Context, r Request, needed bool) error {
	key := w.l.ID.String()
	var t Ticket
	var ok bool
	var err error
	if w.l.Tries > 1 && w.m.Connection != "" { // an earlier try may have made it without Iglu hearing of it
		if t, ok, err = w.tool.find(ctx, w.c, w.m.Target, key); err != nil {
			return err
		}
	}
	if !ok && !needed {
		if err := store.New(w.pool).DropTicketLink(ctx, w.l.ID); err != nil {
			return fmt.Errorf("ticketing: drop a ticket nobody needs: %w", err)
		}
		return nil
	}
	if !ok {
		if t, err = w.tool.create(ctx, w.c, w.m.Target, w.m.Category, key, fill(w.m.Fields, r)); err != nil {
			return err
		}
	}
	w.l.TicketID, w.l.Number, w.l.Url, w.l.Target = t.ID, t.Number, t.URL, t.Target
	return w.keep(ctx, w.event("ticket.create", audit.Success, nil))
}

// look reads the ticket's state, and takes its decision where the ticket may
// decide.
func (w *work) look(ctx context.Context, row store.TicketRequestRow) error {
	seen, err := w.tool.look(ctx, w.c, w.ticket(), w.m)
	if err != nil {
		return w.orGone(ctx, err)
	}
	var events []audit.Event
	if was := w.l.State; was != "" && was != seen.State {
		events = append(events, w.event("ticket.sync", audit.Success, map[string]any{"from": was, "to": clip(seen.State, 100)}))
	}
	w.l.State, w.l.SyncedAt = clip(seen.State, 100), at(w.Now())
	mayDecide := cmp.Or(w.m.ApprovalSource, InIglu) != InIglu && w.l.Decision == ""
	next := lookSeldom
	if mayDecide || w.l.ObjectType == ProblemReport {
		next = lookEvery
	}
	if w.l.ObjectType == ProblemReport && seen.Closed {
		if err := w.Solved(ctx, w.l.ObjectID.String(), w.l.Number); err != nil {
			return fmt.Errorf("ticketing: close a problem report: %w", err)
		}
		w.l.Closing, w.l.DoneAt = true, at(w.Now())
	}
	switch {
	case !mayDecide:
	case seen.Decision == "":
		w.l.Refused = ""
	default:
		more, err := w.decide(ctx, seen, row)
		if err != nil {
			return err
		}
		if len(more) > 0 {
			next = 0 // go on at once
		}
		events = append(events, more...)
	}
	w.rest(next) // only now: a decision that cannot be taken yet is one more try
	return w.keep(ctx, events...)
}

// finish closes the ticket of a request that is over.
func (w *work) finish(ctx context.Context, r Request) error {
	if w.m.ClosedState != "" {
		if err := w.tool.finish(ctx, w.c, w.ticket(), w.m.ClosedState, fill(w.m.CloseFields, r)); err != nil {
			return w.orGone(ctx, err)
		}
	}
	// Only to show it: the ticket is as it should be, whatever this says.
	if seen, err := w.tool.look(ctx, w.c, w.ticket(), Mapping{}); err == nil {
		w.l.State, w.l.SyncedAt = clip(seen.State, 100), at(w.Now())
	}
	w.rest(0)
	w.l.DoneAt = at(w.Now())
	return w.keep(ctx, w.event("ticket.close", audit.Success, map[string]any{"outcome": r.Outcome}))
}

// orGone ends the work on a ticket that its tool no longer has, and leaves the
// request to Iglu. Any other error stays what it is, and so does one of a wrong
// address, where nothing is found.
func (w *work) orGone(ctx context.Context, err error) error {
	if !missing(err) {
		return err
	}
	if _, err := w.tool.test(ctx, w.c); err != nil {
		return err
	}
	w.l.Problem = "The ticketing tool no longer has this ticket, or Iglu may not see it. The request is decided in Iglu."
	w.rest(0)
	w.l.DoneAt = at(w.Now())
	return w.keep(ctx, w.event("ticket.fail", audit.Failure, map[string]any{"error": "gone"}))
}

// rest puts the next look off, after everything went well.
func (w *work) rest(d time.Duration) {
	w.l.Tries, w.l.LastError, w.l.NextAt = 0, "", at(w.Now().Add(d))
}

// failed puts the next try off, and tells the audit log of the first failure
// in a row.
func (w *work) failed(ctx context.Context, f *Fault) error {
	var events []audit.Event
	if w.l.LastError == "" {
		events = append(events, w.event("ticket.fail", audit.Failure, map[string]any{"status": f.Status}))
	}
	w.l.LastError = f.Message
	w.l.NextAt = at(w.Now().Add(min(firstRetry<<min(w.l.Tries-1, 10), lastRetry)))
	return w.keep(ctx, events...)
}

func (w *work) event(action, outcome string, more map[string]any) audit.Event {
	details := map[string]any{"object_type": w.l.ObjectType, "object_id": w.l.ObjectID.String(), "connection": w.c.ID, "ticket": w.l.Number}
	for k, v := range more {
		details[k] = v
	}
	return audit.Event{Action: action, TargetType: "ticket", TargetID: w.l.ID.String(), Outcome: outcome, Details: details}
}

// keep writes how far the ticket is, and events with it.
func (w *work) keep(ctx context.Context, events ...audit.Event) error {
	l := w.l
	err := pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		if err := store.New(tx).SaveTicketLink(ctx, store.SaveTicketLinkParams{Target: l.Target, TicketID: l.TicketID, Number: l.Number, Url: l.Url, State: l.State,
			SyncedAt: l.SyncedAt, Attached: l.Attached, Comment: l.Comment, Closing: l.Closing, Decision: l.Decision, DeciderID: l.DeciderID, DecidedBy: l.DecidedBy, Refused: l.Refused,
			Problem: l.Problem, Tries: l.Tries, NextAt: l.NextAt, LastError: l.LastError, DoneAt: l.DoneAt, ID: l.ID}); err != nil {
			return err
		}
		return w.Audit.Record(ctx, tx, events...)
	})
	if err != nil {
		return fmt.Errorf("ticketing: keep a ticket: %w", err)
	}
	return nil
}
