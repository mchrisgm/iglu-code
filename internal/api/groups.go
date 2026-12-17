package api

import (
	"context"
	"errors"

	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListGroups lists the groups the caller's role reaches (spec §5.1).
func (s *Server) ListGroups(ctx context.Context, _ ListGroupsRequestObject) (ListGroupsResponseObject, error) {
	me, _ := currentSession(ctx)
	held, err := s.roles.Effective(ctx, me.UserID, me.AuthProvider == identity.Microsoft)
	if err != nil {
		return nil, err
	}
	all, err := s.groups.List(ctx)
	if err != nil {
		return nil, err
	}
	out := ListGroups200JSONResponse{Groups: []Group{}} // never null in JSON
	for _, g := range all {
		if !held.Authorize("groups.read", roles.Resource{CostCentre: g.CostCentre, GroupIDs: []string{g.ID}}).Allowed {
			continue
		}
		row, err := group(g)
		if err != nil {
			return nil, err
		}
		out.Groups = append(out.Groups, row)
	}
	return out, nil
}

// GetGroup returns one group with its links.
func (s *Server) GetGroup(ctx context.Context, request GetGroupRequestObject) (GetGroupResponseObject, error) {
	g, err := s.groups.Get(ctx, request.Group.String())
	if notFound(err) {
		return GetGroup404JSONResponse(noGroup), nil
	}
	if err != nil {
		return nil, err
	}
	links, err := s.groups.Links(ctx, g.ID)
	if err != nil {
		return nil, err
	}
	row, err := group(g)
	if err != nil {
		return nil, err
	}
	out := GetGroup200JSONResponse{
		Id: row.Id, Name: row.Name, Description: row.Description, Builtin: row.Builtin, CostCentre: row.CostCentre,
		Version: row.Version, Owners: row.Owners, Parents: row.Parents, Children: row.Children,
		Links: groupLinks(links),
	}
	return out, nil
}

// ListGroupMembers lists the people in a group and how each one belongs.
func (s *Server) ListGroupMembers(ctx context.Context, request ListGroupMembersRequestObject) (ListGroupMembersResponseObject, error) {
	// shortcut: the whole list in one answer, fine up to a few thousand
	// people; add search and paging when the Groups screen needs them.
	members, err := s.groups.Members(ctx, request.Group.String())
	if notFound(err) {
		return ListGroupMembers404JSONResponse(noGroup), nil
	}
	if err != nil {
		return nil, err
	}
	out := ListGroupMembers200JSONResponse{Members: make([]GroupMember, len(members))}
	for i, m := range members {
		row := GroupMember{Direct: m.Direct, ExpiresAt: m.ExpiresAt, AddedBy: optional(m.AddedBy), Via: groupLinks(m.Via)}
		if row.User, err = namedRef(m.User); err != nil {
			return nil, err
		}
		if row.Inherited, err = namedRefs(m.Inherited); err != nil {
			return nil, err
		}
		out.Members[i] = row
	}
	return out, nil
}

var noGroup = Error{Error: "not_found", Message: "There is no group with that id."}

// notFound says whether err is the groups package saying the group does not exist.
func notFound(err error) bool {
	var p *groups.Problem
	return errors.As(err, &p) && p.Code == "not_found"
}

func group(g groups.Group) (Group, error) {
	out := Group{Name: g.Name, Description: g.Description, Builtin: g.Builtin, CostCentre: g.CostCentre, Version: g.Version}
	err := out.Id.UnmarshalText([]byte(g.ID))
	if err == nil {
		out.Owners, err = namedRefs(g.Owners)
	}
	if err == nil {
		out.Parents, err = namedRefs(g.Parents)
	}
	if err == nil {
		out.Children, err = namedRefs(g.Children)
	}
	return out, err
}

func namedRef(r groups.Ref) (NamedRef, error) {
	out := NamedRef{Name: r.Name}
	return out, out.Id.UnmarshalText([]byte(r.ID))
}

func namedRefs(refs []groups.Ref) ([]NamedRef, error) {
	out := make([]NamedRef, len(refs)) // never null in JSON
	for i, r := range refs {
		var err error
		if out[i], err = namedRef(r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func groupLinks(links []groups.Link) []GroupLink {
	out := make([]GroupLink, len(links)) // never null in JSON
	for i, l := range links {
		out[i] = GroupLink{Provider: ProviderID(l.Provider), Ref: l.Ref, Name: l.Name}
	}
	return out
}
