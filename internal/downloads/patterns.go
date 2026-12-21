// Package downloads is download approval (spec §16): the DLP pattern
// library, requests, their checks, approvers, decisions and links.
package downloads

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Pattern is a named regular expression of the DLP library.
type Pattern struct {
	ID, Name, Description, Regex string
	Version                      int
	UpdatedAt                    time.Time
}

// PatternDraft is a pattern as someone wants it to be.
type PatternDraft struct{ Name, Description, Regex string }

// Problem is a refusal the caller can act on.
type Problem struct {
	Code, Message, Field string
	// Blocked are the files a check refused (code blocked).
	Blocked []Blocked
}

func (p *Problem) Error() string { return "downloads: " + p.Code + ": " + p.Message }

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

var (
	errNoPattern = &Problem{Code: "not_found", Message: "There is no DLP pattern with that id."}
	slug         = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
)

// Patterns reads and changes the DLP pattern library.
type Patterns struct{ pool *store.DB }

// NewPatterns returns Patterns on pool.
func NewPatterns(pool *pgxpool.Pool) *Patterns { return &Patterns{pool: store.Route(pool)} }

// List returns every pattern by name.
func (p *Patterns) List(ctx context.Context) ([]Pattern, error) {
	rows, err := store.New(p.pool).DLPPatterns(ctx)
	if err != nil {
		return nil, fmt.Errorf("downloads: patterns: %w", err)
	}
	out := make([]Pattern, len(rows))
	for i, r := range rows {
		out[i] = patternOf(r)
	}
	return out, nil
}

// Get returns one pattern.
func (p *Patterns) Get(ctx context.Context, id string) (Pattern, error) {
	row, err := store.New(p.pool).DLPPattern(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Pattern{}, errNoPattern
	}
	if err != nil {
		return Pattern{}, fmt.Errorf("downloads: pattern: %w", err)
	}
	return patternOf(row), nil
}

// Create stores a new pattern under id.
func (p *Patterns) Create(ctx context.Context, id string, d PatternDraft) (Pattern, error) {
	if !slug.MatchString(id) {
		return Pattern{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as client-id.")
	}
	if id == "new" { // the admin page's own address
		return Pattern{}, invalid("id", "The id new is taken by the admin pages. Choose another.")
	}
	d, err := checkPattern(d)
	if err != nil {
		return Pattern{}, err
	}
	if _, err := store.New(p.pool).InsertDLPPattern(ctx, store.InsertDLPPatternParams{ID: id, Name: d.Name, Description: d.Description, Regex: d.Regex}); err != nil {
		return Pattern{}, patternWriteError(err, id, d.Name)
	}
	return p.Get(ctx, id)
}

// Change replaces a pattern with d, at the version the caller read.
func (p *Patterns) Change(ctx context.Context, id string, version int, d PatternDraft) (Pattern, error) {
	if _, err := p.Get(ctx, id); err != nil {
		return Pattern{}, err
	}
	d, err := checkPattern(d)
	if err != nil {
		return Pattern{}, err
	}
	_, err = store.New(p.pool).UpdateDLPPattern(ctx, store.UpdateDLPPatternParams{ID: id, Name: d.Name, Description: d.Description, Regex: d.Regex,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Pattern{}, &Problem{Code: "conflict", Message: "Someone else changed this pattern. Reload it and make your change again."}
	}
	if err != nil {
		return Pattern{}, patternWriteError(err, id, d.Name)
	}
	return p.Get(ctx, id)
}

// checkPattern trims d and compiles its expression. Go's regexp runs in
// linear time, so no expression can stall a scan.
func checkPattern(d PatternDraft) (PatternDraft, error) {
	d.Name, d.Description = strings.TrimSpace(d.Name), strings.TrimSpace(d.Description)
	switch {
	case d.Name == "" || len(d.Name) > 100:
		return d, invalid("name", "Give the pattern a name of up to 100 characters.")
	case len(d.Description) > 500:
		return d, invalid("description", "Keep the description to 500 characters.")
	case d.Regex == "" || len(d.Regex) > 2000:
		return d, invalid("regex", "The expression must be 1 to 2,000 characters.")
	}
	re, err := regexp.Compile(d.Regex)
	if err != nil {
		return d, invalid("regex", "The expression is not valid Go regular expression syntax: "+err.Error())
	}
	if re.MatchString("") {
		return d, invalid("regex", "The expression matches empty text, so it would match everywhere.")
	}
	return d, nil
}

func patternWriteError(err error, id, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "dlp_patterns_pkey" {
			return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already a pattern with the id %q.", id), Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a pattern named %q.", name), Field: "name"}
	}
	return fmt.Errorf("downloads: write pattern: %w", err)
}

func patternOf(r store.DlpPattern) Pattern {
	return Pattern{ID: r.ID, Name: r.Name, Description: r.Description, Regex: r.Regex, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
}
