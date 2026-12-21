package barriers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Crossing is a time-boxed crossing of a barrier between two people (spec
// §5.9). Status is pending, approved, rejected, revoked or expired.
type Crossing struct {
	ID, BarrierID, Barrier       string
	User, UserName               string // who asked to cross
	Counterpart, CounterpartName string // the person on the other side
	Reason, Status, Note         string
	Days                         int
	CreatedAt                    time.Time
	DecidedBy, DecidedByName     string
	DecidedAt, ExpiresAt         *time.Time
}

// MaxDays is the longest a crossing may run.
const MaxDays = 30

var errCrossingNotFound = &Problem{Code: "not_found", Message: "There is no crossing with that id."}

type counterpart struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

// Request asks for user to cross the barrier between them and other for
// days, for reason. The barrier is the first between them that no crossing
// in force opens; it must allow crossings.
func (s *Service) Request(ctx context.Context, user, other, reason string, days int) (Crossing, error) {
	reason = strings.TrimSpace(reason)
	if n := utf8.RuneCountInString(reason); n < 10 || n > 1000 {
		return Crossing{}, invalid("reason", "Say why the crossing is needed, in 10 to 1,000 characters.")
	}
	if days < 1 || days > MaxDays {
		return Crossing{}, invalid("days", fmt.Sprintf("A crossing runs for 1 to %d days.", MaxDays))
	}
	var u, o pgtype.UUID
	if u.Scan(user) != nil || o.Scan(other) != nil || user == other {
		return Crossing{}, invalid("counterpart", "Choose the person on the other side.")
	}
	stop, err := s.between(ctx, user, other, true)
	if err == nil && stop == nil {
		// Either nothing is between them, or crossings open all of it.
		var crossed *Stop
		if crossed, err = s.between(ctx, user, other, false); crossed != nil {
			return Crossing{}, &Problem{Code: "duplicate", Message: "A crossing between you is already in force."}
		}
	}
	if _, unknown := errors.AsType[*groups.Problem](err); unknown {
		return Crossing{}, invalid("counterpart", "Choose the person on the other side.")
	}
	if err != nil {
		return Crossing{}, err
	}
	switch {
	case stop == nil:
		return Crossing{}, &Problem{Code: "not_needed", Message: "No information barrier stands between you, so there is nothing to cross."}
	case stop.Mode == Block:
		return Crossing{}, &Problem{Code: "not_crossable", Message: fmt.Sprintf("The barrier %q blocks outright and cannot be crossed.", stop.Name)}
	}
	q := store.New(s.pool)
	var barrier pgtype.UUID
	_ = barrier.Scan(stop.BarrierID)
	open, err := q.OpenCrossing(ctx, store.OpenCrossingParams{BarrierID: barrier, A: user, B: other})
	if err != nil {
		return Crossing{}, fmt.Errorf("barriers: crossing: %w", err)
	}
	if open {
		return Crossing{}, &Problem{Code: "duplicate", Message: "A crossing between you is already waiting or in force."}
	}
	who, _ := json.Marshal(counterpart{Type: "user", ID: other}) // always marshals
	id, err := q.InsertBarrierCrossing(ctx, store.InsertBarrierCrossingParams{BarrierID: barrier, UserID: u, CounterpartJson: who,
		Reason: reason, Days: int32(days)}) //nolint:gosec // G115: 1 to 30
	if err != nil {
		return Crossing{}, fmt.Errorf("barriers: crossing: %w", err)
	}
	return s.Crossing(ctx, id.String())
}

// Crossings lists crossings newest first: every one with person empty, or
// those the person is in.
func (s *Service) Crossings(ctx context.Context, person string) ([]Crossing, error) {
	var p pgtype.UUID
	if person != "" && p.Scan(person) != nil {
		return []Crossing{}, nil
	}
	return s.crossings(ctx, store.BarrierCrossingsParams{Person: p})
}

// Crossing returns one crossing.
func (s *Service) Crossing(ctx context.Context, id string) (Crossing, error) {
	var key pgtype.UUID
	if key.Scan(id) != nil {
		return Crossing{}, errCrossingNotFound
	}
	out, err := s.crossings(ctx, store.BarrierCrossingsParams{ID: key})
	if err != nil {
		return Crossing{}, err
	}
	if len(out) == 0 {
		return Crossing{}, errCrossingNotFound
	}
	return out[0], nil
}

func (s *Service) crossings(ctx context.Context, arg store.BarrierCrossingsParams) ([]Crossing, error) {
	rows, err := store.New(s.pool).BarrierCrossings(ctx, arg)
	if err != nil {
		return nil, fmt.Errorf("barriers: crossings: %w", err)
	}
	now := time.Now()
	out := make([]Crossing, len(rows))
	for i, r := range rows {
		var who counterpart
		_ = json.Unmarshal(r.CounterpartJson, &who) // Iglu writes it
		c := Crossing{ID: r.ID.String(), BarrierID: r.BarrierID.String(), Barrier: r.BarrierName, User: r.UserID.String(), UserName: r.UserName,
			Counterpart: who.ID, CounterpartName: r.CounterpartName, Reason: r.Reason, Status: r.Status, Note: r.DecisionNote,
			Days: int(r.Days), CreatedAt: r.CreatedAt.Time, DecidedByName: r.ApprovedByName}
		if r.ApprovedBy.Valid {
			c.DecidedBy = r.ApprovedBy.String()
		}
		if r.DecidedAt.Valid {
			c.DecidedAt = &r.DecidedAt.Time
		}
		if r.ExpiresAt.Valid {
			c.ExpiresAt = &r.ExpiresAt.Time
			if c.Status == "approved" && !c.ExpiresAt.After(now) {
				c.Status = "expired"
			}
		}
		out[i] = c
	}
	return out, nil
}

// Decide approves or rejects a waiting crossing as by. Neither person in
// the crossing may decide it.
func (s *Service) Decide(ctx context.Context, id, by string, approve bool, note string) (Crossing, error) {
	c, err := s.Crossing(ctx, id)
	if err != nil {
		return Crossing{}, err
	}
	note = strings.TrimSpace(note)
	switch {
	case utf8.RuneCountInString(note) > 1000:
		return Crossing{}, invalid("note", "Keep the note to 1,000 characters.")
	case by == c.User || by == c.Counterpart:
		return Crossing{}, &Problem{Code: "own_crossing", Message: "You cannot decide a crossing you are part of."}
	case c.Status != "pending":
		return Crossing{}, &Problem{Code: "decided", Message: "This crossing has already been decided."}
	}
	status := "rejected"
	if approve {
		status = "approved"
	}
	var key, decider pgtype.UUID
	_ = key.Scan(id)
	_ = decider.Scan(by)
	n, err := store.New(s.pool).DecideBarrierCrossing(ctx, store.DecideBarrierCrossingParams{Status: status, DecidedBy: decider, Note: note, ID: key})
	if err != nil {
		return Crossing{}, fmt.Errorf("barriers: decide crossing: %w", err)
	}
	if n == 0 {
		return Crossing{}, &Problem{Code: "decided", Message: "This crossing has already been decided."}
	}
	return s.Crossing(ctx, id)
}

// Revoke ends a crossing waiting or in force.
func (s *Service) Revoke(ctx context.Context, id, note string) (Crossing, error) {
	if _, err := s.Crossing(ctx, id); err != nil {
		return Crossing{}, err
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > 1000 {
		return Crossing{}, invalid("note", "Keep the note to 1,000 characters.")
	}
	var key pgtype.UUID
	_ = key.Scan(id)
	n, err := store.New(s.pool).RevokeBarrierCrossing(ctx, store.RevokeBarrierCrossingParams{Note: note, ID: key})
	if err != nil {
		return Crossing{}, fmt.Errorf("barriers: revoke crossing: %w", err)
	}
	if n == 0 {
		return Crossing{}, &Problem{Code: "decided", Message: "This crossing has already ended."}
	}
	return s.Crossing(ctx, id)
}

// FindPerson returns the id of the person with this email address, UPN or
// sign-in name, whatever the case, or "" when there is none or several.
func (s *Service) FindPerson(ctx context.Context, login string) (string, error) {
	login = strings.ToLower(strings.TrimSpace(login))
	if login == "" {
		return "", nil
	}
	rows, err := store.New(s.pool).FindUsersByNames(ctx, []string{login})
	if err != nil {
		return "", fmt.Errorf("barriers: find person: %w", err)
	}
	if len(rows) != 1 {
		return "", nil
	}
	return rows[0].ID.String(), nil
}

// Between returns the crossing in force between a and b, whichever of them
// asked for it, or nil: what the badge on an object a crossing touches
// shows (spec §5.9).
func (s *Service) Between(ctx context.Context, a, b string) (*Crossing, error) {
	all, err := s.Crossings(ctx, a)
	if err != nil {
		return nil, err
	}
	for _, c := range all {
		if c.Status == "approved" && (c.User == b || c.Counterpart == b) {
			return &c, nil
		}
	}
	return nil, nil
}
