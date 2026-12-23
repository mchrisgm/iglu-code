// Package projects keeps projects, the places new repositories are made and
// the starters they begin from (spec §10.1).
package projects

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Problem is a refusal the caller can show, with the field it is about.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "projects: " + p.Code + ": " + p.Message }

func invalid(field, msg string) error { return &Problem{Code: "invalid", Message: msg, Field: field} }

var (
	catalogID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
	// What GitHub and Azure DevOps accept as an org, project or team name,
	// without the characters a URL path would need escaped.
	pathPart = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,99}$`)
	// A branch name git accepts (git check-ref-format), kept to the plain set.
	branchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
)

func checkID(id string) error {
	if !catalogID.MatchString(id) {
		return invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes.")
	}
	return nil
}

func checkName(name, description string) error {
	if l := len([]rune(name)); l < 1 || l > 100 {
		return invalid("name", "Give it a name of up to 100 characters.")
	}
	if len([]rune(description)) > 500 {
		return invalid("description", "Keep the description to 500 characters.")
	}
	return nil
}

// writeError turns a unique violation into the refusal for the id or name.
func writeError(err error, kind string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if strings.HasSuffix(pg.ConstraintName, "_pkey") {
			return &Problem{Code: "id_taken", Message: "Another " + kind + " has that id.", Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: "Another " + kind + " has that name.", Field: "name"}
	}
	return fmt.Errorf("projects: write %s: %w", kind, err)
}

func stale(kind string) error {
	return &Problem{Code: "conflict", Message: "Someone else changed this " + kind + ". Reload it and make your change again."}
}

// Location is where new repositories are made.
type Location struct {
	ID, Name, Description string
	Provider, Org         string
	// ADOProject is the Azure DevOps project; GitHubTeam a team added to
	// each new GitHub repository.
	ADOProject, GitHubTeam string
	DefaultVisibility      string
	AllowedVisibilities    []string
	DefaultBranch          string
	// ProtectionID is the branch protection profile each new repository
	// gets; empty for none.
	ProtectionID string
	Enabled      bool
	Version      int
	UpdatedAt    time.Time
}

// Locations reads and changes repository locations.
type Locations struct{ pool *store.DB }

// NewLocations returns Locations on pool.
func NewLocations(pool *pgxpool.Pool) *Locations { return &Locations{pool: store.Route(pool)} }

var errNoLocation = &Problem{Code: "not_found", Message: "There is no repository location with that id."}

// List returns every location by name.
func (s *Locations) List(ctx context.Context) ([]Location, error) {
	rows, err := store.New(s.pool).RepoLocations(ctx)
	if err != nil {
		return nil, fmt.Errorf("projects: locations: %w", err)
	}
	out := make([]Location, len(rows))
	for i, r := range rows {
		out[i] = locationOf(r)
	}
	return out, nil
}

// Get returns one location.
func (s *Locations) Get(ctx context.Context, id string) (Location, error) {
	r, err := store.New(s.pool).RepoLocation(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Location{}, errNoLocation
	}
	if err != nil {
		return Location{}, fmt.Errorf("projects: location: %w", err)
	}
	return locationOf(r), nil
}

// Create stores a new location under l.ID.
func (s *Locations) Create(ctx context.Context, l Location) (Location, error) {
	if err := checkID(l.ID); err != nil {
		return Location{}, err
	}
	l, err := checkLocation(l)
	if err != nil {
		return Location{}, err
	}
	if err := s.checkProtection(ctx, l); err != nil {
		return Location{}, err
	}
	err = store.New(s.pool).InsertRepoLocation(ctx, store.InsertRepoLocationParams{ID: l.ID, Name: l.Name, Provider: l.Provider,
		Org: l.Org, AdoProject: l.ADOProject, GithubTeamSlug: l.GitHubTeam, DefaultVisibility: l.DefaultVisibility,
		AllowedVisibilities: l.AllowedVisibilities, DefaultBranch: l.DefaultBranch, BranchProtectionProfileID: l.ProtectionID,
		Description: l.Description, Enabled: l.Enabled})
	if err != nil {
		return Location{}, writeError(err, "repository location")
	}
	return s.Get(ctx, l.ID)
}

// Change replaces location l.ID at the version the caller read.
func (s *Locations) Change(ctx context.Context, l Location, version int) (Location, error) {
	if _, err := s.Get(ctx, l.ID); err != nil {
		return Location{}, err
	}
	l, err := checkLocation(l)
	if err != nil {
		return Location{}, err
	}
	if err := s.checkProtection(ctx, l); err != nil {
		return Location{}, err
	}
	_, err = store.New(s.pool).UpdateRepoLocation(ctx, store.UpdateRepoLocationParams{ID: l.ID, Name: l.Name, Provider: l.Provider,
		Org: l.Org, AdoProject: l.ADOProject, GithubTeamSlug: l.GitHubTeam, DefaultVisibility: l.DefaultVisibility,
		AllowedVisibilities: l.AllowedVisibilities, DefaultBranch: l.DefaultBranch, BranchProtectionProfileID: l.ProtectionID,
		Description: l.Description, Enabled: l.Enabled,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Location{}, stale("repository location")
	}
	if err != nil {
		return Location{}, writeError(err, "repository location")
	}
	return s.Get(ctx, l.ID)
}

// Delete removes a location that no policy names.
func (s *Locations) Delete(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	n, err := store.New(s.pool).DeleteRepoLocation(ctx, id)
	if err != nil {
		return fmt.Errorf("projects: delete location: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "in_use", Message: "A policy names this location. Take it out of every policy first."}
	}
	return nil
}

// checkProtection refuses a branch protection profile that does not exist
// or that the location's provider cannot apply.
func (s *Locations) checkProtection(ctx context.Context, l Location) error {
	if l.ProtectionID == "" {
		return nil
	}
	r, err := store.New(s.pool).BranchProtection(ctx, l.ProtectionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return invalid("branch_protection_profile_id", "There is no branch protection profile with that id.")
	}
	if err != nil {
		return fmt.Errorf("projects: branch protection: %w", err)
	}
	if msg := protectionOf(r).unfit(l.Provider); msg != "" {
		return invalid("branch_protection_profile_id", msg)
	}
	return nil
}

func checkLocation(l Location) (Location, error) {
	if err := checkName(l.Name, l.Description); err != nil {
		return l, err
	}
	switch l.Provider {
	case "github":
		if l.ADOProject != "" {
			return l, invalid("ado_project", "Only an Azure DevOps location has a project.")
		}
	case "azure_devops":
		if !pathPart.MatchString(l.ADOProject) {
			return l, invalid("ado_project", "Name the Azure DevOps project new repositories go in.")
		}
		if l.GitHubTeam != "" {
			return l, invalid("github_team_slug", "Only a GitHub location adds a team.")
		}
	default:
		return l, invalid("provider", "Choose GitHub or Azure DevOps.")
	}
	if !pathPart.MatchString(l.Org) {
		return l, invalid("org", "Name the organisation, up to 100 letters, digits, spaces, dots, dashes and underscores.")
	}
	if l.GitHubTeam != "" && !catalogID.MatchString(l.GitHubTeam) {
		return l, invalid("github_team_slug", "A team slug is lower-case letters, digits and dashes.")
	}
	if l.DefaultVisibility == "" {
		l.DefaultVisibility = "private"
	}
	if len(l.AllowedVisibilities) == 0 {
		l.AllowedVisibilities = []string{l.DefaultVisibility}
	}
	for _, v := range l.AllowedVisibilities {
		if v != "private" && v != "internal" {
			return l, invalid("allowed_visibilities", "Visibility is private or internal.")
		}
	}
	slices.Sort(l.AllowedVisibilities)
	l.AllowedVisibilities = slices.Compact(l.AllowedVisibilities)
	if !slices.Contains(l.AllowedVisibilities, l.DefaultVisibility) {
		return l, invalid("default_visibility", "The default visibility must be one of the allowed ones.")
	}
	if l.DefaultBranch == "" {
		l.DefaultBranch = "main"
	}
	if !branchName.MatchString(l.DefaultBranch) || strings.Contains(l.DefaultBranch, "..") || strings.HasSuffix(l.DefaultBranch, ".lock") {
		return l, invalid("default_branch", "Use a plain branch name such as main.")
	}
	return l, nil
}

func locationOf(r store.RepoLocation) Location {
	return Location{ID: r.ID, Name: r.Name, Description: r.Description, Provider: r.Provider, Org: r.Org, ADOProject: r.AdoProject,
		GitHubTeam: r.GithubTeamSlug, DefaultVisibility: r.DefaultVisibility, AllowedVisibilities: r.AllowedVisibilities,
		DefaultBranch: r.DefaultBranch, ProtectionID: r.BranchProtectionProfileID, Enabled: r.Enabled, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
}

// Template is a starter a new repository may begin from.
type Template struct {
	ID, Name, Description string
	// Source is builtin, upload or template_repo.
	Source string
	// Ref is the built-in starter's id, or the template repository as
	// owner/repo (GitHub) or org/project/repo (Azure DevOps).
	Ref                    string
	Placeholders           []string
	SuggestedIglooTemplate string
	Enabled                bool
	Version                int
	UpdatedAt              time.Time
}

// Templates reads and changes repository templates.
type Templates struct {
	pool *store.DB
	// Archives, if set, holds uploaded starters, which upload templates
	// name by their SHA-256.
	Archives *Archives
}

// NewTemplates returns Templates on pool.
func NewTemplates(pool *pgxpool.Pool) *Templates { return &Templates{pool: store.Route(pool)} }

var (
	errNoTemplate = &Problem{Code: "not_found", Message: "There is no repository template with that id."}
	placeholder   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	templateRef   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(/[A-Za-z0-9][A-Za-z0-9 ._-]*){1,2}$`)
)

// List returns every template, built-in starters first.
func (s *Templates) List(ctx context.Context) ([]Template, error) {
	rows, err := store.New(s.pool).RepoTemplates(ctx)
	if err != nil {
		return nil, fmt.Errorf("projects: templates: %w", err)
	}
	out := make([]Template, len(rows))
	for i, r := range rows {
		out[i] = templateOf(r)
	}
	return out, nil
}

// Get returns one template.
func (s *Templates) Get(ctx context.Context, id string) (Template, error) {
	r, err := store.New(s.pool).RepoTemplate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Template{}, errNoTemplate
	}
	if err != nil {
		return Template{}, fmt.Errorf("projects: template: %w", err)
	}
	return templateOf(r), nil
}

// Create stores a template repository starter under t.ID. Built-in starters
// come with Iglu, and uploads come through their own call.
func (s *Templates) Create(ctx context.Context, t Template) (Template, error) {
	if err := checkID(t.ID); err != nil {
		return Template{}, err
	}
	if t.Source != "template_repo" && t.Source != "upload" {
		return Template{}, invalid("source", "Only a template repository or an uploaded starter can be added here.")
	}
	t, err := checkTemplate(t)
	if err != nil {
		return Template{}, err
	}
	if err := s.checkUpload(ctx, t); err != nil {
		return Template{}, err
	}
	err = store.New(s.pool).InsertRepoTemplate(ctx, store.InsertRepoTemplateParams{ID: t.ID, Name: t.Name, Description: t.Description,
		Source: t.Source, Ref: t.Ref, Placeholders: t.Placeholders, SuggestedIglooTemplate: t.SuggestedIglooTemplate, Enabled: t.Enabled})
	if err != nil {
		return Template{}, writeError(err, "repository template")
	}
	return s.Get(ctx, t.ID)
}

// Change replaces template t.ID at the version the caller read. Its source
// stays, and a built-in starter keeps its ref.
func (s *Templates) Change(ctx context.Context, t Template, version int) (Template, error) {
	old, err := s.Get(ctx, t.ID)
	if err != nil {
		return Template{}, err
	}
	t.Source = old.Source
	if old.Source == "builtin" {
		t.Ref = old.Ref
	}
	if t, err = checkTemplate(t); err != nil {
		return Template{}, err
	}
	if err := s.checkUpload(ctx, t); err != nil {
		return Template{}, err
	}
	_, err = store.New(s.pool).UpdateRepoTemplate(ctx, store.UpdateRepoTemplateParams{ID: t.ID, Name: t.Name, Description: t.Description,
		Ref: t.Ref, Placeholders: t.Placeholders, SuggestedIglooTemplate: t.SuggestedIglooTemplate, Enabled: t.Enabled,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Template{}, stale("repository template")
	}
	if err != nil {
		return Template{}, writeError(err, "repository template")
	}
	return s.Get(ctx, t.ID)
}

// Delete removes a template that is not built in and that no policy names.
func (s *Templates) Delete(ctx context.Context, id string) error {
	t, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if t.Source == "builtin" {
		return &Problem{Code: "builtin", Message: "Built-in starters cannot be deleted. Switch it off instead."}
	}
	n, err := store.New(s.pool).DeleteRepoTemplate(ctx, id)
	if err != nil {
		return fmt.Errorf("projects: delete template: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "in_use", Message: "A policy names this template. Take it out of every policy first."}
	}
	return nil
}

// checkUpload refuses an upload template whose ref names no stored archive.
func (s *Templates) checkUpload(ctx context.Context, t Template) error {
	if t.Source != "upload" {
		return nil
	}
	ok := false
	if s.Archives != nil {
		var err error
		if ok, err = s.Archives.Exists(ctx, t.Ref); err != nil {
			return err
		}
	}
	if !ok {
		return invalid("ref", "Upload the starter's .tar.gz first, then name it by the ref the upload gave.")
	}
	return nil
}

func checkTemplate(t Template) (Template, error) {
	if err := checkName(t.Name, t.Description); err != nil {
		return t, err
	}
	if t.Source == "template_repo" && (!templateRef.MatchString(t.Ref) || len(t.Ref) > 300) {
		return t, invalid("ref", "Name the template repository as owner/repo on GitHub or org/project/repo on Azure DevOps.")
	}
	if t.Placeholders == nil {
		t.Placeholders = []string{}
	}
	for _, p := range t.Placeholders {
		if !placeholder.MatchString(p) {
			return t, invalid("placeholders", "A placeholder is a lower-case name such as project or owner_name.")
		}
	}
	if t.SuggestedIglooTemplate != "" && !catalogID.MatchString(t.SuggestedIglooTemplate) {
		return t, invalid("suggested_igloo_template", "Name an igloo template by its id.")
	}
	return t, nil
}

func templateOf(r store.RepoTemplate) Template {
	return Template{ID: r.ID, Name: r.Name, Description: r.Description, Source: r.Source, Ref: r.Ref, Placeholders: r.Placeholders,
		SuggestedIglooTemplate: r.SuggestedIglooTemplate, Enabled: r.Enabled, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time}
}
