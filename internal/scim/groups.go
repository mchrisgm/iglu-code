package scim

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

func (s *Service) groupBody(g store.ScimGroup, members []any) map[string]any {
	body := map[string]any{"schemas": []string{groupSchema}, "id": g.ID.String(), "displayName": g.DisplayName, "meta": s.meta("Group", "Groups", g.ID, g.CreatedAt, g.ChangedAt)}
	if g.ExternalID != "" {
		body["externalId"] = g.ExternalID
	}
	if members != nil {
		body["members"] = members
	}
	return body
}

// members returns who is in each of these groups, as SCIM writes them, unless
// the provider asked to leave them out.
func (s *Service) members(ctx context.Context, r *request, groups ...pgtype.UUID) (map[pgtype.UUID][]any, error) {
	for _, name := range strings.Split(r.URL.Query().Get("excludedAttributes"), ",") {
		if attribute(name) == "members" {
			return nil, nil
		}
	}
	rows, err := store.New(s.pool).SCIMMembers(ctx, groups)
	if err != nil {
		return nil, err
	}
	of := make(map[pgtype.UUID][]any, len(groups))
	for _, g := range groups {
		of[g] = []any{}
	}
	for _, m := range rows {
		of[m.GroupID] = append(of[m.GroupID], map[string]any{"value": m.PersonID.String(), "display": m.Name, "type": "User", "$ref": s.address("Users", m.PersonID)})
	}
	return of, nil
}

func (s *Service) groupReply(ctx context.Context, r *request, status int, g store.ScimGroup) (reply, error) {
	members, err := s.members(ctx, r, g.ID)
	return reply{status: status, body: s.groupBody(g, members[g.ID])}, err
}

func (s *Service) listGroups(ctx context.Context, r *request) (reply, error) {
	name, value, err := filter(r.URL.Query(), "displayname", "externalid")
	if err != nil {
		return reply{}, err
	}
	skip, count, err := page(r.URL.Query())
	if err != nil {
		return reply{}, err
	}
	if name != "" && value == "" {
		return listed(0, skip, []any{}), nil
	}
	var by store.CountSCIMGroupsParams
	switch name {
	case "displayname":
		by.DisplayName = value
	case "externalid":
		by.ExternalID = value
	}
	q := store.New(s.pool)
	total, err := q.CountSCIMGroups(ctx, by)
	if err != nil {
		return reply{}, err
	}
	groups, err := q.SCIMGroups(ctx, store.SCIMGroupsParams{DisplayName: by.DisplayName, ExternalID: by.ExternalID, Skip: skip, Count: count})
	if err != nil {
		return reply{}, err
	}
	keys := make([]pgtype.UUID, len(groups))
	for i, g := range groups {
		keys[i] = g.ID
	}
	members, err := s.members(ctx, r, keys...)
	if err != nil {
		return reply{}, err
	}
	records := make([]any, len(groups))
	for i, g := range groups {
		records[i] = s.groupBody(g, members[g.ID])
	}
	return listed(total, skip, records), nil
}

func (s *Service) getGroup(ctx context.Context, r *request) (reply, error) {
	g, err := store.New(s.pool).SCIMGroup(ctx, r.id())
	if errors.Is(err, pgx.ErrNoRows) {
		return reply{}, errNoRecord
	}
	if err != nil {
		return reply{}, err
	}
	return s.groupReply(ctx, r, http.StatusOK, g)
}

// groupEdit is a group while a request changes it.
type groupEdit struct {
	*change
	store.ScimGroup
	in, out []pgtype.UUID // who came and who went
}

// set takes one attribute of the group. A list of members replaces the one
// there was, unless add says that it comes on top.
func (e *groupEdit) set(ctx context.Context, name string, v any, add bool) error {
	switch name {
	case "displayname":
		s, err := text("displayName", v)
		if err == nil && s == "" {
			err = invalid("A group needs a displayName.")
		}
		if err == nil {
			e.DisplayName = s
		}
		return err
	case "externalid":
		s, err := text("externalId", v)
		if err == nil {
			e.ExternalID = s
		}
		return err
	case "members":
		people, err := ids(list(v))
		if err != nil {
			return err
		}
		if !add {
			gone, err := e.KeepSCIMMembers(ctx, store.KeepSCIMMembersParams{GroupID: e.ID, People: people})
			if err != nil {
				return err
			}
			e.out = append(e.out, gone...)
		}
		return e.join(ctx, people)
	}
	return nil
}

func (e *groupEdit) join(ctx context.Context, people []pgtype.UUID) error {
	if len(people) == 0 {
		return nil
	}
	found, err := e.SCIMPeopleAmong(ctx, people)
	if err != nil {
		return err
	}
	known := make(map[pgtype.UUID]bool, len(found))
	for _, id := range found {
		known[id] = true
	}
	if unknown := slices.DeleteFunc(slices.Clone(people), func(id pgtype.UUID) bool { return known[id] }); len(unknown) > 0 {
		if nested, err := e.SCIMGroupAmong(ctx, unknown); err != nil {
			return err
		} else if nested {
			return errNested
		}
		return errNoMember
	}
	came, err := e.AddSCIMMembers(ctx, store.AddSCIMMembersParams{GroupID: e.ID, People: people})
	e.in = append(e.in, came...)
	return err
}

// leave takes people out of the group. Somebody who is not in it stays out.
func (e *groupEdit) leave(ctx context.Context, values []any) error {
	people, err := ids(values)
	if err != nil {
		return err
	}
	gone, err := e.RemoveSCIMMembers(ctx, store.RemoveSCIMMembersParams{GroupID: e.ID, People: people})
	e.out = append(e.out, gone...)
	return err
}

func (e *groupEdit) step(ctx context.Context, o operation) error {
	path := attribute(o.path)
	if m := selected.FindStringSubmatch(path); m != nil && m[1] == "members" && m[2] == "value" {
		if o.op != "remove" {
			return &Refusal{Status: http.StatusBadRequest, Type: "invalidPath", Detail: "One member can only be removed that way. Add people with the path members."}
		}
		return e.leave(ctx, []any{literal(m[3])})
	}
	switch object, isObject := o.value.(map[string]any); {
	case o.op == "remove" && path == "members" && o.value != nil:
		return e.leave(ctx, list(o.value))
	case o.op == "remove":
		return e.set(ctx, path, nil, false)
	case path != "":
		return e.set(ctx, path, o.value, o.op == "add")
	case isObject:
		return each(object, func(name string, v any) error { return e.set(ctx, name, v, o.op == "add") })
	}
	return invalid("An operation without a path needs an object as its value.")
}

func (s *Service) addGroup(ctx context.Context, r *request) (reply, error) {
	name, err := text("displayName", member(r.body, "displayName"))
	if err == nil && name == "" {
		err = invalid("A group needs a displayName.")
	}
	if err != nil {
		return reply{}, err
	}
	var g store.ScimGroup
	err = s.write(ctx, r.token, func(c *change) error {
		made, err := c.AddSCIMGroup(ctx, store.AddSCIMGroupParams{DisplayName: name, Now: c.now})
		if err != nil {
			return err
		}
		e := &groupEdit{change: c, ScimGroup: made}
		if err := each(r.body, func(name string, v any) error { return e.set(ctx, name, v, true) }); err != nil {
			return err
		}
		g, err = s.saveGroup(ctx, e, made, "scim.group.create")
		return err
	})
	if err != nil {
		return reply{}, err
	}
	out, err := s.groupReply(ctx, r, http.StatusCreated, g)
	out.at = s.address("Groups", g.ID)
	return out, err
}

func (s *Service) putGroup(ctx context.Context, r *request) (reply, error) {
	return s.changeGroup(ctx, r, func(e *groupEdit) error {
		if member(r.body, "displayName") == nil {
			return invalid("A group needs a displayName.")
		}
		if member(r.body, "members") == nil { // no members is what leaving them out means
			if err := e.set(ctx, "members", nil, false); err != nil {
				return err
			}
		}
		return each(r.body, func(name string, v any) error { return e.set(ctx, name, v, false) })
	})
}

func (s *Service) patchGroup(ctx context.Context, r *request) (reply, error) {
	steps, err := operations(r.body)
	if err != nil {
		return reply{}, err
	}
	return s.changeGroup(ctx, r, func(e *groupEdit) error {
		for _, o := range steps {
			if err := e.step(ctx, o); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) changeGroup(ctx context.Context, r *request, edit func(*groupEdit) error) (reply, error) {
	var g store.ScimGroup
	err := s.write(ctx, r.token, func(c *change) error {
		before, err := c.SCIMGroup(ctx, r.id())
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRecord
		}
		if err != nil {
			return err
		}
		e := &groupEdit{change: c, ScimGroup: before}
		if err := edit(e); err != nil {
			return err
		}
		if g = e.ScimGroup; g == before && len(e.in) == 0 && len(e.out) == 0 {
			return nil // it says what Iglu knows already
		}
		g, err = s.saveGroup(ctx, e, before, "scim.group.change")
		return err
	})
	if err != nil {
		return reply{}, err
	}
	return s.groupReply(ctx, r, http.StatusOK, g)
}

// saveGroup stores what a request made of a group, and brings the accounts of
// everybody it touches in line.
func (s *Service) saveGroup(ctx context.Context, e *groupEdit, before store.ScimGroup, action string) (store.ScimGroup, error) {
	g, err := e.SetSCIMGroup(ctx, store.SetSCIMGroupParams{ID: e.ID, ExternalID: e.ExternalID, DisplayName: e.DisplayName, Now: e.now})
	if err != nil {
		return g, err
	}
	const named = 100 // a page of the audit log stays readable; the counts are always whole
	people := func(who []pgtype.UUID) []string {
		out := []string{}
		for _, id := range who[:min(len(who), named)] {
			out = append(out, id.String())
		}
		return out
	}
	details := map[string]any{"name": g.DisplayName, "added": len(e.in), "added_people": people(e.in), "removed": len(e.out), "removed_people": people(e.out)}
	touched := slices.Concat(e.in, e.out)
	if g.DisplayName != before.DisplayName {
		details["name_before"] = before.DisplayName
		members, err := e.SCIMMembers(ctx, []pgtype.UUID{g.ID})
		if err != nil {
			return g, err
		}
		for _, m := range members {
			touched = append(touched, m.PersonID)
		}
	}
	e.did(action, "scim_group", g.ID, details)
	return g, s.settle(ctx, e.change, touched)
}

func (s *Service) deleteGroup(ctx context.Context, r *request) (reply, error) {
	err := s.write(ctx, r.token, func(c *change) error {
		g, err := c.SCIMGroup(ctx, r.id())
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRecord
		}
		if err != nil {
			return err
		}
		gone, err := c.KeepSCIMMembers(ctx, store.KeepSCIMMembersParams{GroupID: g.ID, People: []pgtype.UUID{}})
		if err != nil {
			return err
		}
		if err := c.DeleteSCIMGroup(ctx, g.ID); err != nil {
			return err
		}
		c.did("scim.group.delete", "scim_group", g.ID, map[string]any{"name": g.DisplayName, "removed": len(gone)})
		return s.settle(ctx, c, gone)
	})
	return reply{status: http.StatusNoContent}, err
}
