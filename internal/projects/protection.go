package projects

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Protection is a branch protection profile: what the default branch of a
// new repository asks for (spec §10.1).
type Protection struct {
	ID, Name, Description string
	RequirePullRequests   bool
	// MinReviewers is how many approvals a pull request needs.
	MinReviewers   int
	BlockForcePush bool
	// RequiredChecks are the status checks a pull request must pass.
	RequiredChecks []string
	Version        int
	UpdatedAt      time.Time
}

// MaxReviewers is the most approvals GitHub takes.
const MaxReviewers = 6

// Protections reads and changes branch protection profiles.
type Protections struct{ pool *store.DB }

// NewProtections returns Protections on pool.
func NewProtections(pool *pgxpool.Pool) *Protections { return &Protections{pool: store.Route(pool)} }

var errNoProtection = &Problem{Code: "not_found", Message: "There is no branch protection profile with that id."}

// List returns every profile by name.
func (s *Protections) List(ctx context.Context) ([]Protection, error) {
	rows, err := store.New(s.pool).BranchProtections(ctx)
	if err != nil {
		return nil, fmt.Errorf("projects: branch protections: %w", err)
	}
	out := make([]Protection, len(rows))
	for i, r := range rows {
		out[i] = protectionOf(r)
	}
	return out, nil
}

// Get returns one profile.
func (s *Protections) Get(ctx context.Context, id string) (Protection, error) {
	r, err := store.New(s.pool).BranchProtection(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Protection{}, errNoProtection
	}
	if err != nil {
		return Protection{}, fmt.Errorf("projects: branch protection: %w", err)
	}
	return protectionOf(r), nil
}

// Create stores a new profile under p.ID.
func (s *Protections) Create(ctx context.Context, p Protection) (Protection, error) {
	if err := checkID(p.ID); err != nil {
		return Protection{}, err
	}
	p, err := checkProtection(p)
	if err != nil {
		return Protection{}, err
	}
	err = store.New(s.pool).InsertBranchProtection(ctx, store.InsertBranchProtectionParams{ID: p.ID, Name: p.Name, Description: p.Description,
		RequirePullRequests: p.RequirePullRequests, MinReviewers: int32(p.MinReviewers), //nolint:gosec // G115: checked to be 0 to 6
		BlockForcePush: p.BlockForcePush, RequiredChecks: p.RequiredChecks})
	if err != nil {
		return Protection{}, writeError(err, "branch protection profile")
	}
	return s.Get(ctx, p.ID)
}

// Change replaces profile p.ID at the version the caller read. The
// locations that name it must still be able to apply it.
func (s *Protections) Change(ctx context.Context, p Protection, version int) (Protection, error) {
	if _, err := s.Get(ctx, p.ID); err != nil {
		return Protection{}, err
	}
	p, err := checkProtection(p)
	if err != nil {
		return Protection{}, err
	}
	providers, err := store.New(s.pool).BranchProtectionProviders(ctx, p.ID)
	if err != nil {
		return Protection{}, fmt.Errorf("projects: branch protection's locations: %w", err)
	}
	for _, provider := range providers {
		if msg := p.unfit(provider); msg != "" {
			return Protection{}, invalid("block_force_push", "An Azure DevOps location uses this profile. "+msg)
		}
	}
	_, err = store.New(s.pool).UpdateBranchProtection(ctx, store.UpdateBranchProtectionParams{ID: p.ID, Name: p.Name, Description: p.Description,
		RequirePullRequests: p.RequirePullRequests, MinReviewers: int32(p.MinReviewers), //nolint:gosec // G115: checked to be 0 to 6
		BlockForcePush: p.BlockForcePush, RequiredChecks: p.RequiredChecks,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Protection{}, stale("branch protection profile")
	}
	if err != nil {
		return Protection{}, writeError(err, "branch protection profile")
	}
	return s.Get(ctx, p.ID)
}

// Delete removes a profile that no location names.
func (s *Protections) Delete(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	n, err := store.New(s.pool).DeleteBranchProtection(ctx, id)
	if err != nil {
		return fmt.Errorf("projects: delete branch protection: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "in_use", Message: "A repository location uses this profile. Choose another one there first."}
	}
	return nil
}

// unfit says why a provider cannot apply the profile; empty when it can.
// Azure DevOps has no policy against force pushes: it refuses every direct
// push, forced or not, once the branch has a required policy.
func (p Protection) unfit(provider string) string {
	if provider == "azure_devops" && p.BlockForcePush && !p.RequirePullRequests && len(p.RequiredChecks) == 0 {
		return "Azure DevOps blocks force pushes only on a branch that needs pull requests: require them too."
	}
	return ""
}

func checkProtection(p Protection) (Protection, error) {
	if err := checkName(p.Name, p.Description); err != nil {
		return p, err
	}
	if p.MinReviewers < 0 || p.MinReviewers > MaxReviewers {
		return p, invalid("min_reviewers", fmt.Sprintf("Ask for 0 to %d reviewers.", MaxReviewers))
	}
	if !p.RequirePullRequests && p.MinReviewers > 0 {
		return p, invalid("min_reviewers", "Reviewers approve pull requests: require pull requests, or ask for no reviewers.")
	}
	checks := make([]string, 0, len(p.RequiredChecks))
	for _, c := range p.RequiredChecks {
		c = strings.TrimSpace(c)
		if c == "" || len([]rune(c)) > 200 || strings.ContainsFunc(c, func(r rune) bool { return r < ' ' || r == 0x7f }) {
			return p, invalid("required_checks", "A status check's name is up to 200 characters on one line.")
		}
		if !slices.Contains(checks, c) {
			checks = append(checks, c)
		}
	}
	if len(checks) > 20 {
		return p, invalid("required_checks", "Name at most 20 status checks.")
	}
	p.RequiredChecks = checks
	if !p.RequirePullRequests && !p.BlockForcePush && len(checks) == 0 {
		return p, invalid("require_pull_requests", "Choose at least one rule: a profile with none protects nothing.")
	}
	return p, nil
}

func protectionOf(r store.BranchProtectionProfile) Protection {
	return Protection{ID: r.ID, Name: r.Name, Description: r.Description, RequirePullRequests: r.RequirePullRequests,
		MinReviewers: int(r.MinReviewers), BlockForcePush: r.BlockForcePush, RequiredChecks: r.RequiredChecks,
		Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
}
