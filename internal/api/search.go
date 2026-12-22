package api

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/search"
	"github.com/mchrisgm/iglu-code/internal/source"
)

// adminSearch is the permission that lets an admin find each type of object,
// as the admin pages for that type ask (spec §29.2: "within their scope").
var adminSearch = map[string]roles.Permission{
	search.Setting:         "system.read",
	search.SettingCategory: "system.read",
	search.Group:           "groups.read",
	search.Policy:          "policies.read",
	search.Person:          "users.read",
	search.Role:            "roles.read",
	search.Template:        "policies.read",
	search.DataSource:      "policies.read",
	search.ChangeRequest:   "policies.read",
	search.Site:            "hosting.read_all",
	search.SiteName:        "hosting.names.manage",
	search.Alert:           "alerts.read",
}

// globalOnly are the types whose admin pages need the permission for the
// whole organisation.
var globalOnly = []string{search.Setting, search.SettingCategory, search.Role, search.Template, search.ChangeRequest, search.SiteName}

// Search finds what the signed-in person may see (spec §29.2).
func (s *Server) Search(ctx context.Context, req SearchRequestObject) (SearchResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return Search401JSONResponse(unauthenticated), nil
	}
	p := req.Params
	if p.Q != nil && len(*p.Q) > 200 {
		return Search400JSONResponse{ErrorJSONResponse{Error: "invalid_query", Message: "Search for at most 200 characters."}}, nil
	}
	access, err := s.searchAccess(ctx, session)
	if err != nil {
		return nil, err
	}
	out := SearchResults{Groups: []SearchGroup{}, Starting: []SearchResult{}}
	if p.Q == nil || *p.Q == "" {
		hits, err := s.search.Starting(ctx, access)
		if err != nil {
			return nil, err
		}
		if hits, err = s.viewableSites(ctx, session.UserID, access.SharedSites, hits); err != nil {
			return nil, err
		}
		results, err := s.searchResults(ctx, session, access.SharedSites, hits)
		if err != nil {
			return nil, err
		}
		out.Starting = results
		return Search200JSONResponse(out), nil
	}
	only, limit := "", 5
	if p.Type != nil {
		only = string(*p.Type)
	}
	if p.Limit != nil {
		limit = *p.Limit
	}
	hits, err := s.search.Find(ctx, access, *p.Q, only, limit)
	if err != nil {
		return nil, err
	}
	if hits, err = s.viewableSites(ctx, session.UserID, access.SharedSites, hits); err != nil {
		return nil, err
	}
	results, err := s.searchResults(ctx, session, access.SharedSites, hits)
	if err != nil {
		return nil, err
	}
	for i, h := range hits {
		if n := len(out.Groups); n == 0 || string(out.Groups[n-1].Type) != h.Type {
			out.Groups = append(out.Groups, SearchGroup{Type: SearchType(h.Type), Total: h.Total, Results: []SearchResult{}})
		}
		g := &out.Groups[len(out.Groups)-1]
		g.Results = append(g.Results, results[i])
	}
	if only == "" || only == search.Repo {
		if err := s.addProviderRepos(ctx, session.UserID, *p.Q, limit, &out); err != nil {
			return nil, err
		}
	}
	return Search200JSONResponse(out), nil
}

// UseSearchResult remembers a result the person chose.
func (s *Server) UseSearchResult(ctx context.Context, req UseSearchResultRequestObject) (UseSearchResultResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return UseSearchResult401JSONResponse{unauthenticated}, nil
	}
	if err := s.search.Use(ctx, session.UserID, string(req.Body.Type), req.Body.Id); errors.Is(err, search.ErrNotFound) {
		return UseSearchResult404JSONResponse(Error{Error: "not_found", Message: "No such result."}), nil
	} else if err != nil {
		return nil, err
	}
	return UseSearchResult204Response{}, nil
}

// PinSearchResult pins a result to the top of the person's palette.
func (s *Server) PinSearchResult(ctx context.Context, req PinSearchResultRequestObject) (PinSearchResultResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return PinSearchResult401JSONResponse{unauthenticated}, nil
	}
	switch err := s.search.Pin(ctx, session.UserID, string(req.Body.Type), req.Body.Id); {
	case errors.Is(err, search.ErrNotFound):
		return PinSearchResult404JSONResponse(Error{Error: "not_found", Message: "No such result."}), nil
	case errors.Is(err, search.ErrTooManyPins):
		return PinSearchResult409JSONResponse(Error{Error: "too_many_pins", Message: "Unpin something first: you can pin 20 results."}), nil
	case err != nil:
		return nil, err
	}
	return PinSearchResult204Response{}, nil
}

// UnpinSearchResult takes a pin away.
func (s *Server) UnpinSearchResult(ctx context.Context, req UnpinSearchResultRequestObject) (UnpinSearchResultResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return UnpinSearchResult401JSONResponse{unauthenticated}, nil
	}
	if err := s.search.Unpin(ctx, session.UserID, string(req.Body.Type), req.Body.Id); err != nil {
		return nil, err
	}
	return UnpinSearchResult204Response{}, nil
}

// searchAccess works out what the caller may find: their groups, the people
// barriers keep from them, the data sources they may use or ask for, and
// how far each admin permission of theirs reaches.
func (s *Server) searchAccess(ctx context.Context, session identity.Session) (search.Access, error) {
	a := search.Access{UserID: session.UserID, Reach: map[string]search.Reach{}}
	mine, err := s.groups.Of(ctx, session.UserID)
	if err != nil {
		return a, err
	}
	for _, g := range mine {
		a.Groups = append(a.Groups, g.ID)
	}
	exempt := false
	if s.roles != nil {
		held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
		if err != nil {
			return a, err
		}
		exempt = slices.Contains(held.Names(), "barriers.exempt")
		reached := map[roles.Permission]search.Reach{}
		for typ, perm := range adminSearch {
			r, ok := reached[perm]
			if !ok {
				everywhere, centres, scopes := held.Reach(perm)
				r = search.Reach{All: everywhere, Centres: centres}
				if !everywhere && len(scopes) > 0 {
					if r.Groups, err = s.roles.GroupsIn(ctx, scopes); err != nil {
						return a, err
					}
				}
				reached[perm] = r
			}
			if slices.Contains(globalOnly, typ) && !r.All {
				continue
			}
			if r.All || len(r.Groups)+len(r.Centres) > 0 {
				a.Reach[typ] = r
			}
		}
	}
	if s.barriers != nil && !exempt {
		if a.Barred, err = s.barriers.Barred(ctx, session.UserID); err != nil {
			return a, err
		}
	}
	if s.dataCheck != nil {
		v, err := s.dataViewOf(ctx, session.UserID)
		if err != nil {
			return a, err
		}
		for _, src := range v.Sources {
			if _, granted := v.Grants[src.Slug]; src.Enabled && (granted || len(v.Options[src.Slug]) > 0 || src.Discoverable) {
				a.DataIDs = append(a.DataIDs, src.Slug)
			}
		}
	}
	if s.hosting != nil {
		if a.SharedSites, err = s.hosting.SharedIDs(ctx, session.UserID); err != nil {
			return a, err
		}
	}
	return a, nil
}

// viewableSites drops others' sites the person may not open after all: the
// query knows a site's audience, not its igloo's limits (spec §29).
func (s *Server) viewableSites(ctx context.Context, userID string, shared []string, hits []search.Hit) ([]search.Hit, error) {
	gone := map[string]int{}
	out := hits[:0]
	for _, h := range hits {
		if h.Type == search.Site && !h.Admin && slices.Contains(shared, h.ID) {
			may, err := s.hosting.MayViewID(ctx, h.ID, userID)
			if err != nil {
				return nil, err
			}
			if !may {
				gone[h.Type]++
				continue
			}
		}
		out = append(out, h)
	}
	for i := range out {
		out[i].Total -= gone[out[i].Type]
	}
	return out, nil
}

// searchResults are hits as the API gives them: where each leads, and an
// igloo's status or a site's address for the palette's actions.
func (s *Server) searchResults(ctx context.Context, session identity.Session, shared []string, hits []search.Hit) ([]SearchResult, error) {
	var igloos, jobs []string
	for _, h := range hits {
		switch h.Type {
		case search.Igloo:
			igloos = append(igloos, h.ID)
		case search.Job:
			jobs = append(jobs, h.ID)
		}
	}
	jobIgloo, err := s.search.JobIgloos(ctx, jobs)
	if err != nil {
		return nil, err
	}
	status, err := s.search.IglooStatuses(ctx, session.UserID, igloos)
	if err != nil {
		return nil, err
	}
	// Admin → Hosting lists sites only for the whole organisation's reach.
	allSites := false
	if s.roles != nil {
		held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
		if err != nil {
			return nil, err
		}
		allSites, _, _ = held.Reach("hosting.read_all")
	}
	out := make([]SearchResult, 0, len(hits))
	for _, h := range hits {
		r := SearchResult{Type: SearchType(h.Type), Id: h.ID, Title: h.Title, Subtitle: h.Subtitle, Pinned: h.Pinned}
		r.Link = optional(searchLink(h))
		if h.Type == search.Site && h.Admin && !allSites {
			r.Link = nil // their site's address is all a scoped admin can open
		}
		if h.Type == search.Site && !h.Admin && slices.Contains(shared, h.ID) {
			r.Link = nil // the page for a site is its owner's
		}
		switch h.Type {
		case search.Igloo:
			r.Status = optional(status[h.ID])
		case search.Job:
			if ig, ok := jobIgloo[h.ID]; ok {
				r.Link = new("/igloos/" + ig + "?tab=jobs&job=" + h.ID)
			}
		case search.Site:
			if s.hosting != nil {
				r.Address = optional(s.hosting.Address(h.Title))
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// searchLink is the page a result opens; "" where the palette acts on it
// instead (help, a person for someone who is not their admin).
func searchLink(h search.Hit) string {
	esc := url.PathEscape
	switch h.Type {
	case search.Igloo:
		return "/igloos/" + esc(h.ID)
	case search.Site:
		if h.Admin {
			return "/admin/hosting"
		}
		return "/sites/" + esc(h.ID)
	case search.SiteName:
		if h.Admin {
			return "/admin/hosting?view=names"
		}
		return ""
	case search.Project:
		return "/projects/" + esc(h.ID)
	case search.Repo:
		project, _, _ := strings.Cut(h.ID, " ")
		return "/projects/" + esc(project)
	case search.SettingCategory:
		return "/admin/settings/" + esc(h.ID)
	case search.Setting:
		if d, ok := registry.Lookup(h.ID); ok {
			return "/admin/settings/" + esc(d.Category) + "?q=" + url.QueryEscape(h.ID)
		}
		return ""
	}
	if !h.Admin {
		return ""
	}
	switch h.Type {
	case search.Person:
		return "/admin/users?q=" + url.QueryEscape(h.Title)
	case search.Alert:
		return "/admin/alerts/" + esc(h.ID)
	case search.Group:
		return "/admin/groups/" + esc(h.ID)
	case search.Policy:
		return "/admin/policies/" + esc(h.ID)
	case search.Role:
		return "/admin/roles/" + esc(h.ID)
	case search.Template:
		return "/admin/templates"
	case search.DataSource:
		return "/admin/data-sources/" + esc(h.ID)
	case search.ChangeRequest:
		return "/admin/changes/" + esc(h.ID)
	}
	return ""
}

// addProviderRepos adds the repositories in the caller's cached provider
// lists (spec §29.2). One linked to a project is left to the index, and the
// rest have no page: the palette opens New igloo with them.
func (s *Server) addProviderRepos(ctx context.Context, userID, typed string, limit int, out *SearchResults) error {
	_, words := search.Query(typed)
	if s.source == nil || words == "" {
		return nil
	}
	repos, err := s.source.Cached(ctx, userID)
	if err != nil {
		return err
	}
	at := slices.IndexFunc(out.Groups, func(g SearchGroup) bool { return string(g.Type) == search.Repo })
	linked := map[string]bool{}
	if at >= 0 {
		for _, r := range out.Groups[at].Results {
			linked[r.Title] = true
		}
	}
	for _, repo := range repos {
		name := strings.ToLower(repo.FullName)
		if linked[repo.FullName] || slices.ContainsFunc(strings.Fields(words), func(w string) bool { return !strings.Contains(name, w) }) {
			continue
		}
		if at < 0 {
			at = len(out.Groups)
			out.Groups = append(out.Groups, SearchGroup{Type: SearchType(search.Repo), Results: []SearchResult{}})
		}
		g := &out.Groups[at]
		g.Total++
		if len(g.Results) < min(max(limit, 1), 50) {
			host := "GitHub"
			if repo.Provider == source.AzureDevOps {
				host = "Azure DevOps"
			}
			g.Results = append(g.Results, SearchResult{Type: SearchType(search.Repo), Id: repo.Provider + " " + repo.FullName,
				Title: repo.FullName, Subtitle: host + " repository"})
		}
	}
	return nil
}
