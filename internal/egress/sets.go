package egress

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Set is an egress set (§7.6): a named list of destinations policies give.
type Set struct {
	ID, Name, Description string
	Domains               []string
	Owner                 string // a user id; empty once that user is deleted
	OwnerName             string
	ReviewDue             time.Time
	Version               int
	UpdatedAt             time.Time
}

// SetDraft is a set as someone wants it to be.
type SetDraft struct {
	Name, Description string
	Domains           []string
	Owner             string
	ReviewDue         time.Time
}

// Problem is a refusal the caller can show, with the field it is about.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "egress: " + p.Code + ": " + p.Message }

var (
	errSetNotFound = &Problem{Code: "not_found", Message: "There is no egress set with that id."}
	setID          = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
)

// Sets reads and changes egress sets.
type Sets struct{ pool *store.DB }

// NewSets returns Sets on pool.
func NewSets(pool *pgxpool.Pool) *Sets { return &Sets{pool: store.Route(pool)} }

// List returns every set by name.
func (s *Sets) List(ctx context.Context) ([]Set, error) {
	rows, err := store.New(s.pool).EgressSets(ctx)
	if err != nil {
		return nil, fmt.Errorf("egress: sets: %w", err)
	}
	out := make([]Set, len(rows))
	for i, r := range rows {
		out[i] = setOf(store.EgressSetRow(r))
	}
	return out, nil
}

// Get returns one set.
func (s *Sets) Get(ctx context.Context, id string) (Set, error) {
	r, err := store.New(s.pool).EgressSet(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Set{}, errSetNotFound
	}
	if err != nil {
		return Set{}, fmt.Errorf("egress: set: %w", err)
	}
	return setOf(r), nil
}

// Create stores a new set under id.
func (s *Sets) Create(ctx context.Context, id string, d SetDraft) (Set, error) {
	if !setID.MatchString(id) {
		return Set{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as python-docs.")
	}
	p, err := checkSet(d)
	if err != nil {
		return Set{}, err
	}
	_, err = store.New(s.pool).InsertEgressSet(ctx, store.InsertEgressSetParams{ID: id, Name: p.Name, Description: p.Description,
		Domains: p.Domains, OwnerID: p.OwnerID, ReviewDueAt: p.ReviewDueAt})
	if err != nil {
		return Set{}, setWriteError(err, id, p.Name)
	}
	return s.Get(ctx, id)
}

// Change replaces a set with d, at the version the caller read.
func (s *Sets) Change(ctx context.Context, id string, version int, d SetDraft) (Set, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return Set{}, err
	}
	p, err := checkSet(d)
	if err != nil {
		return Set{}, err
	}
	_, err = store.New(s.pool).UpdateEgressSet(ctx, store.UpdateEgressSetParams{ID: id, Name: p.Name, Description: p.Description,
		Domains: p.Domains, OwnerID: p.OwnerID, ReviewDueAt: p.ReviewDueAt,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Set{}, &Problem{Code: "conflict", Message: "Someone else changed this egress set. Reload it and make your change again."}
	}
	if err != nil {
		return Set{}, setWriteError(err, id, p.Name)
	}
	return s.Get(ctx, id)
}

// Delete removes a set that no policy and no igloo names.
func (s *Sets) Delete(ctx context.Context, id string) error {
	set, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	n, err := store.New(s.pool).DeleteEgressSet(ctx, id)
	if err != nil {
		return fmt.Errorf("egress: delete set: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "in_use", Message: fmt.Sprintf("%s is named by policies or igloos. Take it out of them first.", set.Name)}
	}
	return nil
}

// Domains returns the destinations of the named sets; unknown ids add none.
func (s *Sets) Domains(ctx context.Context, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out, err := store.New(s.pool).EgressSetDomains(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("egress: set domains: %w", err)
	}
	return out, nil
}

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

// checkSet trims d and checks every field, in the order a form shows them.
func checkSet(d SetDraft) (store.InsertEgressSetParams, error) {
	p := store.InsertEgressSetParams{Name: strings.TrimSpace(d.Name), Description: strings.TrimSpace(d.Description), Domains: []string{}}
	if p.Name == "" || len(p.Name) > 100 {
		return p, invalid("name", "Give the set a name of up to 100 characters.")
	}
	if len(p.Description) > 500 {
		return p, invalid("description", "Keep the description to 500 characters.")
	}
	for _, raw := range d.Domains {
		e := strings.ToLower(strings.TrimSpace(raw))
		if !validEntry(e) {
			return p, invalid("domains", fmt.Sprintf("%q is not a domain, such as example.com, *.example.com or example.com:8443.", raw))
		}
		if !slices.Contains(p.Domains, e) {
			p.Domains = append(p.Domains, e)
		}
	}
	if len(p.Domains) == 0 {
		return p, invalid("domains", "List at least one domain.")
	}
	if d.ReviewDue.IsZero() {
		return p, invalid("review_due", "Set the date by which the set is reviewed.")
	}
	p.ReviewDueAt = pgtype.Date{Time: d.ReviewDue, Valid: true}
	if err := p.OwnerID.Scan(d.Owner); err != nil {
		return p, invalid("owner", "Choose the person who owns the set.")
	}
	return p, nil
}

// validEntry accepts a domain or a wildcard, with an optional port.
func validEntry(e string) bool {
	if host, port, ok := strings.Cut(e, ":"); ok {
		n, err := strconv.Atoi(port)
		return err == nil && n > 0 && n < 65536 && registry.ValidDomain(host)
	}
	return registry.ValidDomain(e)
}

func setWriteError(err error, id, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch {
		case pg.Code == "23505" && pg.ConstraintName == "egress_sets_pkey":
			return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already an egress set with the id %q.", id), Field: "id"}
		case pg.Code == "23505":
			return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already an egress set named %q.", name), Field: "name"}
		case pg.Code == "23503":
			return invalid("owner", "Choose the person who owns the set.")
		}
	}
	return fmt.Errorf("egress: write set: %w", err)
}

func setOf(r store.EgressSetRow) Set {
	s := Set{ID: r.ID, Name: r.Name, Description: r.Description, Domains: r.Domains, OwnerName: r.OwnerName, ReviewDue: r.ReviewDueAt.Time,
		Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
	if r.OwnerID.Valid {
		s.Owner = r.OwnerID.String()
	}
	return s
}
