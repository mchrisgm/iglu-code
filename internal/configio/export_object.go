package configio

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
)

// ErrNoObject is an object asked for by id that does not exist.
var ErrNoObject = errors.New("configio: no such object")

// ObjectOptions shape one object's file.
type ObjectOptions struct {
	Format string // "yaml" or "json"
	// GroupMembers adds a group's members added by hand.
	GroupMembers bool
	// Entitlements adds what a group's members are entitled to (spec §13.4).
	Entitlements bool
	// PolicyVersions adds a policy's history.
	PolicyVersions bool
	// Within limits it to the exporter's scope (see Exporter.Export).
	Within Within
}

// Object is one object, or one settings category, as the file it would be
// in a bundle, for "Export as YAML" (spec §13.4). It is not signed: a bundle
// is what imports. kind is "settings" (id a category id) or one of Kinds;
// id is the object's slug, as a bundle names it, or its id; for
// role_assignments it is the role's.
func (e *Exporter) Object(ctx context.Context, kind, id string, o ObjectOptions) (name string, body []byte, err error) {
	if o.Format != "yaml" && o.Format != "json" {
		return "", nil, &Problem{"Choose yaml or json."}
	}
	if o.Within != nil && !slices.Contains(ScopedKinds, kind) {
		return "", nil, &Outside{outsideScope}
	}
	var files []file
	switch {
	case kind == "settings":
		if _, err := check(Selection{Settings: []string{id}}); err != nil || id == "all" {
			return "", nil, ErrNoObject
		}
		files, err = e.settingFiles(ctx, []string{id})
	case slices.Contains(Kinds, kind) && kind != "igloos": // an igloo exports from its own page (IglooSettings)
		var r refs
		if r, err = e.refs(ctx); err != nil {
			return "", nil, err
		}
		r.within = o.Within
		switch kind {
		case "policies":
			id = idOf(r.policies, id)
		case "groups":
			id = idOf(r.groups, id)
		case "roles", "role_assignments":
			id = idOf(r.roles, id)
		}
		switch kind {
		case "policies":
			files, err = e.policyFiles(ctx, o.PolicyVersions, id)
		case "groups":
			files, err = e.groupFiles(ctx, r, o.GroupMembers, id)
			if err == nil && len(files) == 1 && o.Entitlements {
				err = e.addEntitlements(ctx, files[0].object.(*groupFile), id)
			}
		case "roles":
			files, err = e.roleFiles(ctx, r, id)
		case "role_assignments":
			if _, ok := r.roles[id]; !ok {
				return "", nil, ErrNoObject
			}
			files, err = e.assignmentFiles(ctx, r, id)
			if err == nil && len(files) == 0 { // a role given to nobody
				files = []file{{kind: kind, path: "role-assignments/" + r.roles[id], object: &assignmentsFile{Role: r.roles[id], Assignments: []assignment{}}}}
			}
		case "pending_users":
			files, err = e.pendingFiles(ctx, r, id)
		case "tutorials":
			files, err = e.tutorialFiles(ctx, id)
		default:
			files, err = e.catalogueFiles(ctx, kind, r, id)
		}
	default:
		return "", nil, &Problem{fmt.Sprintf("There is no object type %q to export.", kind)}
	}
	if err != nil {
		return "", nil, err
	}
	// A tutorial's pictures are files of their own in a bundle; the one file
	// names them.
	files = slices.DeleteFunc(files, func(f file) bool { return f.kind == "tutorial_images" })
	if len(files) != 1 {
		return "", nil, ErrNoObject
	}
	body, err = encode(o.Format, files[0].object)
	return path.Base(files[0].path) + "." + o.Format, body, err
}

// idOf is the id an object goes by, given its id or its slug.
func idOf(slugs map[string]string, slugOrID string) string {
	if _, ok := slugs[slugOrID]; ok {
		return slugOrID
	}
	for id, slug := range slugs {
		if slug == slugOrID {
			return id
		}
	}
	return slugOrID
}

// addEntitlements fills in what membership of the group gives, sensitive
// values redacted.
func (e *Exporter) addEntitlements(ctx context.Context, f *groupFile, id string) error {
	fields, err := e.Entitlements.ForGroup(ctx, id)
	if err != nil {
		return err
	}
	f.Entitlements = make(map[string]any, len(fields))
	for key, field := range fields {
		f.Entitlements[key] = masked(key, field.Value)
	}
	return nil
}
