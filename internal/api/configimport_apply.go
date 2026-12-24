package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// importer applies a bundle's objects through Iglu's own routes, as the
// person importing, inside the change request's transaction: each step is
// checked and audited as if they made it by hand, and keeps its version
// (spec §13.2).
type importer struct {
	s   *Server
	ctx context.Context
	rp  replay

	strategy string
	mirror   bool
	chosen   func(path string) bool
	diffs    map[string]configio.ObjectDiff // by path
	values   map[string]any                 // redacted settings' values, by key

	ids     map[string]map[string]string // kind → slug → id, as Iglu has them
	renamed map[string]map[string]string // kind → a bundle slug kept beside Iglu's → its new slug
	people  map[string]string            // lower-case UPN → replacement UPN; "" leaves it out
	links   map[string]string            // provider + "\x00" + ref → replacement; "" leaves it out
	members bool                         // the bundle carries groups' members

	applied []ImportStep
}

// stepRefused is a step Iglu refused; the whole import is undone.
type stepRefused struct{ path, message string }

func (e *stepRefused) Error() string { return e.path + ": " + e.message }

// note keeps what was done with an object, for the answer the second
// approver decides on: its name, and the values it set. filled are fields
// the importer gave a value for that the bundle could not carry.
func (im *importer) note(path string, action ImportStepAction, filled ...string) {
	d := im.diffs[path]
	step := ImportStep{Action: action, Path: path, Name: optional(d.Name)}
	if action != ImportStepActionSkip {
		changes := []ImportFieldChange{}
		for _, c := range d.Changes {
			changes = append(changes, ImportFieldChange{Field: c.Field, From: c.From, To: c.To})
		}
		for _, field := range filled {
			changes = append(changes, ImportFieldChange{Field: field, To: configio.Hidden})
		}
		step.Changes = &changes
	}
	im.applied = append(im.applied, step)
}

// call sends one request through the routes and keeps the version of what
// it changed, as an approved change does.
func (im *importer) call(path, operation, method, target string, body any) (*recorded, error) {
	var b []byte
	if body != nil {
		var err error
		if b, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	rec := im.s.run(im.ctx, im.rp, method, target, b)
	if !rec.ok() {
		var e Error
		_ = json.Unmarshal(rec.body.Bytes(), &e) // our own error body
		if e.Message == "" {
			e.Message = fmt.Sprintf("Iglu answered %d.", rec.status)
		}
		return nil, &stepRefused{path, e.Message}
	}
	if g, ok := governedOperations[operation]; ok {
		u := strings.SplitN(target, "?", 2)[0]
		after, id := im.s.afterOf(im.ctx, im.rp, g, u, b, rec, segment(u, g.target))
		ctx, answer := im.ctx, rec.body.Bytes()
		*im.rp.later = append(*im.rp.later, func(changeRequest string) error {
			return im.s.keepVersion(ctx, g.kind, id, after, answer, changeRequest, im.rp.session.UserID)
		})
	}
	return rec, nil
}

// madeID is the id in a create's answer.
func madeID(rec *recorded) string {
	var made struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rec.body.Bytes(), &made) // our own answer
	return made.ID
}

// decide turns an object's diff into what to do with it: "" to pass over,
// else create, update or keep_both.
func (im *importer) decide(path string) ImportStepAction {
	a := im.diffs[path].Action
	if !im.chosen(path) || a == "unchanged" || a == "delete" || a == "" {
		return ""
	}
	if a == "create" {
		return ImportStepActionCreate
	}
	switch im.strategy {
	case "overwrite":
		return ImportStepActionUpdate
	case "keep_both":
		return ImportStepActionKeepBoth
	}
	im.note(path, ImportStepActionSkip)
	return ""
}

// id resolves a bundle's slug to Iglu's id, following a renamed copy.
func (im *importer) id(kind, slug string) string {
	if to, ok := im.renamed[kind][slug]; ok {
		slug = to
	}
	return im.ids[kind][slug]
}

// person maps a UPN to a user id; false when the mapping leaves it out.
func (im *importer) person(upn string) (string, bool) {
	upn = strings.ToLower(upn)
	if to, ok := im.people[upn]; ok {
		if to == "" {
			return "", false
		}
		upn = strings.ToLower(to)
	}
	id, ok := im.ids["user"][upn]
	return id, ok
}

// link maps a provider group; false when the mapping leaves it out.
func (im *importer) link(provider, ref string) (string, bool) {
	if to, ok := im.links[provider+"\x00"+ref]; ok {
		return to, to != ""
	}
	return ref, true
}

func (im *importer) run(objects []configio.Object) error {
	byKind := map[string][]configio.Object{}
	for _, o := range objects {
		byKind[o.Kind] = append(byKind[o.Kind], o)
	}
	// In this order, so that what an object names exists before it.
	for _, step := range []struct {
		kind  string
		apply func([]configio.Object) error
	}{{"ca_bundles", im.catalogues("ca_bundles")}, {"package_registries", im.catalogues("package_registries")},
		{"package_profiles", im.catalogues("package_profiles")}, {"egress_sets", im.catalogues("egress_sets")}, {"secrets", im.catalogues("secrets")},
		{"code_quality_profiles", im.catalogues("code_quality_profiles")}, {"ai_providers", im.catalogues("ai_providers")}, {"dlp_patterns", im.catalogues("dlp_patterns")},
		{"naming_rules", im.catalogues("naming_rules")}, {"branch_protection_profiles", im.catalogues("branch_protection_profiles")}, {"repo_locations", im.catalogues("repo_locations")},
		{"repo_template_archives", im.starterPacks}, {"repo_templates", im.catalogues("repo_templates")},
		{"settings", im.settings}, {"usage_rates", im.usageRates}, {"tutorial_images", im.tutorialImages}, {"tutorials", im.tutorials}, {"policies", im.policies}, {"roles", im.roles}, {"groups", im.groups},
		{"data_sources", im.catalogues("data_sources")}, {"anomaly_rules", im.catalogues("anomaly_rules")}, {"role_assignments", im.assignments},
		{"templates", im.templates}, {"runtimes", im.runtimes}, {"access_reviews", im.accessReviews}, {"pending_users", im.pendingUsers}, {"barriers", im.barriers}, {"overrides", im.overrides}, {"igloos", im.igloos}, {"presets", im.presets}, {"projects", im.projects}, {"status_components", im.statusOverrides},
		{"ticket_integrations", im.catalogues("ticket_integrations")}, {"ticket_mappings", im.ticketMappings}} {
		if err := step.apply(byKind[step.kind]); err != nil {
			return err
		}
	}
	if im.mirror {
		return im.deletes()
	}
	return nil
}

func (im *importer) settings(objects []configio.Object) error {
	var changes []SettingChange
	var paths []string
	current, err := im.s.settings.Ceilings(im.ctx)
	if err != nil {
		return err
	}
	for _, o := range objects {
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		f := o.Value.(*configio.SettingsFile)
		if f.Ceilings != nil {
			changes = append(changes, ceilingChanges(f, current)...)
		}
		var filled []string
		for key, value := range f.Settings {
			if value == configio.Redacted {
				if value = im.values[key]; value == nil {
					continue // left out: it keeps its value here
				}
				filled = append(filled, "settings."+key)
			}
			changes = append(changes, SettingChange{Key: key, Value: value})
		}
		if action == ImportStepActionKeepBoth {
			action = ImportStepActionUpdate // a setting has one value
		}
		slices.Sort(filled)
		im.note(o.Path, action, filled...)
		paths = append(paths, o.Path)
	}
	slices.SortStableFunc(changes, func(a, b SettingChange) int { return strings.Compare(a.Key, b.Key) })
	for len(changes) > 0 { // the route takes 100 at a time
		n := min(len(changes), 100)
		if _, err := im.call(strings.Join(paths, ", "), "ChangeSettings", http.MethodPatch, "/api/admin/settings", ChangeSettingsJSONBody{Changes: changes[:n]}); err != nil {
			return err
		}
		changes = changes[n:]
	}
	return nil
}

// ceilingChanges makes a category's ceilings those of its file: sets the
// ones that differ and removes the ones it does not have.
func ceilingChanges(f *configio.SettingsFile, current map[string]json.RawMessage) []SettingChange {
	yes := true
	var out []SettingChange
	for key, want := range f.Ceilings {
		var now any
		if raw, ok := current[key]; !ok || json.Unmarshal(raw, &now) != nil || !sameValue(now, want) {
			out = append(out, SettingChange{Key: key, Ceiling: &yes, Value: want})
		}
	}
	for key := range current {
		if def, ok := registry.Lookup(key); ok && def.Category == f.Category && f.Ceilings[key] == nil {
			out = append(out, SettingChange{Key: key, Ceiling: &yes, Reset: &yes})
		}
	}
	return out
}

// sameValue compares by JSON spelling: a bundle's YAML numbers are ints, the
// database's are floats.
func sameValue(a, b any) bool {
	x, err := json.Marshal(a)
	y, err2 := json.Marshal(b)
	return err == nil && err2 == nil && bytes.Equal(x, y)
}

// copyName is the name of a bundle's object kept beside Iglu's, and its
// slug in the bundle's terms.
func (im *importer) copyName(kind, slug, name, suffix string) string {
	if im.renamed[kind] == nil {
		im.renamed[kind] = map[string]string{}
	}
	im.renamed[kind][slug] = configio.Slug(name + suffix)
	return name + suffix
}

func (im *importer) policies(objects []configio.Object) error {
	for _, o := range objects {
		f := o.Value.(*configio.PolicyFile)
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		if f.Builtin {
			im.note(o.Path, ImportStepActionSkip) // the same in every Iglu
			continue
		}
		fields := map[string]any{}
		for k, v := range f.Fields {
			fields[k] = v
		}
		draft := PolicyDraft{Name: f.Name, Description: &f.Description, Kind: PolicyKind(f.Kind), Fields: &fields}
		switch action {
		case ImportStepActionUpdate:
			id := im.ids["policies"][f.Slug]
			p, err := im.s.policies.Get(im.ctx, id)
			if err != nil {
				return err
			}
			if _, err := im.call(o.Path, "ChangePolicy", http.MethodPut, "/api/admin/policies/"+id, ChangePolicyJSONRequestBody{
				Name: draft.Name, Description: draft.Description, Kind: draft.Kind, Fields: draft.Fields, Version: p.Version}); err != nil {
				return err
			}
		default:
			if action == ImportStepActionKeepBoth {
				draft.Name = im.copyName("policies", f.Slug, f.Name, " (imported)")
			}
			rec, err := im.call(o.Path, "CreatePolicy", http.MethodPost, "/api/admin/policies", draft)
			if err != nil {
				return err
			}
			im.ids["policies"][configio.Slug(draft.Name)] = madeID(rec)
		}
		im.note(o.Path, action)
	}
	return nil
}

// role finds a stored role by id.
func (im *importer) role(id string) (roles.Listed, error) {
	all, err := im.s.roles.Roles(im.ctx)
	if err != nil {
		return roles.Listed{}, err
	}
	for _, r := range all {
		if r.ID == id {
			return r, nil
		}
	}
	return roles.Listed{}, fmt.Errorf("role %s vanished during the import", id)
}

func (im *importer) roles(objects []configio.Object) error {
	var done []configio.Object
	for _, o := range objects {
		f := o.Value.(*configio.RoleFile)
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		if f.Builtin {
			im.note(o.Path, ImportStepActionSkip) // built-in roles are the code's
			continue
		}
		switch action {
		case ImportStepActionUpdate:
			id := im.ids["roles"][f.Slug]
			r, err := im.role(id)
			if err != nil {
				return err
			}
			if _, err := im.call(o.Path, "ChangeRole", http.MethodPatch, "/api/admin/roles/"+id, ChangeRoleJSONRequestBody{
				Version: r.Role.Version, Name: &f.Name, Description: &f.Description, Permissions: &f.Permissions}); err != nil {
				return err
			}
		default:
			name := f.Name
			if action == ImportStepActionKeepBoth {
				name = im.copyName("roles", f.Slug, f.Name, "_imported")
			}
			rec, err := im.call(o.Path, "CreateRole", http.MethodPost, "/api/admin/roles", RoleDraft{Name: name, Description: &f.Description, Permissions: &f.Permissions})
			if err != nil {
				return err
			}
			im.ids["roles"][configio.Slug(name)] = madeID(rec)
		}
		im.note(o.Path, action)
		done = append(done, o)
	}
	// Parents once every role exists, since roles name each other.
	for _, o := range done {
		f := o.Value.(*configio.RoleFile)
		id := im.id("roles", f.Slug)
		r, err := im.role(id)
		if err != nil {
			return err
		}
		parents := []string{}
		for _, p := range f.Parents {
			parents = append(parents, im.id("roles", p))
		}
		now := make([]string, 0, len(r.Parents))
		for _, p := range r.Parents {
			now = append(now, p.ID)
		}
		if same(parents, now) {
			continue
		}
		if _, err := im.call(o.Path, "ChangeRole", http.MethodPatch, "/api/admin/roles/"+id, ChangeRoleJSONRequestBody{Version: r.Role.Version, Parents: uuidsOf(parents)}); err != nil {
			return err
		}
	}
	return nil
}

// same compares two id lists as sets.
func same(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

func (im *importer) owners(upns []string) []string {
	var ids []string
	for _, upn := range upns {
		if id, ok := im.person(upn); ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 { // every owner was left out: the importer owns it
		ids = []string{im.rp.session.UserID}
	}
	return ids
}

func (im *importer) groups(objects []configio.Object) error {
	type pending struct {
		o      configio.Object
		action ImportStepAction
	}
	var done []pending
	for _, o := range objects {
		f := o.Value.(*configio.GroupFile)
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		owners := im.owners(f.Owners)
		switch {
		case f.Builtin && action == ImportStepActionUpdate:
			// A built-in group cannot change; its policies can.
		case f.Builtin:
			im.note(o.Path, ImportStepActionSkip)
			continue
		case action == ImportStepActionUpdate:
			id := im.ids["groups"][f.Slug]
			g, err := im.s.groups.Get(im.ctx, id)
			if err != nil {
				return err
			}
			if _, err := im.call(o.Path, "ChangeGroup", http.MethodPatch, "/api/admin/groups/"+id, ChangeGroupJSONRequestBody{
				Version: g.Version, Name: &f.Name, Description: &f.Description, CostCentre: &f.CostCentre, Owners: uuidsOf(owners),
				Onboarding: onboardingOf(f.Onboarding)}); err != nil {
				return err
			}
		default:
			name := f.Name
			if action == ImportStepActionKeepBoth {
				name = im.copyName("groups", f.Slug, f.Name, " (imported)")
			}
			rec, err := im.call(o.Path, "CreateGroup", http.MethodPost, "/api/admin/groups", GroupDraft{Name: name, Description: &f.Description,
				CostCentre: &f.CostCentre, Owners: *uuidsOf(owners), Onboarding: onboardingOf(f.Onboarding)})
			if err != nil {
				return err
			}
			im.ids["groups"][configio.Slug(name)] = madeID(rec)
		}
		im.note(o.Path, action)
		done = append(done, pending{o, action})
	}
	// What groups name of each other and of policies, once all exist.
	for _, p := range done {
		f := p.o.Value.(*configio.GroupFile)
		id := im.id("groups", f.Slug)
		replace := p.action != ImportStepActionUpdate || im.strategy == "overwrite"
		if !f.Builtin {
			if err := im.groupParents(p.o.Path, id, f); err != nil {
				return err
			}
			if err := im.groupLinks(p.o.Path, id, f, replace); err != nil {
				return err
			}
			if im.members {
				if err := im.groupMembers(p.o.Path, id, f, replace); err != nil {
					return err
				}
			}
		}
		if err := im.groupPolicies(p.o.Path, id, f, replace); err != nil {
			return err
		}
		if err := im.groupQuotas(p.o.Path, id, f, replace); err != nil {
			return err
		}
		if err := im.groupBudget(p.o.Path, id, f, replace); err != nil {
			return err
		}
	}
	return nil
}

// onboardingOf is a bundle group's onboarding as the API takes it; none
// (an older bundle, or an empty one) leaves the group's as it is.
func onboardingOf(o *configio.GroupOnboarding) *GroupOnboarding {
	if o == nil {
		return nil
	}
	return &GroupOnboarding{DefaultPersona: GroupOnboardingDefaultPersona(o.DefaultPersona), WelcomeMessage: o.WelcomeMessage,
		Tutorials: append([]string{}, o.Tutorials...), TourMandatory: o.TourMandatory}
}

func (im *importer) groupParents(path, id string, f *configio.GroupFile) error {
	g, err := im.s.groups.Get(im.ctx, id)
	if err != nil {
		return err
	}
	parents := []string{}
	for _, p := range f.Parents {
		parents = append(parents, im.id("groups", p))
	}
	now := make([]string, 0, len(g.Parents))
	for _, p := range g.Parents {
		now = append(now, p.ID)
	}
	if same(parents, now) {
		return nil
	}
	_, err = im.call(path, "ChangeGroup", http.MethodPatch, "/api/admin/groups/"+id, ChangeGroupJSONRequestBody{Version: g.Version, Parents: uuidsOf(parents)})
	return err
}

func (im *importer) groupLinks(path, id string, f *configio.GroupFile, replace bool) error {
	now, err := im.s.groups.Links(im.ctx, id)
	if err != nil {
		return err
	}
	want := map[string]configio.GroupLink{}
	for _, l := range f.ExternalLinks {
		if ref, ok := im.link(l.Provider, l.Ref); ok {
			l.Ref = ref
			want[l.Provider+"\x00"+ref] = l
		}
	}
	have := map[string]bool{}
	for _, l := range now {
		key := l.Provider + "\x00" + l.Ref
		have[key] = true
		if _, keep := want[key]; !keep && replace {
			if _, err := im.call(path, "RemoveGroupLink", http.MethodDelete, "/api/admin/groups/"+id+"/external-links/"+l.Provider+"/"+l.Ref, nil); err != nil {
				return err
			}
		}
	}
	for _, key := range slices.Sorted(mapKeys(want)) {
		if l := want[key]; !have[key] {
			if _, err := im.call(path, "AddGroupLink", http.MethodPost, "/api/admin/groups/"+id+"/external-links", GroupLink{
				Provider: ProviderID(l.Provider), Ref: l.Ref, Name: l.Name}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (im *importer) groupMembers(path, id string, f *configio.GroupFile, replace bool) error {
	now, err := im.s.groups.Members(im.ctx, id)
	if err != nil {
		return err
	}
	want := map[string]*time.Time{}
	for _, m := range f.Members {
		if uid, ok := im.person(m.UPN); ok {
			want[uid] = m.ExpiresAt
		}
	}
	have := map[string]bool{}
	for _, m := range now {
		if !m.Direct {
			continue
		}
		have[m.User.ID] = true
		if _, keep := want[m.User.ID]; !keep && replace {
			if _, err := im.call(path, "RemoveGroupMember", http.MethodDelete, "/api/admin/groups/"+id+"/members/"+m.User.ID, nil); err != nil {
				return err
			}
		}
	}
	for _, uid := range slices.Sorted(mapKeys(want)) {
		if have[uid] {
			continue
		}
		if _, err := im.call(path, "AddGroupMembers", http.MethodPost, "/api/admin/groups/"+id+"/members", AddGroupMembersJSONRequestBody{
			Users: []openapi_types.UUID{mustUUID(uid)}, ExpiresAt: want[uid]}); err != nil {
			return err
		}
	}
	return nil
}

func (im *importer) groupPolicies(path, id string, f *configio.GroupFile, replace bool) error {
	now, err := im.s.policies.OfGroup(im.ctx, id)
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for _, p := range f.Policies {
		want[im.id("policies", p)] = true
	}
	have := map[string]bool{}
	for _, p := range now {
		have[p.ID] = true
		if !want[p.ID] && replace {
			if _, err := im.call(path, "DetachGroupPolicy", http.MethodDelete, "/api/admin/groups/"+id+"/policies/"+p.ID, nil); err != nil {
				return err
			}
		}
	}
	for _, pid := range slices.Sorted(mapKeys(want)) {
		if !have[pid] {
			if _, err := im.call(path, "AttachGroupPolicy", http.MethodPost, "/api/admin/groups/"+id+"/policies", AttachGroupPolicyJSONRequestBody{Policy: mustUUID(pid)}); err != nil {
				return err
			}
		}
	}
	return nil
}

func uuidsOf(ids []string) *[]openapi_types.UUID {
	out := make([]openapi_types.UUID, len(ids))
	for i, id := range ids {
		out[i] = mustUUID(id)
	}
	return &out
}

func mapKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// assignmentKey names an assignment by who holds it and where, which is
// what makes two the same.
func assignmentKey(principalType, principalID string, s roles.Scope) string {
	slices.Sort(s.GroupIDs)
	slices.Sort(s.Values)
	b, _ := json.Marshal(s) // plain values always marshal
	return principalType + "\x00" + principalID + "\x00" + string(b)
}

func (im *importer) assignments(objects []configio.Object) error {
	if len(objects) == 0 {
		return nil
	}
	all, err := im.s.roles.Assignments(im.ctx)
	if err != nil {
		return err
	}
	for _, o := range objects {
		f := o.Value.(*configio.AssignmentsFile)
		action := im.decide(o.Path)
		if action == "" {
			continue
		}
		role := im.id("roles", f.Role)
		want := map[string]NewRoleAssignment{}
		for _, a := range f.Assignments {
			n := NewRoleAssignment{RoleId: mustUUID(role), Eligible: &a.Eligible, ExpiresAt: a.ExpiresAt}
			if a.Reason != "" {
				n.Reason = &a.Reason
			}
			if a.MaxActivationHours > 0 {
				n.MaxActivationHours = &a.MaxActivationHours
			}
			var ok bool
			switch {
			case a.User != "":
				n.PrincipalType, n.PrincipalId = roles.PrincipalUser, ""
				n.PrincipalId, ok = im.person(a.User)
			case a.Group != "":
				n.PrincipalType, n.PrincipalId, ok = roles.PrincipalIgluGroup, im.id("groups", a.Group), true
			default:
				n.PrincipalType = roles.PrincipalEntraGroup
				n.PrincipalId, ok = im.link("microsoft", a.EntraGroup)
			}
			if !ok {
				continue // its holder was left out
			}
			scope := roles.Scope{Type: a.Scope.Type, IncludeDescendants: a.Scope.IncludeDescendants, Values: a.Scope.CostCentres}
			for _, g := range a.Scope.Groups {
				scope.GroupIDs = append(scope.GroupIDs, im.id("groups", g))
			}
			n.Scope = AssignmentScope{Type: AssignmentScopeType(scope.Type)}
			if len(scope.GroupIDs) > 0 {
				n.Scope.GroupIds = uuidsOf(scope.GroupIDs)
			}
			if len(scope.Values) > 0 {
				n.Scope.Values = &scope.Values
			}
			if scope.IncludeDescendants {
				n.Scope.IncludeDescendants = &scope.IncludeDescendants
			}
			want[assignmentKey(n.PrincipalType, n.PrincipalId, scope)] = n
		}
		have := map[string]bool{}
		replace := action != ImportStepActionKeepBoth
		for _, a := range all {
			if a.RoleID != role {
				continue
			}
			key := assignmentKey(a.PrincipalType, a.PrincipalID, a.Scope)
			have[key] = true
			if _, keep := want[key]; !keep && replace {
				if _, err := im.call(o.Path, "DeleteRoleAssignment", http.MethodDelete, "/api/admin/role-assignments/"+a.ID, nil); err != nil {
					return err
				}
			}
		}
		for _, key := range slices.Sorted(mapKeys(want)) {
			if !have[key] {
				if _, err := im.call(o.Path, "CreateRoleAssignment", http.MethodPost, "/api/admin/role-assignments", want[key]); err != nil {
					return err
				}
			}
		}
		im.note(o.Path, action)
	}
	return nil
}

// deletes removes, in mirror mode, the chosen objects the bundle lacks:
// assignments first, then what they name, then the catalogues policies
// and registries name.
func (im *importer) deletes() error {
	var paths []string
	for path, d := range im.diffs {
		if d.Action == "delete" && im.chosen(path) {
			paths = append(paths, path)
		}
	}
	order := map[string]int{"role-assignments": 0, "data-sources": 0, "groups": 1, "roles": 2, "policies": 3, "package-profiles": 4,
		"package-registries": 5, "ca-bundles": 6, "egress-sets": 7, "secrets": 8, "naming-rules": 9, "repo-locations": 9, "branch-protection-profiles": 10, "tutorials": 10, "status-components": 11, "overrides": 0, "anomaly-rules": 0}
	slices.SortFunc(paths, func(a, b string) int {
		fa, fb := strings.SplitN(a, "/", 2)[0], strings.SplitN(b, "/", 2)[0]
		if order[fa] != order[fb] {
			return order[fa] - order[fb]
		}
		return strings.Compare(a, b)
	})
	var all []roles.Assignment
	for _, path := range paths {
		folder, slug, _ := strings.Cut(path, "/")
		switch folder {
		case "role-assignments":
			if all == nil {
				var err error
				if all, err = im.s.roles.Assignments(im.ctx); err != nil {
					return err
				}
			}
			role := im.ids["roles"][slug]
			for _, a := range all {
				if a.RoleID == role {
					if _, err := im.call(path, "DeleteRoleAssignment", http.MethodDelete, "/api/admin/role-assignments/"+a.ID, nil); err != nil {
						return err
					}
				}
			}
		case "groups", "roles", "policies":
			op := map[string]string{"groups": "DeleteGroup", "roles": "DeleteRole", "policies": "DeletePolicy"}[folder]
			if _, err := im.call(path, op, http.MethodDelete, "/api/admin/"+folder+"/"+im.ids[folder][slug], nil); err != nil {
				return err
			}
		case "tutorials":
			if _, err := im.call(path, "DeleteTutorial", http.MethodDelete, "/api/admin/tutorials/"+slug, nil); err != nil {
				return err
			}
		case "overrides":
			id, err := im.overrideHeld(slug)
			if err != nil {
				return err
			}
			if _, err := im.call(path, "DeleteOverride", http.MethodDelete, "/api/admin/overrides/"+id, nil); err != nil {
				return err
			}
		case "status-components":
			if _, err := im.call(path, "ClearStatusOverride", http.MethodDelete, "/api/admin/status/components/"+slug+"/override", nil); err != nil {
				return err
			}
		case "package-profiles", "package-registries", "ca-bundles", "egress-sets", "secrets", "data-sources", "naming-rules", "repo-locations", "branch-protection-profiles", "anomaly-rules":
			op := map[string]string{"package-profiles": "DeletePackageProfile", "package-registries": "DeletePackageRegistry",
				"ca-bundles": "DeleteCABundle", "egress-sets": "DeleteEgressSet", "secrets": "DeleteCatalogSecret", "data-sources": "DeleteDataSource",
				"anomaly-rules": "DeleteAnomalyRule", "naming-rules": "DeleteNamingRule", "repo-locations": "DeleteRepoLocation",
				"branch-protection-profiles": "DeleteBranchProtectionProfile"}[folder]
			if _, err := im.call(path, op, http.MethodDelete, "/api/admin/"+folder+"/"+slug, nil); err != nil {
				return err
			}
		default:
			return &stepRefused{path, "This Iglu cannot delete " + folder + " in an import."}
		}
		im.note(path, ImportStepActionDelete)
	}
	return nil
}
