package status

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// History is how far back the page shows days and past incidents.
const History = 90 * 24 * time.Hour

// Incident is an incident or a scheduled maintenance an admin posted.
type Incident struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	// Body is markdown, rendered safely on the page.
	Body       string   `json:"body"`
	Components []string `json:"components"`
	// Impact is what it does to its components while it is in force.
	Impact     State      `json:"impact"`
	StartsAt   time.Time  `json:"starts_at"`
	EndsAt     *time.Time `json:"ends_at,omitempty"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	Updates    []Update   `json:"updates"`
	Version    int        `json:"version"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// Update is a note added to an incident.
type Update struct {
	Body string    `json:"body"`
	At   time.Time `json:"at"`
}

// The kinds of post.
const (
	KindIncident    = "incident"
	KindMaintenance = "maintenance"
)

// The longest title and text a post can have.
const (
	TitleMax = 120
	BodyMax  = 10000
)

// Check validates a post as it would be stored, against the components the
// page shows, and returns the field at fault with a sentence. With nil
// components it does not judge the post's. It trims the title and sets
// maintenance's impact.
func (i *Incident) Check(components []Component) (field, problem string) {
	i.Title = strings.TrimSpace(i.Title)
	switch {
	case i.Title == "" || utf8.RuneCountInString(i.Title) > TitleMax || strings.ContainsFunc(i.Title, unicode.IsControl):
		return "title", "Give a title of one line, at most 120 characters."
	case utf8.RuneCountInString(i.Body) > BodyMax:
		return "body", "The text can be at most 10,000 characters."
	case i.Kind == KindMaintenance && i.EndsAt == nil:
		return "ends_at", "Scheduled maintenance needs an end time."
	case i.EndsAt != nil && !i.EndsAt.After(i.StartsAt):
		return "ends_at", "The end must be after the start."
	}
	if i.Kind == KindMaintenance {
		i.Impact = Maintenance
	} else if i.Impact != Degraded && i.Impact != Outage {
		return "impact", "An incident's impact is degraded or outage."
	}
	if components == nil {
		return "", ""
	}
	seen := map[string]bool{}
	for _, id := range i.Components {
		if seen[id] || !slices.ContainsFunc(components, func(c Component) bool { return c.ID == id }) {
			return "components", "Pick each affected component once, from the ones the page shows."
		}
		seen[id] = true
	}
	return "", ""
}

// InForce reports whether the post sets its components' states at now: an
// incident from its start until it is resolved, maintenance within its
// window unless it was resolved early.
func (i Incident) InForce(now time.Time) bool {
	if i.ResolvedAt != nil || now.Before(i.StartsAt) {
		return false
	}
	return i.Kind == KindIncident || i.EndsAt == nil || now.Before(*i.EndsAt)
}

// Upcoming reports whether it is maintenance that has not started.
func (i Incident) Upcoming(now time.Time) bool {
	return i.Kind == KindMaintenance && i.ResolvedAt == nil && now.Before(i.StartsAt)
}

// Day is one component's day of history.
type Day struct {
	Date time.Time
	// State is the worst state seen that day; empty when nothing was measured.
	State State
}

type jsonDay struct {
	Date  string `json:"date"`
	State State  `json:"state,omitempty"`
}

// MarshalJSON writes the day as /status.json does: a date and maybe a state.
func (d Day) MarshalJSON() ([]byte, error) {
	return json.Marshal(jsonDay{Date: d.Date.UTC().Format(time.DateOnly), State: d.State})
}

// UnmarshalJSON reads what MarshalJSON writes.
func (d *Day) UnmarshalJSON(b []byte) error {
	var j jsonDay
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	t, err := time.Parse(time.DateOnly, j.Date)
	d.Date, d.State = t, j.State
	return err
}

// ErrStale is the answer to a change made from an old version.
var ErrStale = errors.New("status: the incident changed since it was read")

// ErrNoIncident is the answer for an id that names no incident.
var ErrNoIncident = errors.New("status: no such incident")

func timestamp(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

func timeOf(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}

// Incidents returns the posts that are open or upcoming, or ended after since,
// newest start first, each with its updates.
func (s *Store) Incidents(ctx context.Context, since time.Time) ([]Incident, error) {
	q := store.New(s.pool)
	rows, err := q.StatusIncidentsSince(ctx, pgtype.Timestamptz{Time: since, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("status: %w", err)
	}
	out := make([]Incident, len(rows))
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		out[i] = Incident{ID: r.ID.String(), Kind: r.Kind, Title: r.Title, Body: r.Body, Components: r.Components, Impact: State(r.Impact),
			StartsAt: r.StartsAt.Time, EndsAt: timeOf(r.EndsAt), ResolvedAt: timeOf(r.ResolvedAt),
			CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time, Version: int(r.Version)}
		ids[i] = r.ID
	}
	return out, s.addUpdates(ctx, out, ids)
}

func (s *Store) addUpdates(ctx context.Context, out []Incident, ids []pgtype.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	updates, err := store.New(s.pool).StatusIncidentUpdates(ctx, ids)
	if err != nil {
		return fmt.Errorf("status: %w", err)
	}
	for _, u := range updates {
		at := slices.IndexFunc(out, func(i Incident) bool { return i.ID == u.IncidentID.String() })
		out[at].Updates = append(out[at].Updates, Update{Body: u.Body, At: u.CreatedAt.Time})
	}
	return nil
}

// Incident returns one post with its updates.
func (s *Store) Incident(ctx context.Context, id string) (Incident, error) {
	var uid pgtype.UUID
	if uid.Scan(id) != nil {
		return Incident{}, ErrNoIncident
	}
	r, err := store.New(s.pool).StatusIncident(ctx, uid)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Incident{}, ErrNoIncident
	case err != nil:
		return Incident{}, fmt.Errorf("status: %w", err)
	}
	out := []Incident{{ID: r.ID.String(), Kind: r.Kind, Title: r.Title, Body: r.Body, Components: r.Components, Impact: State(r.Impact),
		StartsAt: r.StartsAt.Time, EndsAt: timeOf(r.EndsAt), ResolvedAt: timeOf(r.ResolvedAt),
		CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time, Version: int(r.Version)}}
	return out[0], s.addUpdates(ctx, out, []pgtype.UUID{r.ID})
}

// CreateIncident stores a new post and returns its id. by is the admin's
// user id, or empty for one posted from the command line.
func (s *Store) CreateIncident(ctx context.Context, i Incident, by string) (string, error) {
	arg := store.InsertStatusIncidentParams{Kind: i.Kind, Title: i.Title, Body: i.Body, Components: i.Components, Impact: string(i.Impact),
		StartsAt: pgtype.Timestamptz{Time: i.StartsAt, Valid: true}, EndsAt: timestamp(i.EndsAt)}
	_ = arg.CreatedBy.Scan(by) // none when by is not an id
	if arg.Components == nil {
		arg.Components = []string{}
	}
	id, err := store.New(s.pool).InsertStatusIncident(ctx, arg)
	if err != nil {
		return "", fmt.Errorf("status: %w", err)
	}
	return id.String(), nil
}

// ChangeIncident replaces a post's fields if it is still at version, and
// adds note as an update when it is not empty, in one transaction.
func (s *Store) ChangeIncident(ctx context.Context, i Incident, version int, note, by string) error {
	var uid, author pgtype.UUID
	if uid.Scan(i.ID) != nil {
		return ErrNoIncident
	}
	_ = author.Scan(by)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		n, err := q.UpdateStatusIncident(ctx, store.UpdateStatusIncidentParams{ID: uid, ReadVersion: int32(version), //nolint:gosec // G115: versions are small counters
			Title: i.Title, Body: i.Body, Components: i.Components, Impact: string(i.Impact),
			StartsAt: pgtype.Timestamptz{Time: i.StartsAt, Valid: true}, EndsAt: timestamp(i.EndsAt), ResolvedAt: timestamp(i.ResolvedAt)})
		switch {
		case err != nil:
			return fmt.Errorf("status: %w", err)
		case n == 0:
			return ErrStale
		}
		if note == "" {
			return nil
		}
		if err := q.InsertStatusIncidentUpdate(ctx, store.InsertStatusIncidentUpdateParams{IncidentID: uid, Body: note, CreatedBy: author}); err != nil {
			return fmt.Errorf("status: %w", err)
		}
		return nil
	})
}

// Record adds one measured minute of st to each component's day, and drops
// days older than History.
//
// shortcut: every server adds its own minute, so this counts right only
// while P1 runs one server; elect one recorder when servers are added (§15.3).
func (s *Store) Record(ctx context.Context, st Status) error {
	day := pgtype.Date{Time: st.UpdatedAt.UTC().Truncate(24 * time.Hour), Valid: true}
	arg := store.AddStatusMinuteParams{Day: day}
	for _, c := range st.Components {
		arg.Components = append(arg.Components, c.ID)
		arg.Names = append(arg.Names, c.Name)
		arg.States = append(arg.States, string(c.State))
	}
	q := store.New(s.pool)
	if err := q.AddStatusMinute(ctx, arg); err != nil {
		return fmt.Errorf("status: %w", err)
	}
	if _, err := q.DeleteStatusDaysBefore(ctx, pgtype.Date{Time: day.Time.Add(-History), Valid: true}); err != nil {
		return fmt.Errorf("status: %w", err)
	}
	return nil
}

// EachMinute is a worker's pass that records what current gives once in each
// minute of the clock. The worker runs several times a minute: one that
// waited a minute after each pass would lose the time its passes take, and
// history counts lost minutes as down.
func (s *Store) EachMinute(now func() time.Time, current func(context.Context) (Status, error)) func(context.Context) error {
	var last time.Time
	return func(ctx context.Context) error {
		minute := now().Truncate(time.Minute)
		if minute.Equal(last) {
			return nil
		}
		st, err := current(ctx)
		if err != nil {
			return err
		}
		if err := s.Record(ctx, st); err != nil {
			return err
		}
		last = minute
		return nil
	}
}

// Minutes is one component's measured day.
type Minutes struct {
	Day                                    time.Time
	Minutes, Degraded, Outage, Maintenance int
}

// Days returns the measured days since since, by component id.
func (s *Store) Days(ctx context.Context, since time.Time) (map[string][]Minutes, error) {
	rows, err := store.New(s.pool).StatusDaysSince(ctx, pgtype.Date{Time: since, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("status: %w", err)
	}
	out := map[string][]Minutes{}
	for _, r := range rows {
		out[r.Component] = append(out[r.Component], Minutes{Day: r.Day.Time, Minutes: int(r.Minutes), Degraded: int(r.Degraded), Outage: int(r.Outage), Maintenance: int(r.Maintenance)})
	}
	return out, nil
}
