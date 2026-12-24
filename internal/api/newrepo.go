package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// repoPlan is a new repository checked against the person's policies and
// the naming rule, ready to create (spec §10.1).
type repoPlan struct {
	loc      projects.Location
	ruleID   string
	rule     naming.Rule
	vars     naming.Vars
	template *projects.Template
	name     string
	// numbered says the name is generated with {seq}, so a taken one moves on.
	numbered   bool
	visibility string
	branch     string
}

// branchName is a default branch git and both providers take.
var branchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)

// planRepo checks a new repository before anything is made: the location,
// rule and template are the person's, the visibility within both the
// location and projects.allowed_visibility, and the name valid.
func (s *Server) planRepo(ctx context.Context, userID string, ents map[string]entitlements.Field, b NewProjectRepo, project string, group *openapi_types.UUID) (repoPlan, *refused, error) {
	var p repoPlan
	if !entitled[bool](ents, "projects.create_repos") {
		return p, refusedP(http.StatusForbidden, "forbidden", "Your policies do not let you create repositories."), nil
	}
	if !slices.Contains(entitled[[]string](ents, "projects.repo_locations"), b.Location) {
		return p, invalidField("new_repo.location", "Choose one of your repository locations."), nil
	}
	loc, err := s.repoLocations.Get(ctx, b.Location)
	if ref, ok := projectsRefusal(err); ok && ref.status == http.StatusNotFound || err == nil && !loc.Enabled {
		return p, invalidField("new_repo.location", "That repository location is not in use."), nil
	} else if err != nil {
		return p, nil, err
	}
	p.loc = loc

	rules := entitled[[]string](ents, "projects.naming_rules")
	p.ruleID = deref(b.NamingRule)
	// The list may name project rules too: the default is its first one for
	// repositories.
	for i := 0; p.ruleID == "" && i < len(rules); i++ {
		if r, err := s.namingRules.Get(ctx, rules[i]); err == nil && r.AppliesTo == "repo" {
			p.ruleID = r.ID
		}
	}
	if !slices.Contains(rules, p.ruleID) {
		return p, invalidField("new_repo.naming_rule", "Choose one of your naming rules."), nil
	}
	stored, err := s.namingRules.Get(ctx, p.ruleID)
	if _, ok := namingRefusal(err); ok || err == nil && stored.AppliesTo != "repo" {
		return p, invalidField("new_repo.naming_rule", "That naming rule is not one for repositories."), nil
	} else if err != nil {
		return p, nil, err
	}
	p.rule = stored.Rule

	if id := deref(b.Template); id != "" {
		if !slices.Contains(repoTemplatesFor(ents), id) {
			return p, invalidField("new_repo.template", "Choose one of your repository templates."), nil
		}
		t, err := s.repoTemplates.Get(ctx, id)
		if ref, ok := projectsRefusal(err); ok && ref.status == http.StatusNotFound || err == nil && !t.Enabled {
			return p, invalidField("new_repo.template", "That repository template is not in use."), nil
		} else if err != nil {
			return p, nil, err
		}
		p.template = &t
		// Iglu holds no files of another repository, so only the provider
		// can copy one.
		if t.Source == "template_repo" && !p.generates() {
			return p, invalidField("new_repo.template", "That starter can only be a GitHub template repository used in a GitHub location. Choose another starter."), nil
		}
		// Unless the provider copies it itself, an igloo pushes the first
		// commit as the person (spec §10.1).
		if !p.generates() && !entitled[bool](ents, "source.git_push") {
			return p, invalidField("new_repo.template", "A starter is pushed to the new repository, and your policies do not let you push."), nil
		}
	}

	p.visibility = loc.DefaultVisibility
	if b.Visibility != nil {
		p.visibility = string(*b.Visibility)
	}
	widest := entitled[string](ents, "projects.allowed_visibility")
	if !slices.Contains(loc.AllowedVisibilities, p.visibility) || p.visibility == "internal" && widest != "internal" {
		return p, invalidField("new_repo.visibility", "That visibility is not allowed here."), nil
	}
	p.branch = loc.DefaultBranch
	if b.DefaultBranch != nil && *b.DefaultBranch != "" {
		p.branch = *b.DefaultBranch
	}
	if !branchName.MatchString(p.branch) || strings.Contains(p.branch, "..") || strings.HasSuffix(p.branch, "/") || strings.HasSuffix(p.branch, ".lock") {
		return p, invalidField("new_repo.default_branch", "Use a branch name such as main."), nil
	}

	vars, groups, err := s.namingRules.Person(ctx, userID)
	if ref, ok := namingRefusal(err); ok {
		return p, &ref, nil
	}
	if err != nil {
		return p, nil, err
	}
	vars.Now, vars.Seq, vars.Project, vars.Name = time.Now(), 1, project, project
	if g, ok := pickGroup(groups, group); ok {
		vars.Group = g.Name
		if vars.CostCentre == "" {
			vars.CostCentre = g.CostCentre
		}
	}
	p.vars = vars
	generated, err := naming.Render(p.rule.Template, vars)
	if err != nil {
		return p, invalidField("new_repo.naming_rule", "The rule's template cannot be used."), nil
	}
	p.name = generated
	p.numbered = numbered(p.rule) && deref(b.Name) == ""
	violations := p.rule.Check(generated, loc.Provider)
	if edited := deref(b.Name); edited != "" && edited != generated {
		p.name = edited
		if next, ok := p.rule.Offered(vars, edited); ok {
			p.vars = next
			violations = p.rule.Check(edited, loc.Provider)
		} else {
			violations = p.rule.CheckEdited(edited, loc.Provider)
		}
	}
	if len(violations) > 0 {
		return p, invalidField("new_repo.name", violations[0].Message), nil
	}
	return p, nil, nil
}

func invalidField(field, msg string) *refused {
	r := refusedP(http.StatusUnprocessableEntity, "invalid", msg)
	r.details = map[string]any{"field": field}
	return r
}

// nameTaken is the 409 that sends the person back to the name step, with a
// name to try when there is one.
func (p repoPlan) nameTaken(suggestion string) *refused {
	r := refusedP(http.StatusConflict, "name_taken", p.name+" is already taken there. Choose another name.")
	r.details = map[string]any{"field": "new_repo.name"}
	if suggestion != "" {
		r.details["suggestion"] = suggestion
	}
	return r
}

// generates says the provider makes the repository from the template
// itself (a GitHub template repository into a GitHub location), so there
// is no first commit to make.
func (p repoPlan) generates() bool {
	return p.template != nil && p.template.Source == "template_repo" && p.loc.Provider == source.GitHub &&
		strings.Count(p.template.Ref, "/") == 1
}

// providerRefusal maps a provider failure to what the person sees.
func providerRefusal(err error) *refused {
	switch {
	case errors.Is(err, source.ErrNeedsManage):
		return refusedP(http.StatusForbidden, "provider_link", "Iglu needs your permission to make Azure DevOps repositories. On your profile, under Azure DevOps, allow it (or link again), then try again. If there is nothing to allow, ask an admin to set up the push app.")
	case errors.Is(err, source.ErrSignIn):
		return refusedP(http.StatusForbidden, "provider_sign_in", "Sign in with this provider from your profile, then try again.")
	case errors.Is(err, source.ErrCannotCreate):
		return refusedP(http.StatusForbidden, "provider_refused", "The provider did not let you create a repository there. Ask its admins for the permission.")
	}
	return refusedP(http.StatusBadGateway, "provider_unavailable", "The provider could not be reached. Try again in a minute.")
}

// createRepo makes the planned repository for a project and records each
// step. A failure before the repository exists removes a just-made project
// (justMade), so nothing is left half-done; a failure after is recorded on
// the project with Retry.
func (s *Server) createRepo(ctx context.Context, userID string, p projects.Project, plan repoPlan, justMade bool) (*refused, error) {
	undo := func(ctx context.Context) error {
		if !justMade {
			return nil
		}
		return s.projects.Delete(ctx, p.ID)
	}
	if s.source == nil {
		return refusedP(http.StatusUnprocessableEntity, "invalid", "No source control provider is set up."), undo(ctx)
	}
	loc := plan.loc
	nr := source.NewRepo{Org: loc.Org, Project: loc.ADOProject, Name: plan.name, Visibility: plan.visibility}
	if plan.generates() {
		nr.Template = plan.template.Ref
	}
	taken, err := s.usedInIglu(ctx, plan.rule, plan.name)
	if err == nil && !taken {
		taken, err = s.source.Exists(ctx, userID, loc.Provider, loc.Org, loc.ADOProject, plan.name)
	}
	suggestion := ""
	if err == nil && taken {
		next, vars, ok := freeAfter(plan.rule, plan.vars, loc.Provider, s.repoUsed(ctx, userID, loc, plan.rule))
		switch {
		case ok && plan.numbered:
			plan.name, plan.vars, nr.Name, taken = next, vars, next, false
		case ok:
			suggestion = next
		}
	}
	var repo source.Repo
	if err == nil && taken {
		err = source.ErrRepoTaken
	}
	if err == nil {
		// From here a dropped request must not stop the record of what was
		// made at the provider (spec §10.1). Its client has its own timeout.
		ctx = context.WithoutCancel(ctx)
		repo, err = s.source.CreateRepo(ctx, userID, loc.Provider, nr)
	}
	details := map[string]any{"provider": loc.Provider, "location": loc.ID, "name": plan.name, "visibility": plan.visibility, "template": ""}
	if plan.template != nil {
		details["template"] = plan.template.ID
	}
	if err != nil {
		details["error"] = err.Error()
		s.record(ctx, audit.Event{Action: "project.repo_create", TargetType: "project", TargetID: p.ID, Outcome: audit.Failure, Details: details})
		if derr := undo(ctx); derr != nil {
			return nil, derr
		}
		if errors.Is(err, source.ErrRepoTaken) {
			// Taken between the check and the create: the next one, unchecked.
			if suggestion == "" {
				suggestion, _ = naming.Suggest(plan.rule, plan.vars)
			}
			return plan.nameTaken(suggestion), nil
		}
		return providerRefusal(err), nil
	}
	details["repo"] = repo.FullName
	s.record(ctx, audit.Event{Action: "project.repo_create", TargetType: "project", TargetID: p.ID, Outcome: audit.Success, Details: details})
	if _, err := s.projects.AddRepo(ctx, p.ID, projects.Repo{Provider: repo.Provider, FullName: repo.FullName, WebURL: repo.WebURL,
		CloneURL: repo.CloneURL, Created: true}, userID); err != nil {
		return nil, err
	}
	st := projects.Setup{LocationID: loc.ID, NamingRuleID: plan.ruleID, Provider: loc.Provider, FullName: repo.FullName,
		Visibility: plan.visibility, DefaultBranch: plan.branch, RepoStep: projects.StepDone,
		TeamStep: projects.StepSkipped, CommitStep: projects.StepSkipped}
	if plan.template != nil {
		st.TemplateID = plan.template.ID
		if !plan.generates() {
			// The first igloo for the project writes the starter (spec
			// §10.1 initial content), which needs git_push.
			st.CommitStep = projects.StepPending
		}
	}
	if loc.ProtectionID != "" {
		// Applied after the first commit, by projects.BranchGuard.
		st.ProtectionID, st.ProtectStep = loc.ProtectionID, projects.StepPending
	}
	team := loc.Provider == source.GitHub && loc.GitHubTeam != ""
	if team {
		// Saved as failed first, so Retry has the row if the server stops here.
		st.TeamStep, st.Problem = projects.StepFailed, "Repository created; the team "+loc.GitHubTeam+" has not been added."
	}
	if err := s.projects.SaveSetup(ctx, p.ID, st); err != nil || !team {
		return nil, err
	}
	st.Problem = ""
	st.TeamStep = s.addTeam(ctx, userID, p.ID, loc, repo.Name, &st.Problem)
	return nil, s.projects.SetSteps(ctx, p.ID, st)
}

// CreateProjectRepo makes a new repository for a project that exists
// (spec §28), with the checks, naming, starters and retry of a new one.
func (s *Server) CreateProjectRepo(ctx context.Context, request CreateProjectRepoRequestObject) (CreateProjectRepoResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return CreateProjectRepo401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, ref, err := s.managedProject(ctx, request.Project.String())
	if ref != nil {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	// The repository is made as the person asking, so their policies decide.
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	if !entitled[bool](ents, "projects.enabled") {
		return projectRefused(http.StatusForbidden, "forbidden", "Your policies do not let you make projects."), nil
	}
	var group *openapi_types.UUID
	if p.GroupID != "" {
		g := mustUUID(p.GroupID)
		group = &g
	}
	plan, ref, err := s.planRepo(ctx, session.UserID, ents, *request.Body, p.Name, group)
	if ref != nil {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	// A project keeps one setup record, so a new repository takes the place
	// of a finished one and waits for an unfinished one.
	// shortcut: two requests at once can both pass; the later record wins.
	st, ok, err := s.projects.Setup(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	unfinished := func(step string) bool { return step == projects.StepFailed || step == projects.StepPending }
	if ok && (unfinished(st.TeamStep) || unfinished(st.CommitStep)) {
		return projectRefused(http.StatusConflict, "setup_unfinished", "Finish setting up "+st.FullName+" first: it is not complete yet."), nil
	}
	// A skipped protection with a problem leaves the branch open too.
	if ok && (unfinished(st.ProtectStep) || st.ProtectProblem != "") {
		_, err := s.protections.Get(ctx, st.ProtectionID)
		var gone *projects.Problem // then nothing is owed
		if err == nil {
			return projectRefused(http.StatusConflict, "setup_unfinished", "Finish setting up "+st.FullName+" first: its default branch is not protected yet."), nil
		}
		if !errors.As(err, &gone) {
			return nil, err
		}
	}
	ref, err = s.createRepo(ctx, session.UserID, p, plan, false)
	if ref != nil {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	return CreateProjectRepo201JSONResponse(out), err
}

// addTeam gives the location's team the repository, audits it, and
// returns the step's state, noting a failure in problem.
func (s *Server) addTeam(ctx context.Context, userID, projectID string, loc projects.Location, repo string, problem *string) string {
	err := s.source.AddTeam(ctx, userID, loc.Org, loc.GitHubTeam, repo)
	details := map[string]any{"team": loc.GitHubTeam, "repo": loc.Org + "/" + repo}
	if err != nil {
		details["error"] = err.Error()
		s.record(ctx, audit.Event{Action: "project.team_add", TargetType: "project", TargetID: projectID, Outcome: audit.Failure, Details: details})
		*problem = "Repository created; the team " + loc.GitHubTeam + " could not be added."
		return projects.StepFailed
	}
	s.record(ctx, audit.Event{Action: "project.team_add", TargetType: "project", TargetID: projectID, Outcome: audit.Success, Details: details})
	return projects.StepDone
}

// RetryProjectSetup runs a project's failed setup steps again.
func (s *Server) RetryProjectSetup(ctx context.Context, request RetryProjectSetupRequestObject) (RetryProjectSetupResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return RetryProjectSetup401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, ref, err := s.managedProject(ctx, request.Project.String())
	if ref != nil {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	st, ok, err := s.projects.Setup(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	protected := false
	if ok && s.branchGuard != nil {
		var e *audit.Event
		if e, protected, err = s.branchGuard.Retry(ctx, p.ID); err != nil {
			return nil, err
		}
		if e != nil {
			s.record(ctx, *e)
		}
	}
	switch {
	case ok && st.TeamStep == projects.StepFailed:
		loc, err := s.repoLocations.Get(ctx, st.LocationID)
		if err != nil {
			return projectRefused(http.StatusConflict, "nothing_to_retry", "The repository location is gone, so the step cannot run again."), nil
		}
		st.Problem = ""
		name := st.FullName[strings.LastIndex(st.FullName, "/")+1:]
		st.TeamStep = s.addTeam(ctx, session.UserID, p.ID, loc, name, &st.Problem)
		if err := s.projects.SetSteps(ctx, p.ID, st); err != nil {
			return nil, err
		}
	case ok && st.CommitStep == projects.StepFailed:
		return s.retryInitialCommit(ctx, p, session, acc, manager)
	case !protected:
		return projectRefused(http.StatusConflict, "nothing_to_retry", "No step of this project's setup failed."), nil
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	return RetryProjectSetup200JSONResponse(out), err
}

// retryInitialCommit runs the initial commit again in one of the person's
// running igloos of the project, where it is made (spec §10.1).
func (s *Server) retryInitialCommit(ctx context.Context, p projects.Project, session identity.Session, acc projects.Access, manager bool) (RetryProjectSetupResponseObject, error) {
	igs, err := s.projects.Igloos(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(igs, func(ig projects.Igloo) bool { return ig.OwnerID == session.UserID && ig.Status == "running" })
	if i < 0 || s.igloos == nil {
		return projectRefused(http.StatusConflict, "needs_igloo", "Start an igloo for this project: the initial commit is made in it."), nil
	}
	var refusal *igloos.Refusal
	if err := s.igloos.InitStarter(ctx, igs[i].ID); errors.As(err, &refusal) {
		return projectRefused(http.StatusConflict, refusal.Code, refusal.Message), nil
	} else if err != nil {
		return nil, err
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	return RetryProjectSetup200JSONResponse(out), err
}

func setupRow(st projects.Setup) map[string]any {
	row := map[string]any{"location": st.LocationID, "provider": st.Provider, "full_name": st.FullName,
		"visibility": st.Visibility, "default_branch": st.DefaultBranch, "repo_step": st.RepoStep,
		"team_step": st.TeamStep, "commit_step": st.CommitStep, "problem": st.Problem, "protect_step": st.ProtectStep, "protect_problem": st.ProtectProblem, "updated_at": st.UpdatedAt}
	if st.TemplateID != "" {
		row["template"] = st.TemplateID
	}
	if st.ProtectionID != "" {
		row["protection_profile"] = st.ProtectionID
	}
	return row
}

func (r refused) VisitRetryProjectSetupResponse(w http.ResponseWriter) error { return r.write(w) }

// GetProjectChoices lists what the person may choose when making a
// project, from their policies, in policy order (spec §10.1).
func (s *Server) GetProjectChoices(ctx context.Context, _ GetProjectChoicesRequestObject) (GetProjectChoicesResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return GetProjectChoices401JSONResponse{unauthenticated}, nil
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	out := GetProjectChoices200JSONResponse{Enabled: entitled[bool](ents, "projects.enabled"),
		CreateRepos: entitled[bool](ents, "projects.create_repos"), Collaborators: entitled[bool](ents, "projects.collaborators"),
		GitPush: entitled[bool](ents, "source.git_push"), AllowedVisibility: GetProjectChoices200JSONResponseBodyAllowedVisibility(entitled[string](ents, "projects.allowed_visibility")),
		Locations: []RepoLocation{}, NamingRules: []NamingRule{}, Templates: []RepoTemplate{}, Groups: []NamedRef{}}
	if out.AllowedVisibility == "" {
		out.AllowedVisibility = "private"
	}
	for _, id := range entitled[[]string](ents, "projects.repo_locations") {
		if l, err := s.repoLocations.Get(ctx, id); err == nil && l.Enabled && !(s.noMicrosoft && l.Provider == source.AzureDevOps) {
			out.Locations = append(out.Locations, repoLocationRow(l))
		}
	}
	for _, id := range entitled[[]string](ents, "projects.naming_rules") {
		if r, err := s.namingRules.Get(ctx, id); err == nil && r.AppliesTo == "repo" {
			out.NamingRules = append(out.NamingRules, namingRuleRow(r))
		}
	}
	for _, id := range repoTemplatesFor(ents) {
		if t, err := s.repoTemplates.Get(ctx, id); err == nil && t.Enabled {
			out.Templates = append(out.Templates, repoTemplateRow(t))
		}
	}
	_, groups, err := s.namingRules.Person(ctx, session.UserID)
	if _, ok := namingRefusal(err); !ok && err != nil {
		return nil, err
	}
	for _, g := range groups {
		out.Groups = append(out.Groups, NamedRef{Id: mustUUID(g.ID), Name: g.Name})
	}
	return out, nil
}

// repoTemplatesFor is the starters a person may use: the ones their policies
// name, and the guided samples unless learning.samples hides them (spec §29.1).
func repoTemplatesFor(ents map[string]entitlements.Field) []string {
	ids := entitled[[]string](ents, "projects.repo_templates")
	if entitled[bool](ents, "learning.samples") {
		for _, id := range []string{"analyst-sample", "developer-sample"} {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func (r refused) VisitCreateProjectRepoResponse(w http.ResponseWriter) error { return r.write(w) }
