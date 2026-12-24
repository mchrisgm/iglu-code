package configio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/groups"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/policies"
	"github.com/mchrisgm/iglu-code/internal/projects"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/secrets"
	"github.com/mchrisgm/iglu-code/internal/settings"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Kinds are the object types a bundle can hold, besides settings.
var Kinds = []string{"policies", "groups", "roles", "role_assignments", "egress_sets", "package_registries", "package_profiles",
	"ca_bundles", "secrets", "data_sources", "code_quality_profiles", "naming_rules", "branch_protection_profiles", "repo_locations", "repo_templates", "ai_providers", "dlp_patterns", "anomaly_rules", "templates", "runtimes", "access_reviews", "pending_users", "igloos", "tutorials", "projects", "status_components", "barriers", "overrides", "usage_rates", "ticket_integrations", "ticket_mappings"}

// Selection is what to export.
type Selection struct {
	// Settings are category ids, or "all"; empty exports no settings.
	Settings []string `json:"settings,omitempty" yaml:"settings,omitempty"`
	Kinds    []string `json:"kinds,omitempty" yaml:"kinds,omitempty"`
	// PolicyVersions is "current" or "all".
	PolicyVersions string `json:"policy_versions,omitempty" yaml:"policy_versions,omitempty"`
	// GroupMembers adds each group's members added by hand.
	GroupMembers bool `json:"group_members,omitempty" yaml:"group_members,omitempty"`
	// StarterPacks adds the archives of the uploaded starters, with
	// repo_templates.
	StarterPacks bool `json:"starter_packs,omitempty" yaml:"starter_packs,omitempty"`
	// Scoped marks a bundle that holds only the exporter's part of the
	// organisation (spec §13.4, scoped admins).
	Scoped bool `json:"scoped,omitempty" yaml:"scoped,omitempty"`
	// Owner is the person a personal export is of, by UPN.
	Owner string `json:"owner,omitempty" yaml:"owner,omitempty"`
}

// Within says whether the exporter's scope covers a part of the
// organisation; nil is the whole organisation.
type Within func(roles.Resource) bool

// ScopedKinds are what an export limited to part of the organisation can
// hold; everything else (settings, policies, roles, the catalogues) belongs
// to the whole organisation.
var ScopedKinds = []string{"groups", "role_assignments", "access_reviews", "pending_users", "igloos"}

// Outside is an export that reaches beyond the exporter's scope.
type Outside struct{ Message string }

func (o *Outside) Error() string { return "configio: " + o.Message }

const outsideScope = "Your config.export covers only part of the organisation, so you can export only groups, role assignments, access reviews and igloo configurations inside it."

// Redacted stands for a sensitive value, which is never exported; it must
// be filled in on import.
const Redacted = "<redacted>"

// Exporter makes bundles.
type Exporter struct {
	Keys     *Keys
	Settings *settings.Service
	Policies *policies.Service
	Versions *changes.Service
	Groups   *groups.Service
	Roles    *roles.Service
	Pool     *pgxpool.Pool

	EgressSets *egress.Sets
	Registries *packages.Registries
	Profiles   *packages.Profiles
	CABundles  *packages.CABundles
	Secrets    *secrets.Catalog
	// DataSources is the data source catalogue (spec §8.1).
	DataSources *datasources.Catalog
	Reviews     *accessreviews.Service
	// Audit records the nightly backup; nil records nothing.
	Audit *audit.Log
	// Archives are the uploaded starters; nil exports none.
	Archives *projects.Archives
	// Pending is the invitations (spec §4.2); nil exports none.
	Pending *pending.Service
	// Entitlements fills in a single group's entitlements.
	Entitlements *entitlements.Service
	Version      string // Iglu's version, for the manifest
	Now          func() time.Time

	bundled map[string]map[string]string // kind → slug → name in the bundle compared with (see beside)
}

// Problem is a selection the exporter refuses.
type Problem struct{ Message string }

func (p *Problem) Error() string { return "configio: " + p.Message }

// Export builds a signed bundle of the selection in format "yaml" or "json".
// within limits it to the exporter's scope: objects outside it are left
// out, and a selection that needs the whole organisation is refused.
func (e *Exporter) Export(ctx context.Context, sel Selection, format string, by Person, within Within) ([]byte, Manifest, error) {
	sel.Owner = ""
	return e.export(ctx, sel, format, by, within, "")
}

// ExportWith is a whole export with more objects than Iglu holds, signed with
// its key, for mock mode's bundle to try the import wizard with (spec §30).
// extra is keyed by path without the extension, such as "groups/data-science".
func (e *Exporter) ExportWith(ctx context.Context, sel Selection, format string, by Person, extra map[string]any) ([]byte, error) {
	more := make([]file, 0, len(extra))
	for path, object := range extra {
		kind, _, _ := strings.Cut(path, "/")
		more = append(more, file{kind: kind, path: path, object: object})
	}
	bundle, _, err := e.export(ctx, sel, format, by, nil, "", more...)
	return bundle, err
}

// export is Export, of owner's igloos only when owner is set.
func (e *Exporter) export(ctx context.Context, sel Selection, format string, by Person, within Within, owner string, more ...file) ([]byte, Manifest, error) {
	sel, err := check(sel)
	if err != nil {
		return nil, Manifest{}, err
	}
	if sel.Scoped = within != nil; sel.Scoped && (len(sel.Settings) > 0 || slices.ContainsFunc(sel.Kinds, func(k string) bool { return !slices.Contains(ScopedKinds, k) })) {
		return nil, Manifest{}, &Outside{outsideScope}
	}
	if format != "yaml" && format != "json" {
		return nil, Manifest{}, &Problem{"Choose yaml or json."}
	}
	files, err := e.files(ctx, sel, owner, within)
	if err != nil {
		return nil, Manifest{}, err
	}
	files = append(files, more...)
	key, err := e.Keys.Current(ctx)
	if err != nil {
		return nil, Manifest{}, err
	}
	m := Manifest{IgluVersion: e.Version, SchemaVersion: SchemaVersion, ExportedAt: e.Now().UTC().Truncate(time.Second),
		Exporter: by, Selection: sel, Format: format}
	bundle, err := write(m, files, key)
	if err != nil {
		return nil, Manifest{}, err
	}
	m, _, _, err = Read(bundle) // the manifest as written, with counts and hashes
	return bundle, m, err
}

// files builds the objects of a selection, of owner's igloos only when
// owner is set, inside within when it is set.
func (e *Exporter) files(ctx context.Context, sel Selection, owner string, within Within) ([]file, error) {
	var files []file
	if len(sel.Settings) > 0 {
		f, err := e.settingFiles(ctx, sel.Settings)
		if err != nil {
			return nil, err
		}
		files = append(files, f...)
	}
	if slices.Contains(sel.Kinds, "policies") {
		f, err := e.policyFiles(ctx, sel.PolicyVersions == "all", "")
		if err != nil {
			return nil, err
		}
		files = append(files, f...)
	}
	if slices.ContainsFunc(sel.Kinds, func(k string) bool { return k != "policies" }) {
		r, err := e.refs(ctx)
		if err != nil {
			return nil, err
		}
		r.within, r.owner = within, owner
		for _, k := range sel.Kinds {
			var f []file
			switch k {
			case "groups":
				f, err = e.groupFiles(ctx, r, sel.GroupMembers, "")
			case "roles":
				f, err = e.roleFiles(ctx, r, "")
			case "role_assignments":
				f, err = e.assignmentFiles(ctx, r, "")
			case "igloos":
				f, err = e.iglooFiles(ctx, r, "")
			case "pending_users":
				f, err = e.pendingFiles(ctx, r, "")
			case "tutorials":
				f, err = e.tutorialFiles(ctx, "")
			case "projects":
				f, err = e.projectFiles(ctx, r)
			case "repo_templates":
				if f, err = e.catalogueFiles(ctx, k, r, ""); err == nil && sel.StarterPacks {
					var packs []file
					packs, err = e.starterPackFiles(ctx)
					f = append(f, packs...)
				}
			case "barriers":
				f, err = e.barrierFiles(ctx, r)
			case "overrides":
				f, err = e.overrideFiles(ctx, r)
			case "status_components":
				f, err = e.statusFiles(ctx)
			case "usage_rates":
				f, err = e.rateFiles(ctx)
			case "policies":
			default:
				f, err = e.catalogueFiles(ctx, k, r, "")
			}
			if err != nil {
				return nil, err
			}
			files = append(files, f...)
		}
	}
	return files, nil
}

func check(sel Selection) (Selection, error) {
	if slices.Contains(sel.Settings, "all") {
		sel.Settings = []string{"all"}
	}
	for _, c := range sel.Settings {
		if _, ok := registry.CategoryByID(c); !ok && c != "all" {
			return sel, &Problem{fmt.Sprintf("There is no settings category %q.", c)}
		}
	}
	for _, k := range sel.Kinds {
		if !slices.Contains(Kinds, k) {
			return sel, &Problem{fmt.Sprintf("There is no object type %q to export.", k)}
		}
	}
	switch {
	case !slices.Contains(sel.Kinds, "policies"):
		sel.PolicyVersions = ""
	case sel.PolicyVersions == "":
		sel.PolicyVersions = "current"
	case sel.PolicyVersions != "current" && sel.PolicyVersions != "all":
		return sel, &Problem{"Policy versions are current or all."}
	}
	if !slices.Contains(sel.Kinds, "groups") {
		sel.GroupMembers = false
	}
	if len(sel.Settings) == 0 && len(sel.Kinds) == 0 {
		return sel, &Problem{"Choose something to export."}
	}
	return sel, nil
}

// settingsFile is one category's settings.
type settingsFile struct {
	Category string         `json:"category" yaml:"category"`
	Name     string         `json:"name" yaml:"name"`
	Settings map[string]any `json:"settings" yaml:"settings"`
	// Ceilings are the global ceilings in force (spec §5.2). Always written,
	// so that nil means a bundle made before they travelled.
	Ceilings map[string]any `json:"ceilings" yaml:"ceilings"`
}

// settingFiles writes every global setting of the categories, with the value
// in force; a sensitive one as Redacted.
func (e *Exporter) settingFiles(ctx context.Context, categories []string) ([]file, error) {
	values, err := e.Settings.Values(ctx, "")
	if err != nil {
		return nil, err
	}
	byCategory := map[string]*settingsFile{}
	var out []file
	for _, v := range values {
		def, _ := registry.Lookup(v.Key)
		if categories[0] != "all" && !slices.Contains(categories, def.Category) {
			continue
		}
		f := byCategory[def.Category]
		if f == nil {
			c, _ := registry.CategoryByID(def.Category)
			f = &settingsFile{Category: c.ID, Name: c.Name, Settings: map[string]any{}, Ceilings: map[string]any{}}
			byCategory[def.Category] = f
			out = append(out, file{kind: "settings", path: fmt.Sprintf("settings/%02d-%s", c.Order, Slug(c.Name)), object: f})
		}
		if v.Ceiling != nil && !def.Sensitive {
			var ceiling any
			if err := json.Unmarshal(v.Ceiling, &ceiling); err != nil {
				return nil, fmt.Errorf("configio: ceiling %s: %w", v.Key, err)
			}
			f.Ceilings[v.Key] = ceiling
		}
		if def.Sensitive {
			f.Settings[v.Key] = Redacted
			continue
		}
		var value any
		if err := json.Unmarshal(v.Value, &value); err != nil {
			return nil, fmt.Errorf("configio: setting %s: %w", v.Key, err)
		}
		f.Settings[v.Key] = value
	}
	return out, nil
}

// policyFile is one policy, referred to by its slug.
type policyFile struct {
	Slug        string          `json:"slug" yaml:"slug"`
	Name        string          `json:"name" yaml:"name"`
	Description string          `json:"description,omitempty" yaml:"description,omitempty"`
	Kind        string          `json:"kind" yaml:"kind"`
	Builtin     bool            `json:"builtin,omitempty" yaml:"builtin,omitempty"`
	Version     int             `json:"version" yaml:"version"`
	Fields      map[string]any  `json:"fields" yaml:"fields"`
	Versions    []policyVersion `json:"versions,omitempty" yaml:"versions,omitempty"`
}

// policyVersion is an earlier state of a policy, from its history (§13.2).
type policyVersion struct {
	Version         int            `json:"version" yaml:"version"`
	AppliedAt       time.Time      `json:"applied_at" yaml:"applied_at"`
	AppliedBy       string         `json:"applied_by,omitempty" yaml:"applied_by,omitempty"`
	ChangeRequestID string         `json:"change_request_id,omitempty" yaml:"change_request_id,omitempty"`
	Deleted         bool           `json:"deleted,omitempty" yaml:"deleted,omitempty"`
	Name            string         `json:"name,omitempty" yaml:"name,omitempty"`
	Fields          map[string]any `json:"fields,omitempty" yaml:"fields,omitempty"`
}

// policyFiles writes every policy, or only the one with id only.
func (e *Exporter) policyFiles(ctx context.Context, history bool, only string) ([]file, error) {
	list, err := e.Policies.List(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(list))
	for i, p := range list {
		names[i] = p.Name
	}
	slugs := e.slugs("policies", names)
	out := make([]file, 0, len(list))
	for i, p := range list {
		if only != "" && p.ID != only {
			continue
		}
		f := &policyFile{Slug: slugs[i], Name: p.Name, Description: p.Description, Kind: string(p.Kind), Builtin: p.Builtin,
			Version: p.Version, Fields: map[string]any{}}
		for key, raw := range p.Fields {
			f.Fields[key] = masked(key, raw)
		}
		if history {
			if f.Versions, err = e.policyVersions(ctx, p.ID); err != nil {
				return nil, err
			}
		}
		out = append(out, file{kind: "policies", path: "policies/" + f.Slug, object: f})
	}
	return out, nil
}

func (e *Exporter) policyVersions(ctx context.Context, id string) ([]policyVersion, error) {
	list, err := e.Versions.History(ctx, "policy", id)
	if err != nil {
		return nil, err
	}
	out := make([]policyVersion, 0, len(list))
	for _, h := range list {
		v, err := e.Versions.VersionOf(ctx, "policy", id, h.Number)
		if errors.Is(err, changes.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		pv := policyVersion{Version: v.Number, AppliedAt: v.AppliedAt.UTC(), AppliedBy: v.AppliedBy, ChangeRequestID: v.ChangeRequestID, Deleted: v.Deleted}
		var kept struct {
			Name   string                     `json:"name"`
			Fields map[string]json.RawMessage `json:"fields"`
		}
		if v.JSON != nil && json.Unmarshal(v.JSON, &kept) == nil {
			pv.Name, pv.Fields = kept.Name, map[string]any{}
			for key, raw := range kept.Fields {
				pv.Fields[key] = masked(key, raw)
			}
		}
		out = append(out, pv)
	}
	return out, nil
}

// masked is a setting's value as an export shows it: Redacted when the
// setting is sensitive.
func masked(key string, raw json.RawMessage) any {
	if def, ok := registry.Lookup(key); ok && def.Sensitive {
		return Redacted
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return Redacted // not JSON: never guess, never leak
	}
	return v
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slug is a name as a bundle refers to it: lower case, words joined by
// dashes, "&" spelled "and".
func Slug(name string) string {
	s := strings.Trim(nonSlug.ReplaceAllString(strings.ReplaceAll(strings.ToLower(name), "&", " and "), "-"), "-")
	if s == "" {
		return "unnamed"
	}
	return s
}

// Slugs gives each name its slug, adding -2, -3 … where two names share
// one, in the order given.
func Slugs(names []string) []string { return slugsBeside(nil, names) }

// slugs are the slugs of this Iglu's policies, groups or roles, beside those
// of the bundle it is compared with, if any.
func (e *Exporter) slugs(kind string, names []string) []string {
	return slugsBeside(e.bundled[kind], names)
}

// beside is e as it is compared with a bundle: an object of this Iglu that
// the bundle holds goes by the bundle's slug, and no other object does. A
// slug depends on what else there was, so "c" may be "C#" in the bundle and
// "C++" here.
func (e *Exporter) beside(objects []object) *Exporter {
	out := *e
	out.bundled = map[string]map[string]string{"policies": {}, "groups": {}, "roles": {}}
	for _, o := range objects {
		if m := out.bundled[o.kind]; m != nil {
			m[slugOf(o.path)] = nameOf(o)
		}
	}
	return &out
}

// slugsBeside is Slugs beside a bundle's slug → name. An object with a name
// from the bundle has its slug. A slug that its own name in the bundle gives
// is no other object's; one that it does not give is an object renamed in
// its file.
func slugsBeside(bundled map[string]string, names []string) []string {
	used := map[string]bool{}
	out := make([]string, len(names))
	for slug, name := range bundled {
		i := slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, name) })
		if i >= 0 {
			out[i] = slug
		}
		rest, own := strings.CutPrefix(slug, Slug(name))
		used[slug] = i >= 0 || own && numbered.MatchString(rest)
	}
	for i, n := range names {
		if out[i] == "" {
			out[i] = next(used, n)
		}
	}
	return out
}

// numbered is what next adds to a slug.
var numbered = regexp.MustCompile(`^(-[0-9]+)?$`)

// next is name's slug, with -2, -3 … when used holds it already; it adds it to used.
func next(used map[string]bool, name string) string {
	base := Slug(name)
	s := base
	for k := 2; used[s]; k++ {
		s = fmt.Sprintf("%s-%d", base, k)
	}
	used[s] = true
	return s
}

// Record keeps a bundle made in config_exports (spec §13.4): its selection,
// the scope it was cut to, its SHA-256, who made it and, for a backup, where
// it went. by is empty for one Iglu made itself.
func (e *Exporter) Record(ctx context.Context, m Manifest, scope any, sha256, by, path string) error {
	sel, err := json.Marshal(m.Selection)
	if err != nil {
		return err
	}
	sc, err := json.Marshal(scope)
	if err != nil {
		return err
	}
	var who pgtype.UUID
	if by != "" {
		if err := who.Scan(by); err != nil {
			return fmt.Errorf("configio: record: %w", err)
		}
	}
	if err := store.New(e.Pool).InsertConfigExport(ctx, store.InsertConfigExportParams{SelectionJson: sel, ScopeJson: sc, Sha256: sha256,
		CreatedBy: who, Path: path}); err != nil {
		return fmt.Errorf("configio: record: %w", err)
	}
	return nil
}
