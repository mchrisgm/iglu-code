package configio

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// refs are the slugs and names a bundle uses for objects that refer to each
// other: policies and groups by slug, people by UPN.
type refs struct {
	policies, groups, roles map[string]string // id → slug
	people                  map[string]string // user id → UPN
	centres                 map[string]string // group id → cost centre
	within                  Within            // nil: the whole organisation
	owner                   string            // a personal export's person
}

func (e *Exporter) refs(ctx context.Context) (refs, error) {
	r := refs{policies: map[string]string{}, groups: map[string]string{}, roles: map[string]string{}, people: map[string]string{},
		centres: map[string]string{}}
	ps, err := e.Policies.List(ctx)
	if err != nil {
		return r, err
	}
	names := make([]string, len(ps))
	for i, p := range ps {
		names[i] = p.Name
	}
	for i, s := range e.slugs("policies", names) {
		r.policies[ps[i].ID] = s
	}
	gs, err := e.Groups.List(ctx)
	if err != nil {
		return r, err
	}
	names = make([]string, len(gs))
	for i, g := range gs {
		names[i] = g.Name
	}
	for i, s := range e.slugs("groups", names) {
		r.groups[gs[i].ID] = s
		r.centres[gs[i].ID] = gs[i].CostCentre
	}
	rs, err := e.Roles.Roles(ctx)
	if err != nil {
		return r, err
	}
	names = make([]string, len(rs))
	for i, l := range rs {
		names[i] = l.Role.Name
	}
	for i, s := range e.slugs("roles", names) {
		r.roles[rs[i].ID] = s
	}
	people, err := store.New(e.Pool).UserPrincipalNames(ctx)
	if err != nil {
		return r, fmt.Errorf("configio: people: %w", err)
	}
	for _, p := range people {
		r.people[p.ID.String()] = p.Upn
	}
	return r, nil
}

// groupFile is one group, referring to people by UPN and to groups and
// policies by slug.
type groupFile struct {
	Slug          string        `json:"slug" yaml:"slug"`
	Name          string        `json:"name" yaml:"name"`
	Description   string        `json:"description,omitempty" yaml:"description,omitempty"`
	CostCentre    string        `json:"cost_centre,omitempty" yaml:"cost_centre,omitempty"`
	Builtin       bool          `json:"builtin,omitempty" yaml:"builtin,omitempty"`
	Owners        []string      `json:"owners" yaml:"owners"`
	Parents       []string      `json:"parents" yaml:"parents"`
	ExternalLinks []groupLink   `json:"external_links" yaml:"external_links"`
	Policies      []string      `json:"policies" yaml:"policies"`
	Members       []groupMember `json:"members,omitempty" yaml:"members,omitempty"`
	// Entitlements is what members get, in a single group's export only.
	Entitlements map[string]any `json:"entitlements,omitempty" yaml:"entitlements,omitempty"`
	// Onboarding is how the group shapes its members' first day (spec §4.2).
	Onboarding *groupOnboarding `json:"onboarding,omitempty" yaml:"onboarding,omitempty"`
	Quotas     *groupQuotas     `json:"quotas" yaml:"quotas"`
	Budget     *groupBudget     `json:"budget" yaml:"budget"`
}

// groupOnboarding is groups.Onboarding in a bundle; tutorials by id.
type groupOnboarding struct {
	DefaultPersona string   `json:"default_persona,omitempty" yaml:"default_persona,omitempty"`
	WelcomeMessage string   `json:"welcome_message,omitempty" yaml:"welcome_message,omitempty"`
	Tutorials      []string `json:"tutorials,omitempty" yaml:"tutorials,omitempty"`
	TourMandatory  bool     `json:"tour_mandatory,omitempty" yaml:"tour_mandatory,omitempty"`
}

// GroupOnboarding is a bundle's groupOnboarding.
type GroupOnboarding = groupOnboarding

// groupLink is an Entra group or GitHub team whose members the group takes
// in; its reference is kept as it is and mapped on import.
type groupLink struct {
	Provider string `json:"provider" yaml:"provider"`
	Ref      string `json:"ref" yaml:"ref"`
	Name     string `json:"name,omitempty" yaml:"name,omitempty"`
}

// groupMember is a member added by hand.
type groupMember struct {
	UPN       string     `json:"upn" yaml:"upn"`
	ExpiresAt *time.Time `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
}

func (e *Exporter) groupFiles(ctx context.Context, r refs, members bool, only string) ([]file, error) {
	gs, err := e.Groups.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]file, 0, len(gs))
	for _, g := range gs {
		if only != "" && g.ID != only {
			continue
		}
		if in, err := r.covers(ctx, e, g.ID, g.CostCentre); err != nil || !in {
			if err != nil {
				return nil, err
			}
			continue
		}
		f := &groupFile{Slug: r.groups[g.ID], Name: g.Name, Description: g.Description, CostCentre: g.CostCentre, Builtin: g.Builtin,
			Owners: []string{}, Parents: []string{}, ExternalLinks: []groupLink{}, Policies: []string{}}
		if o := g.Onboarding; o.DefaultPersona != "" || o.WelcomeMessage != "" || len(o.Tutorials) > 0 || o.TourMandatory {
			f.Onboarding = &groupOnboarding{DefaultPersona: o.DefaultPersona, WelcomeMessage: o.WelcomeMessage, Tutorials: o.Tutorials, TourMandatory: o.TourMandatory}
		}
		for _, o := range g.Owners {
			f.Owners = append(f.Owners, r.people[o.ID])
		}
		for _, p := range g.Parents {
			f.Parents = append(f.Parents, r.groups[p.ID])
		}
		links, err := e.Groups.Links(ctx, g.ID)
		if err != nil {
			return nil, err
		}
		for _, l := range links {
			f.ExternalLinks = append(f.ExternalLinks, groupLink{Provider: l.Provider, Ref: l.Ref, Name: l.Name})
		}
		attached, err := e.Policies.OfGroup(ctx, g.ID)
		if err != nil {
			return nil, err
		}
		for _, p := range attached {
			f.Policies = append(f.Policies, r.policies[p.ID])
		}
		if f.Quotas, err = e.quotasOf(ctx, g.ID); err != nil {
			return nil, err
		}
		if f.Budget, err = e.budgetOf(ctx, g.ID); err != nil {
			return nil, err
		}
		if members {
			list, err := e.Groups.Members(ctx, g.ID)
			if err != nil {
				return nil, err
			}
			for _, m := range list {
				if m.Direct {
					f.Members = append(f.Members, groupMember{UPN: r.people[m.User.ID], ExpiresAt: utc(m.ExpiresAt)})
				}
			}
		}
		slices.Sort(f.Owners)
		slices.Sort(f.Parents)
		slices.Sort(f.Policies)
		slices.SortFunc(f.Members, func(a, b groupMember) int { return strings.Compare(a.UPN, b.UPN) })
		out = append(out, file{kind: "groups", path: "groups/" + f.Slug, object: f})
	}
	return out, nil
}

// roleFile is one role: its own permissions and the roles it inherits from.
type roleFile struct {
	Slug        string   `json:"slug" yaml:"slug"`
	Name        string   `json:"name" yaml:"name"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Builtin     bool     `json:"builtin,omitempty" yaml:"builtin,omitempty"`
	Permissions []string `json:"permissions" yaml:"permissions"`
	Parents     []string `json:"parents" yaml:"parents"`
}

func (e *Exporter) roleFiles(ctx context.Context, r refs, only string) ([]file, error) {
	rs, err := e.Roles.Roles(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]file, 0, len(rs))
	for _, l := range rs {
		if only != "" && l.ID != only {
			continue
		}
		f := &roleFile{Slug: r.roles[l.ID], Name: l.Role.Name, Description: l.Role.Description, Builtin: l.Role.Builtin,
			Permissions: []string{}, Parents: []string{}}
		for _, p := range l.Role.Permissions {
			f.Permissions = append(f.Permissions, string(p))
		}
		for _, p := range l.Parents {
			f.Parents = append(f.Parents, r.roles[p.ID])
		}
		slices.Sort(f.Permissions)
		slices.Sort(f.Parents)
		out = append(out, file{kind: "roles", path: "roles/" + f.Slug, object: f})
	}
	return out, nil
}

// assignmentsFile is everyone a role is given to.
type assignmentsFile struct {
	Role        string       `json:"role" yaml:"role"`
	Assignments []assignment `json:"assignments" yaml:"assignments"`
}

// assignment names its principal the portable way: a person by UPN, an
// Iglu group by slug, an Entra group by its object ID and an OpenID Connect
// provider's group by what its tokens call it (both mapped on import).
type assignment struct {
	User               string          `json:"user,omitempty" yaml:"user,omitempty"`
	Group              string          `json:"group,omitempty" yaml:"group,omitempty"`
	EntraGroup         string          `json:"entra_group,omitempty" yaml:"entra_group,omitempty"`
	OIDCGroup          string          `json:"oidc_group,omitempty" yaml:"oidc_group,omitempty"`
	Scope              assignmentScope `json:"scope" yaml:"scope"`
	Eligible           bool            `json:"eligible,omitempty" yaml:"eligible,omitempty"`
	MaxActivationHours int             `json:"max_activation_hours,omitempty" yaml:"max_activation_hours,omitempty"`
	ExpiresAt          *time.Time      `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
	Reason             string          `json:"reason,omitempty" yaml:"reason,omitempty"`
}

type assignmentScope struct {
	Type               string   `json:"type" yaml:"type"`
	Groups             []string `json:"groups,omitempty" yaml:"groups,omitempty"`
	IncludeDescendants bool     `json:"include_descendants,omitempty" yaml:"include_descendants,omitempty"`
	CostCentres        []string `json:"cost_centres,omitempty" yaml:"cost_centres,omitempty"`
}

func (e *Exporter) assignmentFiles(ctx context.Context, r refs, only string) ([]file, error) {
	list, err := e.Roles.Assignments(ctx)
	if err != nil {
		return nil, err
	}
	byRole := map[string]*assignmentsFile{}
	var out []file
	for _, a := range list {
		if only != "" && a.RoleID != only {
			continue
		}
		if r.within != nil {
			reach, err := e.Roles.Within(ctx, a.Scope)
			if err != nil {
				return nil, err
			}
			if !all(reach, r.within) {
				continue // it reaches beyond the exporter's scope
			}
		}
		slug := r.roles[a.RoleID]
		f := byRole[slug]
		if f == nil {
			f = &assignmentsFile{Role: slug}
			byRole[slug] = f
			out = append(out, file{kind: "role_assignments", path: "role-assignments/" + slug, object: f})
		}
		x := assignment{Scope: assignmentScope{Type: a.Scope.Type, IncludeDescendants: a.Scope.IncludeDescendants, CostCentres: a.Scope.Values},
			Eligible: a.Eligible, MaxActivationHours: a.MaxActivationHours, ExpiresAt: utc(a.ExpiresAt), Reason: a.Reason}
		for _, g := range a.Scope.GroupIDs {
			x.Scope.Groups = append(x.Scope.Groups, r.groups[g])
		}
		switch a.PrincipalType {
		case roles.PrincipalUser:
			x.User = r.people[a.PrincipalID]
		case roles.PrincipalIgluGroup:
			x.Group = r.groups[a.PrincipalID]
		case roles.PrincipalEntraGroup:
			x.EntraGroup = a.PrincipalID
		case roles.PrincipalOIDCGroup:
			x.OIDCGroup = a.PrincipalID
		default:
			continue // never stored; nothing to carry
		}
		f.Assignments = append(f.Assignments, x)
	}
	for _, f := range byRole {
		slices.SortFunc(f.Assignments, func(a, b assignment) int {
			return strings.Compare(a.User+"\x00"+a.Group+"\x00"+a.EntraGroup+"\x00"+a.OIDCGroup, b.User+"\x00"+b.Group+"\x00"+b.EntraGroup+"\x00"+b.OIDCGroup)
		})
	}
	return out, nil
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// covers says whether the export may hold the group: always for the whole
// organisation, else when the exporter's scope covers it.
func (r refs) covers(ctx context.Context, e *Exporter, id, costCentre string) (bool, error) {
	if r.within == nil {
		return true, nil
	}
	on, err := e.Roles.GroupResource(ctx, id, costCentre)
	return err == nil && r.within(on), err
}

func all(reach []roles.Resource, within Within) bool {
	for _, on := range reach {
		if !within(on) {
			return false
		}
	}
	return true
}
