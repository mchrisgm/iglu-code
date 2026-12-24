package scim

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// setPerson takes one attribute of a person. A nil value takes it away. What
// Iglu does not keep, a password among it, is dropped without a word (§36.1).
func setPerson(p *store.ScimPerson, name string, v any) error {
	texts := map[string]*string{
		"externalid": &p.ExternalID, "displayname": &p.DisplayName, "name.givenname": &p.GivenName, "name.familyname": &p.FamilyName,
		"title": &p.JobTitle, "usertype": &p.UserType, "department": &p.Department, "costcenter": &p.CostCentre,
	}
	if field, ok := texts[name]; ok {
		s, err := text(name, v)
		if err == nil {
			*field = s
		}
		return err
	}
	switch name {
	case "username":
		s, err := text("userName", v)
		if err == nil && s == "" {
			err = invalid("A person needs a userName.")
		}
		if err == nil {
			p.UserName = s
		}
		return err
	case "active":
		on, err := truth("active", v)
		if err == nil {
			p.Active = on
		}
		return err
	case "name", strings.ToLower(enterpriseSchema):
		object, _ := v.(map[string]any)
		if v == nil && name == "name" {
			object = map[string]any{"givenName": nil, "familyName": nil}
		} else if v == nil {
			object = map[string]any{"department": nil, "costCenter": nil, "manager": nil}
		}
		return each(object, func(sub string, v any) error {
			if name == "name" {
				sub = "name." + sub
			}
			return setPerson(p, sub, v)
		})
	case "manager", "manager.value":
		if values := list(v); len(values) > 0 {
			v = values[0]
		}
		if id := member(v, "value"); id != nil {
			v = id
		} else if _, object := v.(map[string]any); object {
			v = nil
		}
		s, err := text("manager", v)
		if err == nil {
			p.Manager = s
		}
		return err
	case "emails":
		s, err := text("emails", workEmail(list(v)))
		if err == nil {
			p.Email = s
		}
		return err
	}
	if m := selected.FindStringSubmatch(name); m != nil && m[1] == "emails" && (m[4] == "value" || m[4] == "") &&
		(m[2] == "type" && literal(m[3]) == "work" || m[2] == "primary" && literal(m[3]) == "true") {
		if m[4] == "" {
			v = workEmail(list(v))
		}
		return setPerson(p, "emails", v)
	}
	return nil
}

// workEmail picks the address to keep: the one for work, or else the main one,
// or else the first.
func workEmail(values []any) any {
	best, rank := any(nil), -1
	for _, v := range values {
		r := 0
		if primary, _ := member(v, "primary").(bool); primary {
			r = 1
		}
		if strings.EqualFold(kindOf(v), "work") {
			r = 2
		}
		if address := member(v, "value"); address != nil {
			v = address
		}
		if _, isText := v.(string); isText && r > rank {
			best, rank = v, r
		}
	}
	return best
}

// personBody is a person as SCIM writes one.
func (s *Service) personBody(p store.ScimPerson, groups []store.SCIMMembershipsRow) map[string]any {
	in := []any{}
	for _, g := range groups {
		if g.PersonID == p.ID {
			in = append(in, map[string]any{"value": g.GroupID.String(), "display": g.DisplayName, "type": "direct", "$ref": s.address("Groups", g.GroupID)})
		}
	}
	body := map[string]any{
		"schemas": []string{userSchema, enterpriseSchema}, "id": p.ID.String(), "userName": p.UserName, "active": p.Active, "groups": in,
		"meta": s.meta("User", "Users", p.ID, p.CreatedAt, p.ChangedAt),
	}
	put := func(object map[string]any, key, value string) {
		if value != "" {
			object[key] = value
		}
	}
	name, firm := map[string]any{}, map[string]any{}
	put(body, "externalId", p.ExternalID)
	put(body, "displayName", p.DisplayName)
	put(body, "title", p.JobTitle)
	put(body, "userType", p.UserType)
	put(name, "givenName", p.GivenName)
	put(name, "familyName", p.FamilyName)
	put(firm, "department", p.Department)
	put(firm, "costCenter", p.CostCentre)
	if p.Manager != "" {
		firm["manager"] = map[string]any{"value": p.Manager}
	}
	if len(name) > 0 {
		body["name"] = name
	}
	if len(firm) > 0 {
		body[enterpriseSchema] = firm
	}
	if p.Email != "" {
		body["emails"] = []any{map[string]any{"value": p.Email, "type": "work", "primary": true}}
	}
	return body
}

func (s *Service) address(kind string, id pgtype.UUID) string {
	return s.Base + Prefix + "/" + kind + "/" + id.String()
}

func (s *Service) meta(kind, path string, id pgtype.UUID, made, changed pgtype.Timestamptz) map[string]any {
	return map[string]any{"resourceType": kind, "created": made.Time.UTC(), "lastModified": changed.Time.UTC(), "location": s.address(path, id)}
}

func (s *Service) personReply(ctx context.Context, status int, p store.ScimPerson) (reply, error) {
	groups, err := store.New(s.pool).SCIMMemberships(ctx, []pgtype.UUID{p.ID})
	if err != nil {
		return reply{}, err
	}
	return reply{status: status, body: s.personBody(p, groups)}, nil
}

func (s *Service) listPeople(ctx context.Context, r *request) (reply, error) {
	name, value, err := filter(r.URL.Query(), "username", "externalid", "emails.value", "emails")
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
	var by store.CountSCIMPeopleParams
	switch name {
	case "username":
		by.UserName = value
	case "externalid":
		by.ExternalID = value
	case "emails.value", "emails":
		by.Email = value
	}
	q := store.New(s.pool)
	total, err := q.CountSCIMPeople(ctx, by)
	if err != nil {
		return reply{}, err
	}
	people, err := q.SCIMPeople(ctx, store.SCIMPeopleParams{UserName: by.UserName, ExternalID: by.ExternalID, Email: by.Email, Skip: skip, Count: count})
	if err != nil {
		return reply{}, err
	}
	keys := make([]pgtype.UUID, len(people))
	for i, p := range people {
		keys[i] = p.ID
	}
	groups, err := q.SCIMMemberships(ctx, keys)
	if err != nil {
		return reply{}, err
	}
	of := map[pgtype.UUID][]store.SCIMMembershipsRow{}
	for _, g := range groups {
		of[g.PersonID] = append(of[g.PersonID], g)
	}
	records := make([]any, len(people))
	for i, p := range people {
		records[i] = s.personBody(p, of[p.ID])
	}
	return listed(total, skip, records), nil
}

func (s *Service) getPerson(ctx context.Context, r *request) (reply, error) {
	p, err := store.New(s.pool).SCIMPerson(ctx, r.id())
	if errors.Is(err, pgx.ErrNoRows) {
		return reply{}, errNoRecord
	}
	if err != nil {
		return reply{}, err
	}
	return s.personReply(ctx, http.StatusOK, p)
}

func (s *Service) addPerson(ctx context.Context, r *request) (reply, error) {
	p := store.ScimPerson{Active: true}
	if err := person(&p, r.body); err != nil {
		return reply{}, err
	}
	err := s.write(ctx, r.token, func(c *change) (err error) {
		// Somebody the provider deleted and sends again gets their record back.
		p.ID, err = c.DeletedSCIMPerson(ctx, p.ExternalID)
		again := err == nil
		if errors.Is(err, pgx.ErrNoRows) {
			p.ID, err = c.AddSCIMPerson(ctx, store.AddSCIMPersonParams{UserName: p.UserName, Now: c.now})
		}
		if err != nil {
			return err
		}
		if p, err = c.SetSCIMPerson(ctx, stored(p, c.now)); err != nil {
			return err
		}
		c.did("scim.person.create", "scim_person", p.ID, map[string]any{"active": p.Active, "restored": again})
		return s.settle(ctx, c, []pgtype.UUID{p.ID})
	})
	if err != nil {
		return reply{}, err
	}
	out, err := s.personReply(ctx, http.StatusCreated, p)
	out.at = s.address("Users", p.ID)
	return out, err
}

// person takes a whole record.
func person(p *store.ScimPerson, body map[string]any) error {
	if err := each(body, func(name string, v any) error { return setPerson(p, name, v) }); err != nil {
		return err
	}
	if p.UserName == "" {
		return invalid("A person needs a userName.")
	}
	return nil
}

func (s *Service) putPerson(ctx context.Context, r *request) (reply, error) {
	return s.changePerson(ctx, r, func(p *store.ScimPerson) error {
		// What a provider leaves out is cleared, but for what decides whose
		// record this is and whether they left: leaving those out says nothing.
		next := store.ScimPerson{ID: p.ID, Subject: p.Subject, ExternalID: p.ExternalID, Active: p.Active, CreatedAt: p.CreatedAt, ChangedAt: p.ChangedAt}
		if err := person(&next, r.body); err != nil {
			return err
		}
		*p = next
		return nil
	})
}

func (s *Service) patchPerson(ctx context.Context, r *request) (reply, error) {
	steps, err := operations(r.body)
	if err != nil {
		return reply{}, err
	}
	return s.changePerson(ctx, r, func(p *store.ScimPerson) error {
		for _, o := range steps {
			var err error
			switch object, isObject := o.value.(map[string]any); {
			case o.op == "remove":
				err = setPerson(p, attribute(o.path), nil)
			case o.path != "":
				err = setPerson(p, attribute(o.path), o.value)
			case isObject:
				err = each(object, func(name string, v any) error { return setPerson(p, name, v) })
			default:
				err = invalid("An operation without a path needs an object as its value.")
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// changePerson changes a record as edit says. A push that says what Iglu knows
// already changes nothing.
func (s *Service) changePerson(ctx context.Context, r *request, edit func(*store.ScimPerson) error) (reply, error) {
	var p store.ScimPerson
	err := s.write(ctx, r.token, func(c *change) error {
		before, err := c.SCIMPerson(ctx, r.id())
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRecord
		}
		if err != nil {
			return err
		}
		p = before
		if err := edit(&p); err != nil || p == before {
			return err
		}
		if p, err = c.SetSCIMPerson(ctx, stored(p, c.now)); err != nil {
			return err
		}
		details := map[string]any{"fields": changed(before, p)}
		if p.Active != before.Active {
			details["active"] = p.Active
		}
		c.did("scim.person.change", "scim_person", p.ID, details)
		return s.settle(ctx, c, []pgtype.UUID{p.ID})
	})
	if err != nil {
		return reply{}, err
	}
	return s.personReply(ctx, http.StatusOK, p)
}

func (s *Service) deletePerson(ctx context.Context, r *request) (reply, error) {
	err := s.write(ctx, r.token, func(c *change) error {
		p, err := c.SCIMPerson(ctx, r.id())
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRecord
		}
		if err != nil {
			return err
		}
		if err := c.DeleteSCIMPerson(ctx, store.DeleteSCIMPersonParams{ID: p.ID, Now: c.now}); err != nil {
			return err
		}
		c.did("scim.person.delete", "scim_person", p.ID, map[string]any{})
		return s.settle(ctx, c, []pgtype.UUID{p.ID})
	})
	return reply{status: http.StatusNoContent}, err
}

func stored(p store.ScimPerson, now pgtype.Timestamptz) store.SetSCIMPersonParams {
	return store.SetSCIMPersonParams{ID: p.ID, ExternalID: p.ExternalID, UserName: p.UserName, DisplayName: p.DisplayName, GivenName: p.GivenName, FamilyName: p.FamilyName,
		Email: p.Email, JobTitle: p.JobTitle, UserType: p.UserType, Department: p.Department, CostCentre: p.CostCentre, Manager: p.Manager, Active: p.Active, Now: now}
}

// changed names the fields two versions of a record differ in, for the audit
// log, which holds no personal data.
func changed(a, b store.ScimPerson) []string {
	out := []string{}
	for _, f := range []struct {
		name string
		same bool
	}{
		{"userName", a.UserName == b.UserName}, {"externalId", a.ExternalID == b.ExternalID}, {"displayName", a.DisplayName == b.DisplayName},
		{"name", a.GivenName == b.GivenName && a.FamilyName == b.FamilyName}, {"email", a.Email == b.Email}, {"title", a.JobTitle == b.JobTitle},
		{"userType", a.UserType == b.UserType}, {"department", a.Department == b.Department}, {"costCenter", a.CostCentre == b.CostCentre},
		{"manager", a.Manager == b.Manager}, {"active", a.Active == b.Active},
	} {
		if !f.same {
			out = append(out, f.name)
		}
	}
	return out
}
