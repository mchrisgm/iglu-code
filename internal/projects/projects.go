package projects

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Project is a light grouping of repositories, igloos and sites.
type Project struct {
	ID, Name, Slug, Description string
	OwnerID, OwnerName          string
	GroupID, GroupName          string
	CreatedAt                   time.Time
	ArchivedAt                  *time.Time
	RepoCount, IglooCount       int
}

// Repo is a repository a project links.
type Repo struct {
	Provider, FullName, WebURL, CloneURL string
	// Created says Iglu made the repository for the project.
	Created bool
	AddedAt time.Time
}

// Member is a collaborator.
type Member struct {
	UserID, Name, Email string
	AddedAt             time.Time
}

// Igloo is what a project's page lists of an igloo.
type Igloo struct{ ID, Name, Status, OwnerID, OwnerName string }

// Site is what a project's page lists of a hosted site.
type Site struct{ ID, Name, IglooID string }

// Service keeps projects.
type Service struct {
	pool *store.DB
	// Archives, if set, holds uploaded starters (spec §10.1).
	Archives *Archives
}

// New returns a Service on pool.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool)} }

var errNoProject = &Problem{Code: "not_found", Message: "There is no such project."}

func pgUUID(id string) (pgtype.UUID, bool) {
	u, err := uuid.Parse(id)
	return pgtype.UUID{Bytes: u, Valid: err == nil}, err == nil
}

func idOf(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return uuid.UUID(u.Bytes).String()
}

// Draft is a project as its owner wants it made.
type Draft struct {
	Name, Description string
	// GroupID is the group it is made for; empty for none.
	GroupID string
}

// Create makes a project owned by ownerID. max is the owner's
// projects.max_projects; archived projects do not count.
func (s *Service) Create(ctx context.Context, ownerID string, d Draft, max int) (Project, error) {
	owner, ok := pgUUID(ownerID)
	if !ok {
		return Project{}, errNoProject
	}
	if err := checkName(d.Name, d.Description); err != nil {
		return Project{}, err
	}
	var group pgtype.UUID
	if d.GroupID != "" {
		if group, ok = pgUUID(d.GroupID); !ok {
			return Project{}, invalid("group", "Choose one of your groups.")
		}
	}
	var id pgtype.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// One owner's creates are taken in turn, so two at once cannot both
		// pass the count.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('projects:' || $1::text))", ownerID); err != nil {
			return err
		}
		n, err := q.CountOwnedProjects(ctx, owner)
		if err != nil {
			return err
		}
		if n >= int64(max) {
			return &Problem{Code: "limit", Message: fmt.Sprintf("You already have %d projects, the most your policies allow. Archive one first.", n)}
		}
		slug, err := freeSlug(ctx, q, d.Name)
		if err != nil {
			return err
		}
		id, err = q.InsertProject(ctx, store.InsertProjectParams{Name: d.Name, Slug: slug, Description: d.Description, OwnerID: owner, GroupID: group})
		return err
	})
	if err != nil {
		var p *Problem
		if errors.As(err, &p) {
			return Project{}, err
		}
		return Project{}, fmt.Errorf("projects: create: %w", err)
	}
	return s.Get(ctx, idOf(id))
}

// Record is a project as a configuration bundle holds it (spec §13.4). Its
// repositories are links only: nothing is made at the provider.
type Record struct {
	Slug, OwnerID string
	Draft
	Members []string // user ids
	Repos   []Repo
}

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)

// Restore makes the project with r's slug as r says, or a second one under
// a free slug when beside is set, and returns its id. It applies no owner
// limit: a restore brings back what there was.
func (s *Service) Restore(ctx context.Context, r Record, beside bool, by string) (string, error) {
	if err := checkName(r.Name, r.Description); err != nil {
		return "", err
	}
	if !slugPattern.MatchString(r.Slug) {
		return "", invalid("slug", "A project's slug is lower-case letters, digits and dashes.")
	}
	for _, p := range r.Repos {
		if (p.Provider != "github" && p.Provider != "azure_devops") || len(p.FullName) < 3 || len(p.FullName) > 300 ||
			!strings.HasPrefix(p.WebURL, "https://") || !strings.HasPrefix(p.CloneURL, "https://") {
			return "", invalid("repos", "A linked repository needs its provider, full name and https addresses.")
		}
	}
	owner, ok := pgUUID(r.OwnerID)
	if !ok {
		return "", invalid("owner", "The owner must be an active user of Iglu.")
	}
	var members []pgtype.UUID
	for _, u := range r.Members {
		id, ok := pgUUID(u)
		if !ok {
			return "", invalid("members", "Name each collaborator by their user id.")
		}
		if u != r.OwnerID && !slices.Contains(members, id) {
			members = append(members, id)
		}
	}
	if len(members) > 100 {
		return "", invalid("members", "A project has at most 100 collaborators.")
	}
	var group pgtype.UUID
	if r.GroupID != "" {
		if group, ok = pgUUID(r.GroupID); !ok {
			return "", invalid("group", "Choose a group of this Iglu.")
		}
	}
	byID, _ := pgUUID(by)
	var id pgtype.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		people := append([]pgtype.UUID{owner}, members...)
		active, err := q.ActiveUsersByID(ctx, people)
		if err != nil {
			return err
		}
		if len(active) != len(people) {
			return invalid("members", "The owner and every collaborator must be active users of Iglu.")
		}
		slug := r.Slug
		if beside {
			if slug, err = freeSlug(ctx, q, r.Name); err != nil {
				return err
			}
		}
		id, err = q.RestoreProject(ctx, store.RestoreProjectParams{Name: r.Name, Slug: slug, Description: r.Description, OwnerID: owner, GroupID: group})
		if err != nil {
			return err
		}
		if err := q.SetProjectMembers(ctx, store.SetProjectMembersParams{ProjectID: id, UserIds: members, AddedBy: byID}); err != nil {
			return err
		}
		had, err := q.ProjectRepos(ctx, id)
		if err != nil {
			return err
		}
		for _, h := range had {
			if !slices.ContainsFunc(r.Repos, func(p Repo) bool { return p.Provider == h.Provider && p.FullName == h.FullName }) {
				if _, err := q.RemoveProjectRepo(ctx, store.RemoveProjectRepoParams{ProjectID: id, Provider: h.Provider, FullName: h.FullName}); err != nil {
					return err
				}
			}
		}
		for _, p := range r.Repos {
			if _, err := q.AddProjectRepo(ctx, store.AddProjectRepoParams{ProjectID: id, Provider: p.Provider, FullName: p.FullName,
				WebUrl: p.WebURL, CloneUrl: p.CloneURL, Created: p.Created, AddedBy: byID}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		var p *Problem
		if errors.As(err, &p) {
			return "", err
		}
		return "", fmt.Errorf("projects: restore: %w", err)
	}
	return idOf(id), nil
}

// freeSlug is the name as lower-case words joined by dashes, with -2, -3
// and so on when another project has it.
func freeSlug(ctx context.Context, q *store.Queries, name string) (string, error) {
	base, _ := naming.Render("{name|ascii|kebab|trunc:60}", naming.Vars{Name: name}) // a fixed template always renders
	if len(base) < 2 {
		base = "project"
	}
	for i := 1; i < 1000; i++ {
		slug := base
		if i > 1 {
			slug += "-" + strconv.Itoa(i)
		}
		taken, err := q.ProjectSlugTaken(ctx, slug)
		if err != nil || !taken {
			return slug, err
		}
	}
	return "", errors.New("projects: no free slug")
}

// Get returns one project.
func (s *Service) Get(ctx context.Context, id string) (Project, error) {
	pid, ok := pgUUID(id)
	if !ok {
		return Project{}, errNoProject
	}
	r, err := store.New(s.pool).Project(ctx, pid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, errNoProject
	}
	if err != nil {
		return Project{}, fmt.Errorf("projects: get: %w", err)
	}
	return projectOf(store.ProjectsOfRow{ID: r.ID, Name: r.Name, Slug: r.Slug, Description: r.Description, OwnerID: r.OwnerID,
		GroupID: r.GroupID, CreatedAt: r.CreatedAt, ArchivedAt: r.ArchivedAt, OwnerName: r.OwnerName, GroupName: r.GroupName}), nil
}

// List returns the projects userID owns or collaborates on, or every
// project when all is set; open ones first.
func (s *Service) List(ctx context.Context, userID string, all bool) ([]Project, error) {
	uid, _ := pgUUID(userID) // an invalid id matches no project
	rows, err := store.New(s.pool).ProjectsOf(ctx, store.ProjectsOfParams{Every: all, UserID: uid})
	if err != nil {
		return nil, fmt.Errorf("projects: list: %w", err)
	}
	out := make([]Project, len(rows))
	for i, r := range rows {
		out[i] = projectOf(r)
	}
	return out, nil
}

func projectOf(r store.ProjectsOfRow) Project {
	p := Project{ID: idOf(r.ID), Name: r.Name, Slug: r.Slug, Description: r.Description, OwnerID: idOf(r.OwnerID), OwnerName: r.OwnerName,
		GroupID: idOf(r.GroupID), GroupName: r.GroupName, CreatedAt: r.CreatedAt.Time, RepoCount: int(r.RepoCount), IglooCount: int(r.IglooCount)}
	if r.ArchivedAt.Valid {
		t := r.ArchivedAt.Time
		p.ArchivedAt = &t
	}
	return p
}

// Update writes p's name, description and group; the slug stays.
func (s *Service) Update(ctx context.Context, p Project) error {
	pid, ok := pgUUID(p.ID)
	if !ok {
		return errNoProject
	}
	if err := checkName(p.Name, p.Description); err != nil {
		return err
	}
	var group pgtype.UUID
	if p.GroupID != "" {
		if group, ok = pgUUID(p.GroupID); !ok {
			return invalid("group", "Choose one of your groups.")
		}
	}
	n, err := store.New(s.pool).UpdateProject(ctx, store.UpdateProjectParams{ID: pid, Name: p.Name, Description: p.Description, GroupID: group})
	if err != nil {
		return fmt.Errorf("projects: update: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "archived", Message: "This project is archived and can no longer be changed."}
	}
	return nil
}

// ChangeOwner gives p to userID (spec §10.1, issue #317). max is the new
// owner's projects.max_projects; the old owner stays as a collaborator
// unless suspended or being erased.
func (s *Service) ChangeOwner(ctx context.Context, p Project, userID, by string, max int) error {
	pid, _ := pgUUID(p.ID)
	was, _ := pgUUID(p.OwnerID)
	byID, _ := pgUUID(by)
	to, ok := pgUUID(userID)
	refused := invalid("owner", "The owner must be an active user of Iglu.")
	if !ok {
		return refused
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// The same lock as Create, so the count holds.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('projects:' || $1::text))", userID); err != nil {
			return err
		}
		if active, err := q.MayOwnProject(ctx, to); err != nil || !active {
			return cmp.Or(err, error(refused))
		}
		if p.ArchivedAt == nil {
			n, err := q.CountOwnedProjects(ctx, to)
			if err != nil {
				return err
			}
			if n >= int64(max) {
				return &Problem{Code: "limit", Message: fmt.Sprintf("They already have %d projects, the most their policies allow.", n)}
			}
		}
		n, err := q.SetProjectOwner(ctx, store.SetProjectOwnerParams{ID: pid, OwnerID: to, Was: was})
		if err != nil {
			return err
		}
		if n == 0 {
			return &Problem{Code: "changed", Message: "The project changed owner meanwhile. Reload and try again."}
		}
		if err := q.RemoveProjectMember(ctx, store.RemoveProjectMemberParams{ProjectID: pid, UserID: to}); err != nil {
			return err
		}
		return q.KeepAsProjectMember(ctx, store.KeepAsProjectMemberParams{ProjectID: pid, UserID: was, AddedBy: byID})
	})
	var problem *Problem
	if err != nil && !errors.As(err, &problem) {
		return fmt.Errorf("projects: change owner: %w", err)
	}
	return err
}

// Archive marks a project archived; it keeps its links and history.
func (s *Service) Archive(ctx context.Context, id string) error {
	pid, ok := pgUUID(id)
	if !ok {
		return errNoProject
	}
	n, err := store.New(s.pool).ArchiveProject(ctx, pid)
	if err != nil {
		return fmt.Errorf("projects: archive: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "archived", Message: "This project is already archived."}
	}
	return nil
}

// Repos lists the project's repositories, oldest first.
func (s *Service) Repos(ctx context.Context, id string) ([]Repo, error) {
	pid, _ := pgUUID(id)
	rows, err := store.New(s.pool).ProjectRepos(ctx, pid)
	if err != nil {
		return nil, fmt.Errorf("projects: repos: %w", err)
	}
	out := make([]Repo, len(rows))
	for i, r := range rows {
		out[i] = Repo{Provider: r.Provider, FullName: r.FullName, WebURL: r.WebUrl, CloneURL: r.CloneUrl, Created: r.Created, AddedAt: r.AddedAt.Time}
	}
	return out, nil
}

// RepoNameUsed says whether any project has a repository by this name, for
// rules whose names are unique across Iglu (spec §10.1).
func (s *Service) RepoNameUsed(ctx context.Context, name string) (bool, error) {
	used, err := store.New(s.pool).RepoNameUsed(ctx, name)
	if err != nil {
		return false, fmt.Errorf("projects: repository name: %w", err)
	}
	return used, nil
}

// AddRepo links a repository; false when it was linked already.
func (s *Service) AddRepo(ctx context.Context, id string, r Repo, by string) (bool, error) {
	pid, _ := pgUUID(id)
	byID, _ := pgUUID(by)
	n, err := store.New(s.pool).AddProjectRepo(ctx, store.AddProjectRepoParams{ProjectID: pid, Provider: r.Provider, FullName: r.FullName,
		WebUrl: r.WebURL, CloneUrl: r.CloneURL, Created: r.Created, AddedBy: byID})
	if err != nil {
		return false, fmt.Errorf("projects: add repo: %w", err)
	}
	return n > 0, nil
}

// RemoveRepo unlinks a repository; the repository itself stays.
func (s *Service) RemoveRepo(ctx context.Context, id, provider, fullName string) error {
	pid, _ := pgUUID(id)
	n, err := store.New(s.pool).RemoveProjectRepo(ctx, store.RemoveProjectRepoParams{ProjectID: pid, Provider: provider, FullName: fullName})
	if err != nil {
		return fmt.Errorf("projects: remove repo: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "not_found", Message: "The project does not link that repository."}
	}
	return nil
}

// Members lists the collaborators by name.
func (s *Service) Members(ctx context.Context, id string) ([]Member, error) {
	pid, _ := pgUUID(id)
	rows, err := store.New(s.pool).ProjectMembers(ctx, pid)
	if err != nil {
		return nil, fmt.Errorf("projects: members: %w", err)
	}
	out := make([]Member, len(rows))
	for i, r := range rows {
		out[i] = Member{UserID: idOf(r.UserID), Name: r.DisplayName, Email: r.Email, AddedAt: r.AddedAt.Time}
	}
	return out, nil
}

// SetMembers makes the collaborators exactly userIDs, all active users; the
// owner is left out, since they have the project already.
func (s *Service) SetMembers(ctx context.Context, p Project, userIDs []string, by string) error {
	ids := make([]pgtype.UUID, 0, len(userIDs))
	for _, u := range userIDs {
		id, ok := pgUUID(u)
		if !ok {
			return invalid("members", "Name each collaborator by their user id.")
		}
		if u != p.OwnerID && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > 100 {
		return invalid("members", "A project has at most 100 collaborators.")
	}
	q := store.New(s.pool)
	active, err := q.ActiveUsersByID(ctx, ids)
	if err != nil {
		return fmt.Errorf("projects: members: %w", err)
	}
	if len(active) != len(ids) {
		return invalid("members", "Every collaborator must be an active user of Iglu.")
	}
	pid, _ := pgUUID(p.ID)
	byID, _ := pgUUID(by)
	if err := q.SetProjectMembers(ctx, store.SetProjectMembersParams{ProjectID: pid, UserIds: ids, AddedBy: byID}); err != nil {
		return fmt.Errorf("projects: set members: %w", err)
	}
	return nil
}

// Igloos lists the project's igloos, whoever owns them.
func (s *Service) Igloos(ctx context.Context, id string) ([]Igloo, error) {
	pid, _ := pgUUID(id)
	rows, err := store.New(s.pool).ProjectIgloos(ctx, pid)
	if err != nil {
		return nil, fmt.Errorf("projects: igloos: %w", err)
	}
	out := make([]Igloo, len(rows))
	for i, r := range rows {
		out[i] = Igloo{ID: idOf(r.ID), Name: r.Name, Status: r.Status, OwnerID: idOf(r.OwnerID), OwnerName: r.OwnerName}
	}
	return out, nil
}

// Sites lists the live sites the project's igloos host.
func (s *Service) Sites(ctx context.Context, id string) ([]Site, error) {
	pid, _ := pgUUID(id)
	rows, err := store.New(s.pool).ProjectSites(ctx, pid)
	if err != nil {
		return nil, fmt.Errorf("projects: sites: %w", err)
	}
	out := make([]Site, len(rows))
	for i, r := range rows {
		out[i] = Site{ID: idOf(r.ID), Name: r.Name, IglooID: idOf(r.IglooID)}
	}
	return out, nil
}

// Access is what a person may do with a project.
type Access struct{ See, Owner, Member bool }

// AccessOf says whether userID owns the project or collaborates on it.
func (s *Service) AccessOf(ctx context.Context, p Project, userID string) (Access, error) {
	if p.OwnerID == userID {
		return Access{See: true, Owner: true}, nil
	}
	members, err := s.Members(ctx, p.ID)
	if err != nil {
		return Access{}, err
	}
	in := slices.ContainsFunc(members, func(m Member) bool { return m.UserID == userID })
	return Access{See: in, Member: in}, nil
}

// SameRepo says whether two full names name one repository; providers
// compare names whatever the case.
func SameRepo(a, b string) bool { return strings.EqualFold(a, b) }

// Step states of a project's repository setup.
const (
	StepDone    = "done"
	StepFailed  = "failed"
	StepPending = "pending"
	StepSkipped = "skipped"
)

// Setup records how a project's new repository was set up, step by step
// (spec §10.1).
type Setup struct {
	LocationID, NamingRuleID, TemplateID string
	Provider, FullName                   string
	Visibility, DefaultBranch            string
	RepoStep, TeamStep, CommitStep       string
	Problem                              string
	// ProtectionID is the branch protection profile the repository gets, and
	// ProtectStep how that went, with its own problem: a skipped step with
	// one is a warning.
	ProtectionID, ProtectStep, ProtectProblem string
	UpdatedAt                                 time.Time
}

// Delete removes a project just made whose repository could not be made,
// so the person goes back to the name step with nothing left behind.
func (s *Service) Delete(ctx context.Context, id string) error {
	pid, ok := pgUUID(id)
	if !ok {
		return errNoProject
	}
	return store.New(s.pool).DeleteProject(ctx, pid)
}

// SaveSetup records a project's setup.
func (s *Service) SaveSetup(ctx context.Context, projectID string, st Setup) error {
	pid, ok := pgUUID(projectID)
	if !ok {
		return errNoProject
	}
	return store.New(s.pool).InsertProjectSetup(ctx, store.InsertProjectSetupParams{ProjectID: pid, LocationID: st.LocationID,
		NamingRuleID: st.NamingRuleID, TemplateID: st.TemplateID, Provider: st.Provider, FullName: st.FullName,
		Visibility: st.Visibility, DefaultBranch: st.DefaultBranch, RepoStep: st.RepoStep, TeamStep: st.TeamStep,
		CommitStep: st.CommitStep, Problem: st.Problem, ProtectionProfileID: st.ProtectionID,
		ProtectStep: cmp.Or(st.ProtectStep, StepSkipped), ProtectProblem: st.ProtectProblem})
}

// Setup returns a project's setup; false when it was not made with a new
// repository.
func (s *Service) Setup(ctx context.Context, projectID string) (Setup, bool, error) {
	pid, ok := pgUUID(projectID)
	if !ok {
		return Setup{}, false, errNoProject
	}
	r, err := store.New(s.pool).ProjectSetup(ctx, pid)
	if errors.Is(err, pgx.ErrNoRows) {
		return Setup{}, false, nil
	}
	if err != nil {
		return Setup{}, false, fmt.Errorf("projects: setup: %w", err)
	}
	return Setup{LocationID: r.LocationID, NamingRuleID: r.NamingRuleID, TemplateID: r.TemplateID, Provider: r.Provider,
		FullName: r.FullName, Visibility: r.Visibility, DefaultBranch: r.DefaultBranch, RepoStep: r.RepoStep,
		TeamStep: r.TeamStep, CommitStep: r.CommitStep, Problem: r.Problem, ProtectionID: r.ProtectionProfileID,
		ProtectStep: r.ProtectStep, ProtectProblem: r.ProtectProblem, UpdatedAt: r.UpdatedAt.Time}, true, nil
}

// SetSteps records the later steps' states after a retry or a commit.
func (s *Service) SetSteps(ctx context.Context, projectID string, st Setup) error {
	pid, ok := pgUUID(projectID)
	if !ok {
		return errNoProject
	}
	return store.New(s.pool).SetProjectSetupSteps(ctx, store.SetProjectSetupStepsParams{ProjectID: pid,
		TeamStep: st.TeamStep, CommitStep: st.CommitStep, Problem: st.Problem})
}
