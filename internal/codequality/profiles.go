package codequality

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Default is the firm default profile, which policies get when they name none.
const Default = "firm"

// Profile is a code-quality profile (spec §12.21).
type Profile struct {
	ID, Name, Description string
	// Hooks are catalogue ids (Hooks); they run in catalogue order.
	Hooks []string
	// MaxFileKB is the large-file guard's limit.
	MaxFileKB            int
	RuffTOML, Prettierrc string
	Version              int
	UpdatedAt            time.Time
}

// Draft is a profile as someone wants it to be.
type Draft struct {
	Name, Description    string
	Hooks                []string
	MaxFileKB            int
	RuffTOML, Prettierrc string
}

// Problem is a refusal the caller can act on.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "codequality: " + p.Code + ": " + p.Message }

func invalid(field, message string) *Problem {
	return &Problem{Code: "invalid", Message: message, Field: field}
}

var (
	errNotFound = &Problem{Code: "not_found", Message: "There is no code-quality profile with that id."}
	slug        = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
)

// Profiles reads and changes code-quality profiles.
type Profiles struct{ pool *store.DB }

// NewProfiles returns Profiles on pool.
func NewProfiles(pool *pgxpool.Pool) *Profiles { return &Profiles{pool: store.Route(pool)} }

// List returns every profile by name.
func (p *Profiles) List(ctx context.Context) ([]Profile, error) {
	rows, err := store.New(p.pool).CodeQualityProfiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("codequality: profiles: %w", err)
	}
	out := make([]Profile, len(rows))
	for i, r := range rows {
		out[i] = profileOf(r)
	}
	return out, nil
}

// Get returns one profile; an empty id is the firm default.
func (p *Profiles) Get(ctx context.Context, id string) (Profile, error) {
	if id == "" {
		id = Default
	}
	row, err := store.New(p.pool).CodeQualityProfile(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, errNotFound
	}
	if err != nil {
		return Profile{}, fmt.Errorf("codequality: profile: %w", err)
	}
	return profileOf(row), nil
}

// Create stores a new profile under id.
func (p *Profiles) Create(ctx context.Context, id string, d Draft) (Profile, error) {
	if !slug.MatchString(id) {
		return Profile{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as data-science.")
	}
	if id == "new" || id == "report" { // the admin pages' own addresses
		return Profile{}, invalid("id", "The id "+id+" is taken by the admin pages. Choose another.")
	}
	params, err := check(d)
	if err != nil {
		return Profile{}, err
	}
	params.ID = id
	if _, err := store.New(p.pool).InsertCodeQualityProfile(ctx, params); err != nil {
		return Profile{}, writeError(err, id, params.Name)
	}
	return p.Get(ctx, id)
}

// Change replaces a profile with d, at the version the caller read.
func (p *Profiles) Change(ctx context.Context, id string, version int, d Draft) (Profile, error) {
	if _, err := p.Get(ctx, id); err != nil {
		return Profile{}, err
	}
	params, err := check(d)
	if err != nil {
		return Profile{}, err
	}
	_, err = store.New(p.pool).UpdateCodeQualityProfile(ctx, store.UpdateCodeQualityProfileParams{ID: id, Name: params.Name,
		Description: params.Description, Hooks: params.Hooks, MaxFileKb: params.MaxFileKb, RuffToml: params.RuffToml,
		Prettierrc: params.Prettierrc, Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Profile{}, &Problem{Code: "conflict", Message: "Someone else changed this profile. Reload it and make your change again."}
	}
	if err != nil {
		return Profile{}, writeError(err, id, params.Name)
	}
	return p.Get(ctx, id)
}

// check trims d and checks what it can. ruff reads ruff.toml itself, in the
// igloo, and reports a broken one there.
// shortcut: ruff.toml is checked for size and text only, not as TOML (no TOML parser in the module); parse it here if broken configs reach igloos.
func check(d Draft) (store.InsertCodeQualityProfileParams, error) {
	params := store.InsertCodeQualityProfileParams{Name: strings.TrimSpace(d.Name), Description: strings.TrimSpace(d.Description),
		RuffToml: d.RuffTOML, Prettierrc: d.Prettierrc}
	if params.Name == "" || len(params.Name) > 100 {
		return params, invalid("name", "Give the profile a name of up to 100 characters.")
	}
	if len(params.Description) > 500 {
		return params, invalid("description", "Keep the description to 500 characters.")
	}
	ids := HookIDs()
	params.Hooks = []string{}
	for _, h := range d.Hooks {
		if !slices.Contains(ids, h) {
			return params, invalid("hooks", fmt.Sprintf("%q is not a check Iglu offers.", h))
		}
		if !slices.Contains(params.Hooks, h) {
			params.Hooks = append(params.Hooks, h)
		}
	}
	params.MaxFileKb = 5120
	if d.MaxFileKB != 0 {
		if d.MaxFileKB < 1 || d.MaxFileKB > 1048576 {
			return params, invalid("max_file_kb", "The large-file limit is 1 KB to 1 GB.")
		}
		params.MaxFileKb = int32(d.MaxFileKB) //nolint:gosec // G115: checked above
	}
	if !text(params.RuffToml) {
		return params, invalid("ruff_toml", "ruff.toml must be text of up to 64 KB.")
	}
	if strings.TrimSpace(params.Prettierrc) == "" {
		params.Prettierrc = "{}\n"
	}
	var rc map[string]any
	if !text(params.Prettierrc) || json.Unmarshal([]byte(params.Prettierrc), &rc) != nil {
		return params, invalid("prettierrc", "The prettier config must be a JSON object of up to 64 KB.")
	}
	return params, nil
}

func text(s string) bool {
	return len(s) <= 65536 && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

func writeError(err error, id, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "code_quality_profiles_pkey" {
			return &Problem{Code: "id_taken", Message: fmt.Sprintf("There is already a profile with the id %q.", id), Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: fmt.Sprintf("There is already a profile named %q.", name), Field: "name"}
	}
	return fmt.Errorf("codequality: write profile: %w", err)
}

func profileOf(r store.CodeQualityProfile) Profile {
	return Profile{ID: r.ID, Name: r.Name, Description: r.Description, Hooks: r.Hooks, MaxFileKB: int(r.MaxFileKb),
		RuffTOML: r.RuffToml, Prettierrc: r.Prettierrc, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
}

// Blocks counts blocked commits per week and group since a day, for the
// owners in reach: everyone, some cost centres or some groups (by id).
func (p *Profiles) Blocks(ctx context.Context, since time.Time, everywhere bool, costCentres, groups []string) ([]store.CodeQualityBlocksByGroupRow, error) {
	ids := make([]pgtype.UUID, len(groups))
	for i, g := range groups {
		if err := ids[i].Scan(g); err != nil {
			return nil, fmt.Errorf("codequality: report: group %q: %w", g, err)
		}
	}
	if costCentres == nil {
		costCentres = []string{}
	}
	rows, err := store.New(p.pool).CodeQualityBlocksByGroup(ctx, store.CodeQualityBlocksByGroupParams{
		Since: pgtype.Date{Time: since, Valid: true}, Everywhere: everywhere, CostCentres: costCentres, Groups: ids})
	if err != nil {
		return nil, fmt.Errorf("codequality: report: %w", err)
	}
	return rows, nil
}
