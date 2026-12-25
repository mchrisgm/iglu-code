package api

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ListGroups lists the groups the caller's role reaches (spec §5.1).
func (s *Server) ListGroups(ctx context.Context, _ ListGroupsRequestObject) (ListGroupsResponseObject, error) {
	me, _ := currentSession(ctx)
	held, err := s.roles.Effective(ctx, me.UserID, me.Admin())
	if err != nil {
		return nil, err
	}
	all, err := s.groups.List(ctx)
	if err != nil {
		return nil, err
	}
	// What owning groups shows without a role. The guard lets only a
	// Microsoft session this far, which is where owning counts.
	_, visible, err := s.groups.OwnedBy(ctx, me.UserID)
	if err != nil {
		return nil, err
	}
	parents := map[string][]string{}
	for _, g := range all {
		parents[g.ID] = refIDs(g.Parents)
	}
	members, err := s.groups.MemberCounts(ctx)
	if err != nil {
		return nil, err
	}
	invited := map[string]int{}
	if s.pending != nil {
		if invited, err = s.pending.InviteeCounts(ctx); err != nil {
			return nil, err
		}
	}
	out := ListGroups200JSONResponse{Groups: []Group{}} // never null in JSON
	for _, g := range all {
		on := roles.Resource{CostCentre: g.CostCentre, GroupIDs: []string{g.ID}, Above: above(parents, g.ID)}
		if !visible[g.ID] && !held.Authorize("groups.read", on).Allowed {
			continue
		}
		row, err := group(g)
		if err != nil {
			return nil, err
		}
		if !g.Builtin {
			total, waiting := members[g.ID]+invited[g.ID], invited[g.ID]
			row.MemberCount, row.PendingCount = &total, &waiting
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
		Links: groupLinks(links), Onboarding: row.Onboarding,
	}
	if !g.Builtin {
		if out.CanManageMembers, err = s.managesMembers(ctx, g); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// managesMembers says whether the reader may add and remove the group's
// members, as admit would decide for AddGroupMembers.
func (s *Server) managesMembers(ctx context.Context, g groups.Group) (bool, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return false, err
	}
	on, err := s.roles.GroupResource(ctx, g.ID, g.CostCentre)
	if err != nil {
		return false, err
	}
	if held.Authorize("groups.members.manage", on).Allowed {
		return true, nil
	}
	return s.owns(ctx, session, "AddGroupMembers", g.ID)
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
	var out ListGroupMembers200JSONResponse
	out.Body.Members = make([]GroupMember, len(members))
	for i, m := range members {
		row := GroupMember{Direct: m.Direct, ExpiresAt: m.ExpiresAt, AddedBy: optional(m.AddedBy), Via: groupLinks(m.Via)}
		if row.User, err = namedRef(m.User); err != nil {
			return nil, err
		}
		if row.Inherited, err = namedRefs(m.Inherited); err != nil {
			return nil, err
		}
		out.Body.Members[i] = row
	}
	out.Body.Pending = []PendingMember{}
	if s.pending != nil {
		invited, err := s.pending.Invitees(ctx, request.Group.String())
		if err != nil {
			return nil, err
		}
		for _, p := range invited {
			row := PendingMember{Id: uuidOf(p.ID), Email: p.Email, DisplayName: p.DisplayName, ExpiresAt: p.ExpiresAt}
			if p.ActiveFrom != nil {
				row.ActiveFrom = &openapi_types.Date{Time: *p.ActiveFrom}
			}
			out.Body.Pending = append(out.Body.Pending, row)
		}
	}
	if f := request.Params.Format; f != nil && *f == ListGroupMembersParamsFormatCsv {
		return s.membersCSV(ctx, request.Group.String(), out.Body.Members, out.Body.Pending)
	}
	return out, nil
}

// membersCSV is the group's members as a file to save (spec §13.4).
func (s *Server) membersCSV(ctx context.Context, group string, members []GroupMember, invited []PendingMember) (ListGroupMembersResponseObject, error) {
	people, err := store.New(s.export.Pool).UserPrincipalNames(ctx)
	if err != nil {
		return nil, err
	}
	upn := make(map[string]string, len(people))
	for _, p := range people {
		upn[p.ID.String()] = p.Upn
	}
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	rows := [][]string{{"name", "upn", "membership", "expires_at"}}
	for _, m := range members {
		how, ends := "derived", ""
		if m.Direct {
			how, ends = "direct", at(m.ExpiresAt)
		}
		rows = append(rows, []string{m.User.Name, upn[m.User.Id.String()], how, ends})
	}
	for _, p := range invited {
		rows = append(rows, []string{p.DisplayName, p.Email, "invited", at(p.ExpiresAt)})
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	for _, row := range rows {
		for i := range row {
			row[i] = csvSafe(row[i])
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "group.members_export", TargetType: "group", TargetID: group, Outcome: audit.Success,
		Details: map[string]any{"rows": len(rows) - 1, "sha256": hashOf(buf.Bytes())}})
	name := `attachment; filename="group-members-` + time.Now().UTC().Format("2006-01-02") + `.csv"`
	return ListGroupMembers200TextcsvResponse{Body: &buf, ContentLength: int64(buf.Len()),
		Headers: ListGroupMembers200ResponseHeaders{ContentDisposition: &name}}, nil
}

var noGroup = Error{Error: "not_found", Message: "There is no group with that id."}

// notFound says whether err is the groups package saying the group does not exist.
func notFound(err error) bool {
	var p *groups.Problem
	return errors.As(err, &p) && p.Code == "not_found"
}

func group(g groups.Group) (Group, error) {
	o := g.Onboarding
	out := Group{Name: g.Name, Description: g.Description, Builtin: g.Builtin, CostCentre: g.CostCentre, Version: g.Version,
		Onboarding: GroupOnboarding{DefaultPersona: GroupOnboardingDefaultPersona(o.DefaultPersona), WelcomeMessage: o.WelcomeMessage,
			Tutorials: append([]string{}, o.Tutorials...), TourMandatory: o.TourMandatory}}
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

func onboardingIn(o GroupOnboarding) groups.Onboarding {
	return groups.Onboarding{DefaultPersona: string(o.DefaultPersona), WelcomeMessage: o.WelcomeMessage, Tutorials: o.Tutorials, TourMandatory: o.TourMandatory}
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

// groupRefusals are the answers to what the groups package refuses.
var groupRefusals = map[string]int{
	"not_found": http.StatusNotFound,
	"conflict":  http.StatusConflict, "builtin": http.StatusConflict, "name_taken": http.StatusConflict, "has_children": http.StatusConflict, "has_roles": http.StatusConflict, "in_barrier": http.StatusConflict, "is_side": http.StatusConflict, "in_rule": http.StatusConflict,
	"invalid": http.StatusUnprocessableEntity, "no_owner": http.StatusUnprocessableEntity, "unknown_owner": http.StatusUnprocessableEntity,
	"unknown_parent": http.StatusUnprocessableEntity, "builtin_parent": http.StatusUnprocessableEntity,
	"cycle": http.StatusUnprocessableEntity, "too_deep": http.StatusUnprocessableEntity,
	"unknown_member": http.StatusUnprocessableEntity, "not_direct": http.StatusConflict,
}

// groupRefusal turns a *groups.Problem into its answer. Any other error,
// and a problem this table does not know, is the caller's to return.
func groupRefusal(err error) (refused, bool) {
	var last *roles.Problem
	if errors.As(err, &last) && last.Code == "min_admins" { // the change takes the admin role from one of the last admins
		return refused{status: http.StatusConflict, body: Error{Error: last.Code, Message: last.Message}}, true
	}
	var p *groups.Problem
	if !errors.As(err, &p) {
		return refused{}, false
	}
	status, ok := groupRefusals[p.Code]
	code := p.Code
	switch code { // the names the roles API already uses for the same things
	case "conflict":
		code = "stale"
	case "builtin":
		code = "builtin_group"
	}
	return refused{status: status, body: Error{Error: code, Message: p.Message}}, ok
}

func denied(why string) refused {
	return refused{status: http.StatusForbidden, body: Error{Error: "forbidden", Message: why}}
}

// mayJoin refuses when the people about to count in these groups would get
// a role from them that the caller could not give (spec §4.1).
func (s *Server) mayJoin(ctx context.Context, into []string, who roles.Joining) (refused, bool, error) {
	session, held, err := s.actor(ctx)
	if err != nil {
		return refused{}, false, err
	}
	err = s.roles.MayJoin(ctx, session.UserID, held, into, who)
	if r, ok := refusal(err); ok {
		return r, true, nil
	}
	return refused{}, false, err
}

// mayNest says whether the caller manages every one of these groups. Putting
// a group under another gives its members what the other grants, and taking
// it out lifts what the other restricts, so both are the other group's
// manager's to decide. A group that does not exist is nowhere, as in admit.
func (s *Server) mayNest(ctx context.Context, held roles.Permissions, parents []string) (bool, error) {
	for _, id := range parents {
		var on roles.Resource
		g, err := s.groups.Get(ctx, id)
		switch {
		case err == nil:
			if on, err = s.roles.GroupResource(ctx, g.ID, g.CostCentre); err != nil {
				return false, err
			}
		case !notFound(err):
			return false, err
		}
		if !held.Authorize("groups.manage", on).Allowed {
			return false, nil
		}
	}
	return true, nil
}

const nestingDenied = "Denied: putting a group under another, or taking it out, needs groups.manage for that other group too."

// CreateGroup makes a group (spec §5.1).
func (s *Server) CreateGroup(ctx context.Context, request CreateGroupRequestObject) (CreateGroupResponseObject, error) {
	_, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	d := groups.Draft{
		Name: request.Body.Name, Description: deref(request.Body.Description), CostCentre: deref(request.Body.CostCentre),
		Owners: *ids(&request.Body.Owners), Parents: deref(ids(request.Body.Parents)),
	}
	if o := request.Body.Onboarding; o != nil {
		d.Onboarding = onboardingIn(*o)
	}
	// The guard let in anyone who manages groups somewhere; this is where.
	if decision := held.Authorize("groups.manage", roles.Resource{CostCentre: d.CostCentre}); !decision.Allowed {
		return denied(decision.Why), nil
	}
	if ok, err := s.mayNest(ctx, held, d.Parents); err != nil {
		return nil, err
	} else if !ok {
		return denied(nestingDenied), nil
	}
	created, err := s.groups.Create(ctx, d)
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "group.create", TargetType: "group", TargetID: created.ID, Outcome: audit.Success,
		Details: map[string]any{"name": created.Name, "cost_centre": created.CostCentre}})
	out, err := group(created)
	return CreateGroup201JSONResponse(out), err
}

// ChangeGroup changes a group; what the body leaves out stays (spec §5.1).
func (s *Server) ChangeGroup(ctx context.Context, request ChangeGroupRequestObject) (ChangeGroupResponseObject, error) {
	_, held, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	now, err := s.groups.Get(ctx, request.Group.String())
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	d := groups.Draft{Name: now.Name, Description: now.Description, CostCentre: now.CostCentre, Owners: refIDs(now.Owners), Parents: refIDs(now.Parents),
		Onboarding: now.Onboarding}
	body := request.Body
	if body.Onboarding != nil {
		d.Onboarding = onboardingIn(*body.Onboarding)
	}
	if body.Name != nil {
		d.Name = *body.Name
	}
	if body.Description != nil {
		d.Description = *body.Description
	}
	if body.CostCentre != nil {
		d.CostCentre = *body.CostCentre
	}
	if body.Owners != nil {
		d.Owners = *ids(body.Owners)
	}
	if body.Parents != nil {
		d.Parents = *ids(body.Parents)
	}
	// The guard checked the group as it is; this checks where it is going.
	// shortcut: the groups above are those it has now, not those it is
	// put under; nesting itself is checked by mayNest.
	on, err := s.roles.GroupResource(ctx, now.ID, d.CostCentre)
	if err != nil {
		return nil, err
	}
	if decision := held.Authorize("groups.manage", on); !decision.Allowed {
		return denied(decision.Why), nil
	}
	var moved []string // parents added or taken away
	for _, id := range slices.Concat(d.Parents, refIDs(now.Parents)) {
		if slices.Contains(d.Parents, id) != slices.Contains(refIDs(now.Parents), id) {
			moved = append(moved, id)
		}
	}
	if ok, err := s.mayNest(ctx, held, moved); err != nil {
		return nil, err
	} else if !ok {
		return denied(nestingDenied), nil
	}
	var added []string
	for _, id := range d.Parents {
		if !slices.Contains(refIDs(now.Parents), id) {
			added = append(added, id)
		}
	}
	if len(added) > 0 {
		if r, no, err := s.mayJoin(ctx, added, roles.Joining{Group: now.ID}); err != nil {
			return nil, err
		} else if no {
			return r, nil
		}
		// Nesting puts everyone here under the new parents (spec §5.9).
		members, err := s.groups.Members(ctx, now.ID)
		if err != nil {
			return nil, err
		}
		users := make([]string, len(members))
		for i, m := range members {
			users[i] = m.User.ID
		}
		if r, no, err := s.barrierJoin(ctx, now.ID, users, body.BarrierOverrideReason, added...); err != nil {
			return nil, err
		} else if no {
			return r, nil
		}
	}
	changed, err := s.groups.Change(ctx, now.ID, body.Version, d)
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "group.change", TargetType: "group", TargetID: changed.ID, Outcome: audit.Success,
		Details: map[string]any{"name": changed.Name, "cost_centre": changed.CostCentre, "version": changed.Version}})
	out, err := group(changed)
	return ChangeGroup200JSONResponse(out), err
}

// DeleteGroup deletes a group with its members, owners and links.
func (s *Server) DeleteGroup(ctx context.Context, request DeleteGroupRequestObject) (DeleteGroupResponseObject, error) {
	err := s.groups.Delete(ctx, request.Group.String())
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "group.delete", TargetType: "group", TargetID: request.Group.String(), Outcome: audit.Success})
	return DeleteGroup204Response{}, nil
}

// AddGroupMembers adds people to a group by hand, all or none (spec §5.1).
func (s *Server) AddGroupMembers(ctx context.Context, request AddGroupMembersRequestObject) (AddGroupMembersResponseObject, error) {
	session, _ := currentSession(ctx)
	if r, no, err := s.mayJoin(ctx, []string{request.Group.String()}, roles.Joining{Users: *ids(&request.Body.Users)}); err != nil {
		return nil, err
	} else if no {
		return r, nil
	}
	if r, no, err := s.barrierJoin(ctx, request.Group.String(), *ids(&request.Body.Users), request.Body.BarrierOverrideReason); err != nil {
		return nil, err
	} else if no {
		return r, nil
	}
	err := s.groups.AddMembers(ctx, request.Group.String(), session.UserID, *ids(&request.Body.Users), request.Body.ExpiresAt)
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "group.members.add", TargetType: "group", TargetID: request.Group.String(), Outcome: audit.Success,
		Details: map[string]any{"users": *ids(&request.Body.Users), "expires_at": request.Body.ExpiresAt}})
	return AddGroupMembers204Response{}, nil
}

// ImportGroupMembers previews, then adds, the people named in a pasted list
// or a CSV file (spec §5.1).
func (s *Server) ImportGroupMembers(ctx context.Context, request ImportGroupMembersRequestObject) (ImportGroupMembersResponseObject, error) {
	session, _ := currentSession(ctx)
	body := request.Body
	if deref(body.Apply) {
		// Who the list names is known only from a preview.
		preview, _, err := s.groups.Import(ctx, request.Group.String(), session.UserID, string(body.Format), body.Text, body.ExpiresAt, false)
		var joining roles.Joining
		for _, row := range preview {
			if row.Status == "ok" {
				joining.Users = append(joining.Users, row.User.ID)
			}
		}
		if err == nil && len(joining.Users) > 0 {
			if r, no, err := s.mayJoin(ctx, []string{request.Group.String()}, joining); err != nil {
				return nil, err
			} else if no {
				return r, nil
			}
			if r, no, err := s.barrierJoin(ctx, request.Group.String(), joining.Users, body.BarrierOverrideReason); err != nil {
				return nil, err
			} else if no {
				return r, nil
			}
		}
	}
	var rows []groups.ImportRow
	var added int
	err := s.together(ctx, func(ctx context.Context) (err error) {
		rows, added, err = s.groups.Import(ctx, request.Group.String(), session.UserID, string(body.Format), body.Text, body.ExpiresAt, deref(body.Apply))
		if err != nil || added == 0 {
			return err
		}
		var users []string
		for _, row := range rows {
			if row.Status == "ok" && row.User.ID != "" {
				users = append(users, row.User.ID)
			}
		}
		s.record(ctx, audit.Event{Action: "group.members.add", TargetType: "group", TargetID: request.Group.String(), Outcome: audit.Success,
			Details: map[string]any{"users": users, "expires_at": body.ExpiresAt, "import": string(body.Format)}})
		return nil
	})
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	out := ImportGroupMembers200JSONResponse{Added: added, Rows: make([]GroupImportRow, len(rows))}
	for i, row := range rows {
		out.Rows[i] = GroupImportRow{Input: row.Input, Status: GroupImportRowStatus(row.Status)}
		if row.User.ID != "" {
			user, err := namedRef(row.User)
			if err != nil {
				return nil, err
			}
			out.Rows[i].User = &user
		}
	}
	if out.Invited, err = s.invitePeople(ctx, request.Group.String(), body.ExpiresAt, deref(body.Apply), out.Rows); err != nil {
		return nil, err
	}
	return out, nil
}

// invitePeople turns the emails of an import that nobody has signed in with
// into pending members of the group (spec §4.2), each through the same checks
// as InvitePendingMember, and with apply says how many it invited.
func (s *Server) invitePeople(ctx context.Context, group string, expiresAt *time.Time, apply bool, rows []GroupImportRow) (int, error) {
	if s.pending == nil {
		return 0, nil
	}
	session, held, err := s.actor(ctx)
	if err != nil {
		return 0, err
	}
	// Someone who may not pre-provision into this group at all sees what
	// they saw before: nobody who has signed in matches.
	reach, err := s.preprovisionReach(ctx, session.UserID, held)
	if err != nil || (!reach.everywhere && !reach.groups[group]) {
		return 0, err
	}
	seen, invited := map[string]bool{}, 0
	for i := range rows {
		email, ok := pending.NormaliseEmail(rows[i].Input)
		if !ok || rows[i].Status != GroupImportRowStatusNotFound {
			continue
		}
		if seen[email] {
			rows[i].Status = GroupImportRowStatusDuplicate
			continue
		}
		seen[email] = true
		rows[i].Status = GroupImportRowStatusWillInvite
		d := pending.Draft{Email: email, Groups: []pending.Membership{{GroupID: group, ExpiresAt: expiresAt}}}
		if apply {
			_, err = s.inviteInto(ctx, session.UserID, held, d)
		} else {
			_, _, err = s.checkInto(ctx, session.UserID, held, d)
		}
		if problem, refused := pendingRefusal(err); refused {
			rows[i].Status, rows[i].Message = GroupImportRowStatusCannotInvite, &problem.body.Message
			continue
		}
		if err != nil {
			return invited, err
		}
		if apply {
			invited++
		}
	}
	return invited, nil
}

// RemoveGroupMember takes away a membership that was added by hand.
func (s *Server) RemoveGroupMember(ctx context.Context, request RemoveGroupMemberRequestObject) (RemoveGroupMemberResponseObject, error) {
	err := s.groups.RemoveMember(ctx, request.Group.String(), request.User.String())
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "group.members.remove", TargetType: "group", TargetID: request.Group.String(), Outcome: audit.Success,
		Details: map[string]any{"users": []string{request.User.String()}}})
	return RemoveGroupMember204Response{}, nil
}

// SetGroupOwners replaces a group's owners (spec §5.1).
func (s *Server) SetGroupOwners(ctx context.Context, request SetGroupOwnersRequestObject) (SetGroupOwnersResponseObject, error) {
	now, err := s.groups.Get(ctx, request.Group.String())
	if err == nil {
		now, err = s.groups.Change(ctx, now.ID, request.Body.Version, groups.Draft{
			Name: now.Name, Description: now.Description, CostCentre: now.CostCentre,
			Owners: *ids(&request.Body.Owners), Parents: refIDs(now.Parents), Onboarding: now.Onboarding,
		})
	}
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "group.owners.change", TargetType: "group", TargetID: now.ID, Outcome: audit.Success,
		Details: map[string]any{"owners": *ids(&request.Body.Owners), "version": now.Version}})
	out, err := group(now)
	return SetGroupOwners200JSONResponse(out), err
}

// AddGroupLink links a group to a sign-in provider's group (spec §5.1).
func (s *Server) AddGroupLink(ctx context.Context, request AddGroupLinkRequestObject) (AddGroupLinkResponseObject, error) {
	l := groups.Link{Provider: string(request.Body.Provider), Ref: request.Body.Ref, Name: request.Body.Name}
	ref := l.Ref
	if l.Provider == "microsoft" {
		ref = strings.ToLower(ref)
	}
	if l.Provider != "github" { // whose teams never give a role (D-078)
		if r, no, err := s.mayJoin(ctx, []string{request.Group.String()}, roles.Joining{Provider: l.Provider, ProviderGroup: ref}); err != nil {
			return nil, err
		} else if no {
			return r, nil
		}
	}
	// Whoever holds the linked group becomes a member (spec §5.9).
	users, err := s.groups.HoldersOf(ctx, l.Provider, ref)
	if err != nil {
		return nil, err
	}
	if r, no, err := s.barrierJoin(ctx, request.Group.String(), users, request.Body.BarrierOverrideReason); err != nil {
		return nil, err
	} else if no {
		return r, nil
	}
	err = s.groups.AddLink(ctx, request.Group.String(), l)
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "group.link.add", TargetType: "group", TargetID: request.Group.String(), Outcome: audit.Success,
		Details: map[string]any{"provider": l.Provider, "ref": l.Ref}})
	return AddGroupLink204Response{}, nil
}

// RemoveGroupLink removes a group's link to an external group.
func (s *Server) RemoveGroupLink(ctx context.Context, request RemoveGroupLinkRequestObject) (RemoveGroupLinkResponseObject, error) {
	err := s.groups.RemoveLink(ctx, request.Group.String(), string(request.Provider), request.Ref)
	if r, ok := groupRefusal(err); ok {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Event{Action: "group.link.remove", TargetType: "group", TargetID: request.Group.String(), Outcome: audit.Success,
		Details: map[string]any{"provider": string(request.Provider), "ref": request.Ref}})
	return RemoveGroupLink204Response{}, nil
}

// above is every group above id, from each group's parents.
func above(parents map[string][]string, id string) []string {
	var out []string
	for next := parents[id]; len(next) > 0; {
		p := next[0]
		next = next[1:]
		if !slices.Contains(out, p) {
			out = append(out, p)
			next = append(next, parents[p]...)
		}
	}
	return out
}

func refIDs(refs []groups.Ref) []string {
	out := make([]string, len(refs))
	for i, r := range refs {
		out[i] = r.ID
	}
	return out
}

func (r refused) VisitCreateGroupResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitChangeGroupResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitDeleteGroupResponse(w http.ResponseWriter) error        { return r.write(w) }
func (r refused) VisitAddGroupMembersResponse(w http.ResponseWriter) error    { return r.write(w) }
func (r refused) VisitImportGroupMembersResponse(w http.ResponseWriter) error { return r.write(w) }
func (r refused) VisitRemoveGroupMemberResponse(w http.ResponseWriter) error  { return r.write(w) }
func (r refused) VisitSetGroupOwnersResponse(w http.ResponseWriter) error     { return r.write(w) }
func (r refused) VisitAddGroupLinkResponse(w http.ResponseWriter) error       { return r.write(w) }
func (r refused) VisitRemoveGroupLinkResponse(w http.ResponseWriter) error    { return r.write(w) }
