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

// Crossing is a time-boxed crossing of a barrier between two people, or by
// one to a resource of the other's (spec §5.9). Status is pending, approved,
// rejected, revoked or expired.
type Crossing struct {
	ID, BarrierID, Barrier       string
	User, UserName               string   // who asked to cross
	Counterpart, CounterpartName string   // the person on the other side
	Resource                     Resource // the one thing of theirs it opens; zero for a crossing between the two
	ResourceName                 string   // "" once the resource is gone
	Reason, Status, Note         string
	Days                         int
	CreatedAt                    time.Time
	DecidedBy, DecidedByName     string
	DecidedAt, ExpiresAt         *time.Time
}

// MaxDays is the longest a crossing may run.
const MaxDays = 30

var errCrossingNotFound = &Problem{Code: "not_found", Message: "There is no crossing with that id."}

// counterpart is counterpart_json: {"type":"user","id"} or
// {"type":"resource","kind","id","owner"}.
type counterpart struct {
	Type  string `json:"type"`
	Kind  string `json:"kind,omitempty"`
	ID    string `json:"id"`
	Owner string `json:"owner,omitempty"`
}

// Request asks for user to cross the barrier between them and other for
// days, for reason; with on, only to reach that resource of other's. The
// barrier is the first between them with no crossing in force or waiting, so
// several barriers can be asked for at once; it must allow crossings.
func (s *Service) Request(ctx context.Context, user, other, reason string, days int, on ...Resource) (Crossing, error) {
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
	q := store.New(s.pool)
	target, resource := counterpart{Type: "user", ID: other}, ""
	if len(on) > 0 {
		target, resource = counterpart{Type: "resource", Kind: on[0].Kind, ID: on[0].ID, Owner: other}, on[0].key()
	}
	stop, err := s.between(ctx, user, other, func(b pgtype.UUID) (bool, error) {
		if open, err := q.ActiveCrossing(ctx, store.ActiveCrossingParams{BarrierID: b, A: user, B: other, Resources: keys(on)}); err != nil || open {
			return open, err
		}
		return q.OpenCrossing(ctx, store.OpenCrossingParams{BarrierID: b, A: user, B: other, Resource: resource})
	})
	if err == nil && stop == nil {
		// Either nothing is between them, or every barrier has its crossing.
		var crossed *Stop
		if crossed, err = s.between(ctx, user, other, nil); crossed != nil {
			return Crossing{}, &Problem{Code: "duplicate", Message: "A crossing between you is already waiting or in force."}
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
	var barrier pgtype.UUID
	_ = barrier.Scan(stop.BarrierID)
	who, _ := json.Marshal(target) // always marshals
	id, err := q.InsertBarrierCrossing(ctx, store.InsertBarrierCrossingParams{BarrierID: barrier, UserID: u, CounterpartJson: who,
		Reason: reason, Days: int32(days)}) //nolint:gosec // G115: 1 to 30
	if err != nil {
		return Crossing{}, fmt.Errorf("barriers: crossing: %w", err)
	}
	return s.Crossing(ctx, id.String())
}

// Crossings lists at most 500 crossings, those that wait for a decision first
// and then the newest: of everyone with person empty, or those the person is in.
func (s *Service) Crossings(ctx context.Context, person string) ([]Crossing, error) {
	var p pgtype.UUID
	if person != "" && p.Scan(person) != nil {
		return []Crossing{}, nil
	}
	return s.crossings(ctx, store.BarrierCrossingsParams{Person: p, AtMost: pgtype.Int4{Int32: 500, Valid: true}})
}

// Register is every crossing there is, for the download.
func (s *Service) Register(ctx context.Context) ([]Crossing, error) {
	return s.crossings(ctx, store.BarrierCrossingsParams{})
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
		if who.Type == "resource" {
			c.Counterpart, c.Resource, c.ResourceName = who.Owner, Resource{who.Kind, who.ID}, r.ResourceName
		}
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
// asked for it, or to on, or nil: what the badge on an object a crossing
// touches shows (spec §5.9).
func (s *Service) Between(ctx context.Context, a, b string, on Resource) (*Crossing, error) {
	all, err := s.Crossings(ctx, a)
	if err != nil {
		return nil, err
	}
	for _, c := range all {
		if c.Status == "approved" && (c.User == b || c.Counterpart == b) && (c.Resource == Resource{} || c.Resource == on) {
			return &c, nil
		}
	}
	return nil, nil
}
