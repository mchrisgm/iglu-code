package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/source"
	"go.yaml.in/yaml/v3"
)

// projectActor is the signed-in person with whether they manage every
// project (catalog.projects.manage).
func (s *Server) projectActor(ctx context.Context) (identity.Session, bool, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return session, false, err
	}
	return session, held.Authorize("catalog.projects.manage", roles.Resource{}).Allowed, nil
}

// projectFor returns a project the person may see, with what they may do.
// Anyone else gets not_found, so a project's existence does not leak.
func (s *Server) projectFor(ctx context.Context, id string) (projects.Project, identity.Session, projects.Access, bool, error) {
	session, manager, err := s.projectActor(ctx)
	if err != nil {
		return projects.Project{}, session, projects.Access{}, false, err
	}
	p, err := s.projects.Get(ctx, id)
	if err != nil {
		return p, session, projects.Access{}, manager, err
	}
	acc, err := s.projects.AccessOf(ctx, p, session.UserID)
	if err != nil {
		return p, session, acc, manager, err
	}
	missing := &projects.Problem{Code: "not_found", Message: "There is no such project."}
	if !acc.See && !manager {
		return p, session, acc, manager, missing
	}
	// Across an information barrier from the owner a collaborator, or an
	// admin looking in, has no such project (spec §5.9).
	if !acc.Owner {
		stop, err := s.barrierStop(ctx, session, p.OwnerID, barriers.Inspect, barriers.Resource{Kind: barriers.Project, ID: p.ID})
		if err != nil {
			return p, session, projects.Access{}, manager, err
		}
		if stop != nil {
			return p, session, projects.Access{}, manager, missing
		}
	}
	return p, session, acc, manager, nil
}

func projectRow(p projects.Project, me string) map[string]any {
	row := map[string]any{"id": p.ID, "name": p.Name, "slug": p.Slug, "description": p.Description,
		"owner": map[string]any{"id": p.OwnerID, "name": p.OwnerName}, "created_at": p.CreatedAt,
		"repo_count": p.RepoCount, "igloo_count": p.IglooCount, "mine": p.OwnerID == me}
	if p.GroupID != "" {
		row["group"] = map[string]any{"id": p.GroupID, "name": p.GroupName}
	}
	if p.ArchivedAt != nil {
		row["archived_at"] = *p.ArchivedAt
	}
	return row
}

// detail is the project page: its links, people and recent activity.
func (s *Server) projectDetail(ctx context.Context, p projects.Project, session identity.Session, acc projects.Access, manager bool) (ProjectDetail, error) {
	repos, err := s.projects.Repos(ctx, p.ID)
	if err != nil {
		return ProjectDetail{}, err
	}
	members, err := s.projects.Members(ctx, p.ID)
	if err != nil {
		return ProjectDetail{}, err
	}
	igloos, err := s.projects.Igloos(ctx, p.ID)
	if err != nil {
		return ProjectDetail{}, err
	}
	sites, err := s.projects.Sites(ctx, p.ID)
	if err != nil {
		return ProjectDetail{}, err
	}
	// Two collaborators may stand across a barrier the owner is on neither
	// side of: they do not see each other, or each other's igloos (spec §5.9).
	barred, err := s.barredThings(ctx, session)
	if err != nil {
		return ProjectDetail{}, err
	}
	members = slices.DeleteFunc(members, func(m projects.Member) bool { return barred(m.UserID, "", "") })
	igloos = slices.DeleteFunc(igloos, func(i projects.Igloo) bool { return barred(i.OwnerID, barriers.Igloo, i.ID) })
	p.RepoCount, p.IglooCount = len(repos), len(igloos)
	row := projectRow(p, session.UserID)
	repoRows, memberRows, iglooRows, siteRows, activity := []any{}, []any{}, []any{}, []any{}, []any{}
	for _, r := range repos {
		repoRows = append(repoRows, map[string]any{"provider": r.Provider, "full_name": r.FullName, "web_url": r.WebURL,
			"clone_url": r.CloneURL, "created": r.Created, "added_at": r.AddedAt})
	}
	for _, m := range members {
		memberRows = append(memberRows, map[string]any{"id": m.UserID, "name": m.Name, "email": m.Email, "added_at": m.AddedAt})
	}
	for _, i := range igloos {
		iglooRows = append(iglooRows, map[string]any{"id": i.ID, "name": i.Name, "status": i.Status,
			"owner": map[string]any{"id": i.OwnerID, "name": i.OwnerName}})
	}
	for _, site := range sites {
		siteRows = append(siteRows, map[string]any{"id": site.ID, "name": site.Name, "igloo": site.IglooID})
	}
	if s.audit != nil {
		events, err := s.audit.Find(ctx, audit.Filter{TargetType: "project", TargetID: p.ID}, 0, 20)
		if err != nil {
			return ProjectDetail{}, err
		}
		for _, e := range events {
			activity = append(activity, map[string]any{"at": e.TS, "action": e.Action, "actor": e.ActorName, "failed": e.Outcome != audit.Success})
		}
	}
	if st, ok, err := s.projects.Setup(ctx, p.ID); err != nil {
		return ProjectDetail{}, err
	} else if ok {
		setup := setupRow(st)
		if s.repoTemplates != nil && st.TemplateID != "" {
			// A starter since removed just suggests nothing.
			if t, err := s.repoTemplates.Get(ctx, st.TemplateID); err == nil && t.SuggestedIglooTemplate != "" {
				setup["igloo_template"] = t.SuggestedIglooTemplate
			}
		}
		row["setup"] = setup
	}
	open := p.ArchivedAt == nil
	row["repos"], row["members"], row["igloos"], row["sites"], row["activity"] = repoRows, memberRows, iglooRows, siteRows, activity
	row["can_manage"] = open && (acc.Owner || manager)
	row["can_change_owner"] = acc.Owner || manager
	row["can_share"] = false
	if open && (manager || acc.Owner && s.entitledBool(ctx, session.UserID, "projects.collaborators")) {
		row["can_share"] = true
	}
	warnings := []ProjectAccessWarning{}
	if open && (acc.Owner || manager) {
		if warnings, err = s.accessWarnings(ctx, p.ID, members); err != nil {
			return ProjectDetail{}, err
		}
	}
	row["access_warnings"] = warnings
	return reread[ProjectDetail](row)
}

// entitledBool reads a true-or-false entitlement; false when unreadable.
func (s *Server) entitledBool(ctx context.Context, userID, key string) bool {
	ents, err := s.entitlements.For(ctx, userID)
	return err == nil && entitled[bool](ents, key)
}

// ListProjects lists my projects and those shared with me (spec §10.1).
func (s *Server) ListProjects(ctx context.Context, request ListProjectsRequestObject) (ListProjectsResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ListProjects401JSONResponse{unauthenticated}, nil
	}
	session, manager, err := s.projectActor(ctx)
	if err != nil {
		return nil, err
	}
	all := request.Params.All != nil && *request.Params.All
	if all && !manager {
		return projectRefused(http.StatusForbidden, "forbidden", "Only those who manage projects may see every project."), nil
	}
	list, err := s.projects.List(ctx, session.UserID, all)
	if err != nil {
		return nil, err
	}
	barred, err := s.barredThings(ctx, session)
	if err != nil {
		return nil, err
	}
	rows := make([]any, 0, len(list))
	for _, p := range list {
		if !barred(p.OwnerID, barriers.Project, p.ID) {
			rows = append(rows, projectRow(p, session.UserID))
		}
	}
	out, err := reread[ListProjects200JSONResponse](map[string]any{"projects": rows})
	return out, err
}

// CreateProject makes a project, optionally around existing repositories.
func (s *Server) CreateProject(ctx context.Context, request CreateProjectRequestObject) (CreateProjectResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return CreateProject401JSONResponse{unauthenticated}, nil
	}
	session, manager, err := s.projectActor(ctx)
	if err != nil {
		return nil, err
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	if !entitled[bool](ents, "projects.enabled") {
		return projectRefused(http.StatusForbidden, "forbidden", "Your policies do not let you make projects."), nil
	}
	b := request.Body
	d := projects.Draft{Name: b.Name, Description: deref(b.Description)}
	if b.Group != nil {
		d.GroupID = b.Group.String()
		if _, groups, err := s.namingRules.Person(ctx, session.UserID); err != nil {
			return nil, err
		} else if !slices.ContainsFunc(groups, func(g naming.Group) bool { return g.ID == d.GroupID }) {
			return projectRefused(http.StatusUnprocessableEntity, "invalid", "Choose one of your groups."), nil
		}
	}
	// The person's project naming rules (spec §10.1): those of their naming
	// rules that apply to projects.
	why, err := s.namingRules.Problem(ctx, entitled[[]string](ents, "projects.naming_rules"), "project", session.UserID, strings.TrimSpace(b.Name), time.Now())
	if err != nil {
		return nil, err
	}
	if why != "" {
		return invalidField("name", why), nil
	}
	var repos []projects.Repo
	for _, ref := range deref(b.Repos) {
		r, refusal := s.cloneable(ctx, session.UserID, string(ref.Provider), ref.FullName)
		if refusal != nil {
			return refusal, nil
		}
		repos = append(repos, r)
	}
	var plan *repoPlan
	if b.NewRepo != nil {
		pl, refusal, err := s.planRepo(ctx, session.UserID, ents, *b.NewRepo, b.Name, b.Group)
		if refusal != nil || err != nil {
			return refusalOrNil(refusal), err
		}
		plan = &pl
	}
	var p projects.Project
	names := []string{}
	finish := func(ctx context.Context) error {
		for _, r := range repos {
			if _, err := s.projects.AddRepo(ctx, p.ID, r, session.UserID); err != nil {
				return err
			}
			names = append(names, r.Provider+":"+r.FullName)
		}
		s.record(ctx, audit.Event{Action: "project.create", TargetType: "project", TargetID: p.ID, Outcome: audit.Success,
			Details: map[string]any{"name": p.Name, "slug": p.Slug, "group": p.GroupID, "repos": names}})
		return nil
	}
	err = s.together(ctx, func(ctx context.Context) (err error) {
		p, err = s.projects.Create(ctx, session.UserID, d, entitled[int](ents, "projects.max_projects"))
		if err != nil || plan != nil {
			return err
		}
		return finish(ctx)
	})
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	if plan != nil {
		if refusal, err := s.createRepo(ctx, session.UserID, p, *plan, true); refusal != nil || err != nil {
			return refusalOrNil(refusal), err
		}
		if err := s.together(ctx, finish); err != nil {
			return nil, err
		}
	}
	out, err := s.projectDetail(ctx, p, session, projects.Access{See: true, Owner: true}, manager)
	return CreateProject201JSONResponse(out), err
}

// cloneable checks that the person can clone the repository now, as the
// clone dialog would (spec §10).
func (s *Server) cloneable(ctx context.Context, userID, provider, fullName string) (projects.Repo, *refused) {
	if s.source == nil {
		return projects.Repo{}, refusedP(http.StatusUnprocessableEntity, "invalid", "No source control provider is set up.")
	}
	r, err := s.source.Repo(ctx, userID, provider, fullName)
	if errors.Is(err, source.ErrNoRepo) || errors.Is(err, source.ErrSignIn) {
		return projects.Repo{}, refusedP(http.StatusUnprocessableEntity, "invalid", "You cannot use "+fullName+": it is not among the repositories you may clone.")
	}
	if err != nil {
		return projects.Repo{}, refusedP(http.StatusBadGateway, "provider_unavailable", "The provider could not be reached. Try again in a minute.")
	}
	return projects.Repo{Provider: r.Provider, FullName: r.FullName, WebURL: r.WebURL, CloneURL: r.CloneURL}, nil
}

// GetProject returns the project page.
func (s *Server) GetProject(ctx context.Context, request GetProjectRequestObject) (GetProjectResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return GetProject401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, err := s.projectFor(ctx, request.Project.String())
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	if err == nil && s.barriers != nil && !acc.Owner {
		var c *barriers.Crossing
		if c, err = s.barriers.Between(ctx, session.UserID, p.OwnerID, barriers.Resource{Kind: barriers.Project, ID: p.ID}); c != nil {
			row := crossingRow(*c)
			out.Crossing = &row
		}
	}
	return GetProject200JSONResponse(out), err
}

// managedProject is a project the person may change: its owner or a
// manager, and not archived.
func (s *Server) managedProject(ctx context.Context, id string) (projects.Project, identity.Session, projects.Access, bool, *refused, error) {
	p, session, acc, manager, err := s.projectFor(ctx, id)
	if ref, ok := projectsRefusal(err); ok {
		return p, session, acc, manager, &ref, nil
	}
	if err != nil {
		return p, session, acc, manager, nil, err
	}
	if !acc.Owner && !manager {
		return p, session, acc, manager, refusedP(http.StatusForbidden, "forbidden", "Only the project's owner may change it."), nil
	}
	if p.ArchivedAt != nil {
		return p, session, acc, manager, refusedP(http.StatusConflict, "archived", "This project is archived and can no longer be changed."), nil
	}
	return p, session, acc, manager, nil, nil
}

// ExportProject answers with what the project page lists as a YAML file
// (spec §10.1). It reads the page's own detail, so it shows nobody more.
func (s *Server) ExportProject(ctx context.Context, request ExportProjectRequestObject) (ExportProjectResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ExportProject401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, err := s.projectFor(ctx, request.Project.String())
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	d, err := s.projectDetail(ctx, p, session, acc, manager)
	if err != nil {
		return nil, err
	}
	// Through JSON, so the file has the API's field names.
	raw, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	var all map[string]any
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, k := range []string{"name", "description", "owner", "repos", "members", "igloos", "sites"} {
		out[k] = all[k]
	}
	out["collaborators"] = out["members"]
	delete(out, "members")
	body, err := yaml.Marshal(out)
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "project.export_settings", TargetType: "project", TargetID: p.ID, Outcome: audit.Success, Details: map[string]any{"name": p.Name, "sha256": hashOf(body)}})
	return objectFile{format: "yaml", name: p.Name + ".yaml", body: body}, nil
}

// ChangeProject changes a project's name, description and group (spec §28).
func (s *Server) ChangeProject(ctx context.Context, request ChangeProjectRequestObject) (ChangeProjectResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ChangeProject401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, ref, err := s.managedProject(ctx, request.Project.String())
	if ref != nil {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	before, after, b := p, p, request.Body
	if b.Name != nil {
		after.Name = strings.TrimSpace(*b.Name)
	}
	if b.Description != nil {
		after.Description = *b.Description
	}
	if b.Group != nil && *b.Group != p.GroupID {
		after.GroupID = *b.Group
		// The project is the owner's, whoever edits it, so its group and
		// name are held to what the owner may have.
		if after.GroupID != "" {
			_, groups, err := s.namingRules.Person(ctx, p.OwnerID)
			if err != nil {
				return nil, err
			}
			if !slices.ContainsFunc(groups, func(g naming.Group) bool { return g.ID == after.GroupID }) {
				return projectRefused(http.StatusUnprocessableEntity, "invalid", "Choose one of the owner's groups."), nil
			}
		}
	}
	if after.Name != before.Name && after.Name != "" {
		ents, err := s.entitlements.For(ctx, p.OwnerID)
		if err != nil {
			return nil, err
		}
		why, err := s.namingRules.Problem(ctx, entitled[[]string](ents, "projects.naming_rules"), "project", p.OwnerID, after.Name, time.Now())
		if err != nil {
			return nil, err
		}
		if why != "" {
			return invalidField("name", why), nil
		}
	}
	changed := map[string]any{}
	for field, v := range map[string][2]string{"name": {before.Name, after.Name}, "description": {before.Description, after.Description}, "group": {before.GroupID, after.GroupID}} {
		if v[0] != v[1] {
			changed[field] = map[string]string{"before": v[0], "after": v[1]}
		}
	}
	if len(changed) > 0 {
		err := s.recording(ctx, audit.Event{Action: "project.change", TargetType: "project", TargetID: p.ID, Outcome: audit.Success, Details: changed},
			func(ctx context.Context) error { return s.projects.Update(ctx, after) })
		if err != nil {
			if ref, ok := projectsRefusal(err); ok {
				return ref, nil
			}
			return nil, err
		}
		if p, err = s.projects.Get(ctx, p.ID); err != nil {
			return nil, err
		}
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	return ChangeProject200JSONResponse(out), err
}

// ChangeProjectOwner gives a project to someone else (spec §10.1). An
// archived one too: its owner may still need to be erased.
func (s *Server) ChangeProjectOwner(ctx context.Context, request ChangeProjectOwnerRequestObject) (ChangeProjectOwnerResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ChangeProjectOwner401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, err := s.projectFor(ctx, request.Project.String())
	if ref, ok := projectsRefusal(err); ok {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	if !acc.Owner && !manager {
		return projectRefused(http.StatusForbidden, "forbidden", "Only the project's owner may give it to someone else."), nil
	}
	to := request.Body.Owner.String()
	if to != p.OwnerID {
		members, err := s.projects.Members(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		// The new owner may not stand across a barrier from the old one or
		// a collaborator (spec §5.9), as a collaborator being added may not.
		others := []string{p.OwnerID}
		for _, m := range members {
			others = append(others, m.UserID)
		}
		for _, other := range others {
			if other == to {
				continue
			}
			var stop *barriers.Stop
			on := barriers.Resource{Kind: barriers.Project, ID: p.ID}
			if other == session.UserID {
				stop, err = s.barrierStop(ctx, session, to, barriers.Membership, on)
			} else if s.barriers != nil {
				stop, err = s.barriers.Check(ctx, other, to, on)
			}
			if err != nil {
				return nil, err
			}
			if stop != nil {
				return projectRefused(http.StatusForbidden, "barrier", "An information barrier ("+stop.Name+") keeps this person from the project."), nil
			}
		}
		ents, err := s.entitlements.For(ctx, to)
		var unknown *groups.Problem // ChangeOwner answers for a person who does not exist
		if err != nil && !errors.As(err, &unknown) {
			return nil, err
		}
		if err != nil || !entitled[bool](ents, "projects.enabled") {
			return projectRefused(http.StatusUnprocessableEntity, "invalid", "Their policies do not let them have projects."), nil
		}
		err = s.recording(ctx, audit.Event{Action: "project.owner_change", TargetType: "project", TargetID: p.ID, Outcome: audit.Success,
			Details: map[string]any{"name": p.Name, "before": p.OwnerID, "after": to}}, func(ctx context.Context) error {
			return s.projects.ChangeOwner(ctx, p, to, session.UserID, entitled[int](ents, "projects.max_projects"))
		})
		if err != nil {
			if ref, ok := projectsRefusal(err); ok {
				return ref, nil
			}
			return nil, err
		}
		if p, err = s.projects.Get(ctx, p.ID); err != nil {
			return nil, err
		}
		if acc, err = s.projects.AccessOf(ctx, p, session.UserID); err != nil {
			return nil, err
		}
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	return ChangeProjectOwner200JSONResponse(out), err
}

// ArchiveProject archives a project.
func (s *Server) ArchiveProject(ctx context.Context, request ArchiveProjectRequestObject) (ArchiveProjectResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return ArchiveProject401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, ref, err := s.managedProject(ctx, request.Project.String())
	if ref != nil {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	err = s.recording(ctx, audit.Event{Action: "project.archive", TargetType: "project", TargetID: p.ID, Outcome: audit.Success, Details: map[string]any{"name": p.Name}},
		func(ctx context.Context) error { return s.projects.Archive(ctx, p.ID) })
	if err != nil {
		if ref, ok := projectsRefusal(err); ok {
			return ref, nil
		}
		return nil, err
	}
	if p, err = s.projects.Get(ctx, p.ID); err != nil {
		return nil, err
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	return ArchiveProject200JSONResponse(out), err
}

// AddProjectRepo links an existing repository the person can clone.
func (s *Server) AddProjectRepo(ctx context.Context, request AddProjectRepoRequestObject) (AddProjectRepoResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return AddProjectRepo401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, ref, err := s.managedProject(ctx, request.Project.String())
	if ref != nil {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	r, refusal := s.cloneable(ctx, session.UserID, string(request.Body.Provider), request.Body.FullName)
	if refusal != nil {
		return refusal, nil
	}
	err = s.together(ctx, func(ctx context.Context) error {
		added, err := s.projects.AddRepo(ctx, p.ID, r, session.UserID)
		if added {
			s.record(ctx, audit.Event{Action: "project.repo_add", TargetType: "project", TargetID: p.ID, Outcome: audit.Success,
				Details: map[string]any{"provider": r.Provider, "repo": r.FullName}})
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	return AddProjectRepo200JSONResponse(out), err
}

// RemoveProjectRepo unlinks a repository.
func (s *Server) RemoveProjectRepo(ctx context.Context, request RemoveProjectRepoRequestObject) (RemoveProjectRepoResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return RemoveProjectRepo401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, ref, err := s.managedProject(ctx, request.Project.String())
	if ref != nil {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	err = s.recording(ctx, audit.Event{Action: "project.repo_remove", TargetType: "project", TargetID: p.ID, Outcome: audit.Success,
		Details: map[string]any{"provider": string(request.Params.Provider), "repo": request.Params.FullName}}, func(ctx context.Context) error {
		return s.projects.RemoveRepo(ctx, p.ID, string(request.Params.Provider), request.Params.FullName)
	})
	if err != nil {
		if ref, ok := projectsRefusal(err); ok {
			return ref, nil
		}
		return nil, err
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	return RemoveProjectRepo200JSONResponse(out), err
}

// SetProjectMembers sets the collaborators and warns about repositories a
// collaborator cannot reach at the provider.
func (s *Server) SetProjectMembers(ctx context.Context, request SetProjectMembersRequestObject) (SetProjectMembersResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return SetProjectMembers401JSONResponse{unauthenticated}, nil
	}
	p, session, acc, manager, ref, err := s.managedProject(ctx, request.Project.String())
	if ref != nil {
		return ref, nil
	}
	if err != nil {
		return nil, err
	}
	if !manager && !s.entitledBool(ctx, session.UserID, "projects.collaborators") {
		return projectRefused(http.StatusForbidden, "forbidden", "Your policies do not let you add collaborators."), nil
	}
	before, err := s.projects.Members(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(request.Body.Members))
	for i, m := range request.Body.Members {
		ids[i] = m.String()
	}
	// A collaborator may not stand across an information barrier from the
	// owner (spec §5.9); someone already in is not asked again.
	for _, id := range ids {
		if slices.ContainsFunc(before, func(m projects.Member) bool { return m.UserID == id }) {
			continue
		}
		var stop *barriers.Stop
		if session.UserID == p.OwnerID {
			stop, err = s.barrierStop(ctx, session, id, barriers.Membership, barriers.Resource{Kind: barriers.Project, ID: p.ID})
		} else if s.barriers != nil { // a manager: the barrier is the owner's, nothing for them to record
			stop, err = s.barriers.Check(ctx, p.OwnerID, id, barriers.Resource{Kind: barriers.Project, ID: p.ID})
		}
		if err != nil {
			return nil, err
		}
		if stop != nil {
			return projectRefused(http.StatusForbidden, "barrier", "An information barrier ("+stop.Name+") keeps this person from the project."), nil
		}
	}
	err = s.together(ctx, func(ctx context.Context) error {
		if err := s.projects.SetMembers(ctx, p, ids, session.UserID); err != nil {
			return err
		}
		after, err := s.projects.Members(ctx, p.ID)
		if err != nil {
			return err
		}
		s.record(ctx, audit.Event{Action: "project.members_change", TargetType: "project", TargetID: p.ID, Outcome: audit.Success,
			Details: map[string]any{"before": memberIDs(before), "after": memberIDs(after)}})
		return nil
	})
	if err != nil {
		if ref, ok := projectsRefusal(err); ok {
			return ref, nil
		}
		return nil, err
	}
	out, err := s.projectDetail(ctx, p, session, acc, manager)
	if err != nil {
		return nil, err
	}
	return reread[SetProjectMembers200JSONResponse](struct {
		ProjectDetail
		Warnings []ProjectAccessWarning `json:"warnings"`
	}{out, *out.AccessWarnings})
}

func memberIDs(ms []projects.Member) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.UserID
	}
	return out
}

// accessWarnings names each collaborator and repository where the provider
// would not let the collaborator clone, as far as Iglu can see with their
// own sign-in.
func (s *Server) accessWarnings(ctx context.Context, projectID string, members []projects.Member) ([]ProjectAccessWarning, error) {
	out := []ProjectAccessWarning{}
	if s.source == nil {
		return out, nil
	}
	repos, err := s.projects.Repos(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for _, m := range members {
		for _, r := range repos {
			_, err := s.source.Repo(ctx, m.UserID, r.Provider, r.FullName)
			msg := ""
			switch {
			case err == nil:
				continue
			case errors.Is(err, source.ErrSignIn):
				msg = m.Name + " has not signed in with this provider, so Iglu cannot tell whether they can use it."
			case errors.Is(err, source.ErrNoRepo):
				msg = m.Name + " cannot use this repository. Ask its admins at the provider to give them access."
			default:
				msg = "Iglu could not check " + m.Name + "'s access just now."
			}
			out = append(out, ProjectAccessWarning{Member: NamedRef{Id: mustUUID(m.UserID), Name: m.Name}, Repo: r.FullName, Message: msg})
		}
	}
	return out, nil
}

func projectRefused(status int, code, msg string) refused {
	return refused{status: status, body: Error{Error: code, Message: msg}}
}

// refusalOrNil returns the refusal as a response, or nil for none, so a
// nil *refused does not become a non-nil interface.
func refusalOrNil(r *refused) CreateProjectResponseObject {
	if r == nil {
		return nil
	}
	return *r
}

func refusedP(status int, code, msg string) *refused {
	r := projectRefused(status, code, msg)
	return &r
}

func (r refused) VisitListProjectsResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r refused) VisitCreateProjectResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitGetProjectResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitExportProjectResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitChangeProjectOwnerResponse(w http.ResponseWriter) error {
	return r.write(w)
}
func (r refused) VisitArchiveProjectResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitChangeProjectResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitAddProjectRepoResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitRemoveProjectRepoResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitSetProjectMembersResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitFindProjectPeopleResponse(w http.ResponseWriter) error { return r.write(w) }

// FindProjectPeople lets whoever may share a project find the people to share
// it with (spec §10.1): id and name only, active, and never across a barrier.
func (s *Server) FindProjectPeople(ctx context.Context, request FindProjectPeopleRequestObject) (FindProjectPeopleResponseObject, error) {
	if _, ok := currentSession(ctx); !ok {
		return FindProjectPeople401JSONResponse{unauthenticated}, nil
	}
	session, manager, err := s.projectActor(ctx)
	if err != nil {
		return nil, err
	}
	may := manager || s.entitledBool(ctx, session.UserID, "projects.collaborators")
	if !may {
		// An owner looks for a successor (Change owner) without it.
		list, err := s.projects.List(ctx, session.UserID, false)
		if err != nil {
			return nil, err
		}
		may = slices.ContainsFunc(list, func(p projects.Project) bool { return p.OwnerID == session.UserID })
	}
	if !may {
		return projectRefused(http.StatusForbidden, "forbidden", "Your policies do not let you add collaborators."), nil
	}
	q := strings.TrimSpace(request.Params.Q)
	if n := utf8.RuneCountInString(q); n < 2 || n > 100 {
		return projectRefused(http.StatusUnprocessableEntity, "invalid", "Type at least 2 characters of a name."), nil
	}
	users, _, err := s.identity.Users(ctx, identity.UserFilter{Query: q, Status: "active", Everywhere: true})
	if err != nil {
		return nil, err
	}
	out := FindProjectPeople200JSONResponse{People: []NamedRef{}}
	for _, u := range users {
		if stop, err := s.barrierBetween(ctx, session, u.ID); err != nil {
			return nil, err
		} else if stop != nil {
			continue
		}
		id, err := uuid.Parse(u.ID)
		if err != nil {
			return nil, err
		}
		out.People = append(out.People, NamedRef{Id: id, Name: u.Name})
		if len(out.People) == 20 {
			break
		}
	}
	return out, nil
}
