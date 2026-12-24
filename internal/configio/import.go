package configio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/ticketing"
)

// folders maps a bundle's folders to the kind of object each file holds.
var folders = map[string]string{"settings": "settings", "policies": "policies", "groups": "groups", "roles": "roles",
	"role-assignments": "role_assignments", "egress-sets": "egress_sets", "package-registries": "package_registries",
	"package-profiles": "package_profiles", "ca-bundles": "ca_bundles", "secrets": "secrets", "data-sources": "data_sources", "code-quality-profiles": "code_quality_profiles", "dlp-patterns": "dlp_patterns", "anomaly-rules": "anomaly_rules", "naming-rules": "naming_rules", "branch-protection-profiles": "branch_protection_profiles", "repo-locations": "repo_locations", "repo-templates": "repo_templates", "ai-providers": "ai_providers", "templates": "templates", "runtimes": "runtimes",
	"access-reviews": "access_reviews", "pending-users": "pending_users", "igloos": "igloos", "presets": "presets",
	"tutorials": "tutorials", "tutorial-images": "tutorial_images", "projects": "projects",
	"status-components":      "status_components",
	"repo-template-archives": "repo_template_archives",
	"barriers":               "barriers", "overrides": "overrides", "usage-rates": "usage_rates",
	"ticket-integrations": "ticket_integrations", "ticket-mappings": "ticket_mappings"}

// kept are the kinds mirror mode never deletes (a tutorial image is named
// by its hash and harmless to keep): settings always have a
// value, templates are built images, access reviews are records once
// created, an invitation is revoked only by hand, and igloos carry disks
// (spec §13.4: imports never touch igloo disks). Repository templates hold
// the built-in starters, which cannot be removed, and rates in force are never
// taken back (spec §14.3). A ticketing connection holds tickets, and is
// turned off instead.
var kept = []string{"settings", "code_quality_profiles", "repo_templates", "ai_providers", "dlp_patterns", "templates", "runtimes", "access_reviews", "pending_users", "igloos", "presets", "tutorial_images", "projects", "repo_template_archives", "barriers", "usage_rates", "ticket_integrations", "ticket_mappings"}

// Signature says whether a bundle can be trusted: "trusted" is signed by one
// of Iglu's own keys, "foreign" by a key Iglu does not hold, and "unsigned"
// has no signature that matches its manifest.
type Signature struct {
	Status string `json:"status"`
	KeyID  string `json:"key_id,omitempty"`
}

// ObjectDiff is one object of a bundle against what Iglu holds now. Action
// is create, update, unchanged, or delete (only with mirror mode).
type ObjectDiff struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Action string `json:"action"`
	// Changes is what a create or an update sets, for whoever approves the
	// import; the dry run's answer and its record leave it out.
	Changes []FieldChange `json:"-"`
}

// FieldChange is one field of an object, by its dotted path, before and
// after an import. A sensitive setting's value is masked.
type FieldChange struct {
	Field string `json:"field"`
	From  any    `json:"from,omitempty"`
	To    any    `json:"to,omitempty"`
}

// Mapping is an external reference Iglu cannot find: a person by UPN, an
// Entra group ("microsoft"), a GitHub team ("github") or a group of the OpenID
// Connect provider ("oidc"), for which the admin
// chooses a replacement on import; or a Key Vault secret ("key_vault") or
// Proxmox storage ("storage") name nothing here uses yet, which is kept as
// written unless the admin replaces it.
type Mapping struct {
	Type   string   `json:"type"`
	Ref    string   `json:"ref"`
	UsedBy []string `json:"used_by"`
}

// Validation is what a dry run found in a bundle (spec §13.4 steps 2 to 4).
// Problems stop the import; warnings need the admin to read them.
type Validation struct {
	ID        string       `json:"id,omitempty"`
	Signature Signature    `json:"signature"`
	Manifest  Manifest     `json:"manifest"`
	Problems  []string     `json:"problems"`
	Warnings  []string     `json:"warnings"`
	Objects   []ObjectDiff `json:"objects"`
	Mappings  []Mapping    `json:"mappings"`
	// Redacted are sensitive settings the bundle could not carry; the admin
	// fills them in or they keep their value here.
	Redacted []string `json:"redacted"`
}

// object is one file of a bundle, read into its type.
type object struct {
	kind, path string // path without its extension
	value      any
	generic    any // the same file as plain maps, for the diff
}

// Validate reads a bundle without changing anything: its signature, schema
// version and files, the references between objects and to people and
// provider groups, and a diff per object against Iglu's configuration now.
// It keeps the bundle and its findings in config_imports, so the import that
// follows names them by ID.
func (e *Exporter) Validate(ctx context.Context, bundle []byte, by string) (Validation, error) {
	v, _, err := e.Inspect(ctx, bundle)
	if err != nil || v.Manifest.SchemaVersion != SchemaVersion {
		return v, err // nothing to keep: such a bundle cannot be imported
	}
	manifest, err := json.Marshal(v.Manifest)
	if err != nil {
		return v, err
	}
	found, err := json.Marshal(v)
	if err != nil {
		return v, err
	}
	var who pgtype.UUID
	if by != "" {
		if err := who.Scan(by); err != nil {
			return v, fmt.Errorf("configio: validate: %w", err)
		}
	}
	id, err := store.New(e.Pool).InsertConfigImport(ctx, store.InsertConfigImportParams{Bundle: bundle, ManifestJson: manifest, DiffJson: found, CreatedBy: who})
	if err != nil {
		return v, fmt.Errorf("configio: validate: %w", err)
	}
	v.ID = id.String()
	return v, nil
}

// signedByVaultKey reports whether public is the key named by
// configio.signing_key_ref, which this Iglu may not have used yet. Without a name
// it asks for no key, since Current would make one. A vault that cannot be
// read leaves the bundle foreign.
func (e *Exporter) signedByVaultKey(ctx context.Context, public string) bool {
	if e.Keys == nil || e.Keys.Ref == nil || e.Keys.Ref() == "" {
		return false
	}
	key, err := e.Keys.Current(ctx)
	if err != nil {
		slog.WarnContext(ctx, "signing key not read", "event", "configio.signing_key_failed", "error", err.Error())
		return false
	}
	return public == base64.StdEncoding.EncodeToString(key.Public)
}

// Inspect is Validate without keeping anything: the findings, and the
// bundle's objects read into their types when it has no problems.
func (e *Exporter) Inspect(ctx context.Context, bundle []byte) (Validation, []Object, error) {
	v := Validation{Signature: Signature{Status: "unsigned"}, Problems: []string{}, Warnings: []string{}, Objects: []ObjectDiff{}, Mappings: []Mapping{},
		Redacted: []string{}}
	m, files, signed, err := Read(bundle)
	if err != nil {
		v.Problems = append(v.Problems, strings.TrimPrefix(err.Error(), "configio: "))
		return v, nil, nil
	}
	v.Manifest = m
	if signed {
		v.Signature = Signature{Status: "foreign", KeyID: m.Signature.KeyID}
		known, err := store.New(e.Pool).SigningKeyKnown(ctx, m.Signature.KeyID)
		if err != nil {
			return v, nil, fmt.Errorf("configio: signing key: %w", err)
		}
		if known || e.signedByVaultKey(ctx, m.Signature.PublicKey) {
			v.Signature.Status = "trusted"
		}
	}
	switch v.Signature.Status {
	case "foreign":
		v.Warnings = append(v.Warnings, "This bundle is signed by a key this Iglu does not hold. Import it only if you know where it came from.")
	case "unsigned":
		v.Warnings = append(v.Warnings, "This bundle is not signed, or its signature does not match. Import it only if you know where it came from.")
	}
	if m.SchemaVersion != SchemaVersion {
		v.Problems = append(v.Problems, fmt.Sprintf("The bundle uses schema version %d; this Iglu reads version %d.", m.SchemaVersion, SchemaVersion))
		return v, nil, nil
	}
	objects, problems := decode(m, files)
	v.Problems = append(v.Problems, problems...)
	if len(problems) > 0 {
		return v, nil, nil
	}
	e = e.beside(objects)
	if err := e.check(ctx, &v, objects); err != nil {
		return v, nil, err
	}
	if err := e.diff(ctx, &v, m, objects); err != nil {
		return v, nil, err
	}
	if len(v.Problems) > 0 {
		return v, nil, nil
	}
	out := make([]Object, len(objects))
	for i, o := range objects {
		out[i] = Object{Kind: o.kind, Path: o.path, Value: o.value}
	}
	return v, out, nil
}

// Bundle is a kept import's bundle and its status: validated, proposed or
// applied. ErrNoObject when there is none.
func (e *Exporter) Bundle(ctx context.Context, id string) ([]byte, string, error) {
	var key pgtype.UUID
	if err := key.Scan(id); err != nil {
		return nil, "", ErrNoObject
	}
	row, err := store.New(e.Pool).ConfigImport(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", ErrNoObject
	}
	if err != nil {
		return nil, "", fmt.Errorf("configio: import: %w", err)
	}
	return row.Bundle, row.Status, nil
}

// Object is one object of a bundle, read into its type: *SettingsFile,
// *PolicyFile, *GroupFile, *RoleFile, *AssignmentsFile and so on.
type Object struct {
	Kind, Path string
	Value      any
}

// The types of a bundle's files, for the import that applies them.

// SettingsFile is a bundle's settingsFile.
type SettingsFile = settingsFile

// PolicyFile is a bundle's policyFile.
type PolicyFile = policyFile

// GroupFile is a bundle's groupFile.
type GroupFile = groupFile

// GroupLink is a bundle's groupLink.
type GroupLink = groupLink

// RoleFile is a bundle's roleFile.
type RoleFile = roleFile

// AssignmentsFile is a bundle's assignmentsFile.
type AssignmentsFile = assignmentsFile

// AssignmentEntry is a bundle's assignment.
type AssignmentEntry = assignment

// EgressSetFile is a bundle's egressSetFile.
type EgressSetFile = egressSetFile

// RegistryFile is a bundle's registryFile.
type RegistryFile = registryFile

// ProfileFile is a bundle's profileFile.
type ProfileFile = profileFile

// CodeQualityFile is a bundle's codeQualityFile.
type CodeQualityFile = codeQualityFile

// AIProviderFile is a bundle's aiProviderFile.
type AIProviderFile = aiProviderFile

// DLPPatternFile is a bundle's dlpPatternFile.
type DLPPatternFile = dlpPatternFile

// AnomalyRuleFile is a bundle's anomalyRuleFile.
type AnomalyRuleFile = anomalyRuleFile

// CABundleFile is a bundle's caBundleFile.
type CABundleFile = caBundleFile

// SecretFile is a bundle's secretFile.
type SecretFile = secretFile

// DataSourceFile is a bundle's dataSourceFile.
type DataSourceFile = dataSourceFile

// IglooData is a bundle's iglooData.
type IglooData = iglooData

// TemplateFile is a bundle's templateFile.
type TemplateFile = templateFile

// RuntimesFile is a bundle's runtimesFile.
type RuntimesFile = runtimesFile

// AccessReviewFile is a bundle's accessReviewFile.
type AccessReviewFile = accessReviewFile

// IglooFile is a bundle's or settings file's iglooFile.
type IglooFile = iglooFile

// PresetFile is a bundle's presetFile.
type PresetFile = presetFile

// TutorialFile is a bundle's tutorialFile.
type TutorialFile = tutorialFile

// TutorialImageFile is a bundle's tutorialImageFile.
type TutorialImageFile = tutorialImageFile

// IDs are the ids of the objects the bundle checked in v names by slug, by
// kind and slug (policies, groups, roles), and people's ids by UPN in lower
// case.
func (e *Exporter) IDs(ctx context.Context, v Validation) (map[string]map[string]string, error) {
	objects := make([]object, len(v.Objects))
	for i, o := range v.Objects {
		objects[i] = object{kind: o.Kind, path: o.Path, generic: map[string]any{"name": o.Name}}
	}
	r, err := e.beside(objects).refs(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{"policies": {}, "groups": {}, "roles": {}, "user": {}}
	for kind, m := range map[string]map[string]string{"policies": r.policies, "groups": r.groups, "roles": r.roles} {
		for id, slug := range m {
			out[kind][slug] = id
		}
	}
	for id, upn := range r.people {
		out["user"][strings.ToLower(upn)] = id
	}
	return out, nil
}

// newObject gives a fresh value of the type a kind's files hold.
func newObject(kind string) any {
	switch kind {
	case "settings":
		return &settingsFile{}
	case "policies":
		return &policyFile{}
	case "groups":
		return &groupFile{}
	case "roles":
		return &roleFile{}
	case "role_assignments":
		return &assignmentsFile{}
	case "egress_sets":
		return &egressSetFile{}
	case "package_registries":
		return &registryFile{}
	case "package_profiles":
		return &profileFile{}
	case "ca_bundles":
		return &caBundleFile{}
	case "code_quality_profiles":
		return &codeQualityFile{}
	case "naming_rules":
		return &namingRuleFile{}
	case "branch_protection_profiles":
		return &protectionFile{}
	case "repo_locations":
		return &repoLocationFile{}
	case "repo_templates":
		return &repoTemplateFile{}
	case "ai_providers":
		return &aiProviderFile{}
	case "dlp_patterns":
		return &dlpPatternFile{}
	case "anomaly_rules":
		return &anomalyRuleFile{}
	case "secrets":
		return &secretFile{}
	case "data_sources":
		return &dataSourceFile{}
	case "templates":
		return &templateFile{}
	case "runtimes":
		return &runtimesFile{}
	case "access_reviews":
		return &accessReviewFile{}
	case "pending_users":
		return &pendingFile{}
	case "igloos":
		return &iglooFile{}
	case "presets":
		return &presetFile{}
	case "tutorials":
		return &tutorialFile{}
	case "projects":
		return &projectFile{}
	case "status_components":
		return &statusFile{}
	case "barriers":
		return &barrierFile{}
	case "overrides":
		return &overrideFile{}
	case "usage_rates":
		return &ratesFile{}
	case "ticket_integrations":
		return &TicketIntegrationFile{}
	case "ticket_mappings":
		return &TicketMappingFile{}
	case "repo_template_archives":
		return &starterPackFile{}
	case "tutorial_images":
		return &tutorialImageFile{}
	}
	return nil
}

// decode reads every file of a bundle into its type, refusing unknown
// folders and fields, so nothing in a bundle is silently ignored.
func decode(m Manifest, files map[string][]byte) ([]object, []string) {
	var out []object
	var problems []string
	ext := "." + m.Format
	for _, f := range m.Files {
		name := strings.TrimSuffix(f.Path, ext)
		kind := folders[strings.SplitN(name, "/", 2)[0]]
		if kind == "" || name == f.Path || !strings.Contains(name, "/") {
			problems = append(problems, fmt.Sprintf("%s is not a file this Iglu knows how to import.", f.Path))
			continue
		}
		if !selected(m.Selection, kind) {
			problems = append(problems, fmt.Sprintf("%s is not part of what the manifest says the bundle holds.", f.Path))
			continue
		}
		o := object{kind: kind, path: name, value: newObject(kind)}
		body := files[f.Path]
		var err error
		if m.Format == "json" {
			d := json.NewDecoder(bytes.NewReader(body))
			d.DisallowUnknownFields()
			if err = d.Decode(o.value); err == nil {
				err = json.Unmarshal(body, &o.generic)
			}
		} else {
			d := yaml.NewDecoder(bytes.NewReader(body))
			d.KnownFields(true)
			if err = d.Decode(o.value); err == nil {
				err = yaml.Unmarshal(body, &o.generic)
			}
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s could not be read: %v", f.Path, err))
			continue
		}
		out = append(out, o)
	}
	return out, problems
}

// selected says whether a selection holds a kind of file.
func selected(sel Selection, kind string) bool {
	switch kind {
	case "settings":
		return len(sel.Settings) > 0
	case "presets":
		kind = "igloos"
	case "tutorial_images":
		kind = "tutorials"
	case "repo_template_archives":
		kind = "repo_templates"
	}
	return slices.Contains(sel.Kinds, kind)
}

// reference is one object naming another, by slug or by an external name.
type reference struct{ kind, ref string }

// references lists what an object names: other objects by slug or id, and
// people ("user") and provider groups ("microsoft", "github", "oidc") as they are.
func references(o object) []reference {
	var out []reference
	add := func(kind string, refs ...string) {
		for _, r := range refs {
			if r != "" {
				out = append(out, reference{kind, r})
			}
		}
	}
	switch f := o.value.(type) {
	case *groupFile:
		add("user", f.Owners...)
		add("groups", f.Parents...)
		add("policies", f.Policies...)
		for _, l := range f.ExternalLinks {
			add(l.Provider, l.Ref)
		}
		for _, m := range f.Members {
			add("user", m.UPN)
		}
	case *roleFile:
		add("roles", f.Parents...)
	case *assignmentsFile:
		add("roles", f.Role)
		for _, a := range f.Assignments {
			add("user", a.User)
			add("groups", a.Group)
			add("microsoft", a.EntraGroup)
			add("oidc", a.OIDCGroup)
			add("groups", a.Scope.Groups...)
		}
	case *egressSetFile:
		add("user", f.Owner)
	case *registryFile:
		add("ca_bundles", f.CABundle)
	case *TicketMappingFile:
		add("ticket_integrations", f.Connection)
	case *profileFile:
		for _, eco := range slices.Sorted(maps.Keys(f.Entries)) {
			add("package_registries", f.Entries[eco]...)
		}
	case *secretFile:
		add("user", f.Owner)
	case *dataSourceFile:
		add("user", f.Owners...)
		add("groups", f.Steward, f.BarrierSide)
		if b, _ := f.Config["ca_bundle"].(string); b != "" {
			add("ca_bundles", b)
		}
	case *pendingFile:
		for _, g := range f.Groups {
			add("groups", g.Group)
		}
		for _, role := range f.Roles {
			add("roles", role.Role)
			add("groups", role.Scope.Groups...)
		}
	case *accessReviewFile:
		add("groups", f.Groups...)
		add("user", f.Reviewers...)
	case *iglooFile:
		add("user", f.Owner)
		add("templates", f.Template)
		if f.Network != nil {
			add("egress_sets", f.Network.EgressSets...)
		}
		if f.Packages != nil {
			add("package_profiles", f.Packages.Profiles...)
		}
		add("secrets", f.Secrets...)
		for _, d := range f.Data {
			add("data_sources", d.Source)
		}
	case *barrierFile:
		add("user", f.Owner)
		add("groups", f.SideA...)
		add("groups", f.SideB...)
	case *overrideFile:
		add("user", f.User)
	case *anomalyRuleFile:
		add("groups", f.Scope...)
		add("groups", f.Exempt...)
		add("dlp_patterns", f.Condition.Patterns...)
	case *projectFile:
		add("user", f.Owner)
		add("user", f.Collaborators...)
		add("groups", f.Group)
	case *presetFile:
		add("user", f.Owner)
		add("templates", f.Template)
	case *tutorialFile:
		t, _ := f.Tutorial()
		add("tutorials", t.Prerequisites...)
		add("tutorial_images", t.Images()...)
	}
	return out
}

// NamesOnly are the mapping types that need no choice: the name is kept as
// written when none is made.
var NamesOnly = []string{"key_vault", "storage"}

// storageSettings hold the name of a Proxmox storage.
var storageSettings = []string{"cluster.pve_storage", "backup.storage", "saving.archive_storage", "igloos.export_storage"}

// MapNames gives every Key Vault secret and Proxmox storage name an
// object's file holds to replace, and writes back what it answers.
func MapNames(value any, replace func(kind, name string) string) {
	secret := func(name *string) {
		if *name != "" {
			*name = replace("key_vault", *name)
		}
	}
	switch f := value.(type) {
	case *registryFile:
		secret(&f.SecretName)
	case *secretFile:
		secret(&f.VaultName)
	case *TicketIntegrationFile:
		secret(&f.SecretRef)
		secret(&f.WebhookSecretRef)
	case *dataSourceFile:
		secret(&f.Secrets.Read)
		secret(&f.Secrets.ReadWrite)
	case *settingsFile:
		for _, key := range slices.Sorted(maps.Keys(f.Settings)) {
			name, _ := f.Settings[key].(string)
			def, _ := registry.Lookup(key)
			switch {
			case name == "" || name == Redacted:
			case def.Type == registry.TypeSecretRef:
				f.Settings[key] = replace("key_vault", name)
			case slices.Contains(storageSettings, key):
				f.Settings[key] = replace("storage", name)
			}
		}
	}
}

// namesHere are the Key Vault and storage names this Iglu's configuration
// uses now.
func (e *Exporter) namesHere(ctx context.Context) (map[reference]bool, error) {
	files, err := e.files(ctx, Selection{Settings: []string{"all"}, Kinds: []string{"secrets", "package_registries", "data_sources", "ticket_integrations"}}, "", nil)
	if err != nil {
		return nil, err
	}
	names := map[reference]bool{}
	for _, f := range files {
		MapNames(f.object, func(kind, name string) string {
			names[reference{kind, name}] = true
			return name
		})
	}
	return names, nil
}

// slugOf is the slug or id a file names its object by: the last part of its path.
func slugOf(p string) string { return path.Base(p) }

// check finds broken references, unknown settings and permissions, and
// external references to map.
func (e *Exporter) check(ctx context.Context, v *Validation, objects []object) error {
	have, err := e.current(ctx)
	if err != nil {
		return err
	}
	builtins, err := learning.Builtins()
	if err != nil {
		return err
	}
	have["tutorials"] = map[string]bool{}
	for id := range builtins {
		have["tutorials"][id] = true // a prerequisite can be a built-in
	}
	if err := e.imagesHeld(ctx, have, objects); err != nil {
		return err
	}
	for _, o := range objects {
		if have[o.kind] == nil {
			have[o.kind] = map[string]bool{}
		}
		have[o.kind][slugOf(o.path)] = true
		if own := ownName(o); own != "" && own != slugOf(o.path) {
			// The import goes by the name inside, the diff by the file's.
			v.Problems = append(v.Problems, fmt.Sprintf("%s names itself %q inside, so its file name does not say what it changes.", o.path, own))
		}
	}
	r, err := e.refs(ctx)
	if err != nil {
		return err
	}
	people := map[string]bool{}
	for _, upn := range r.people {
		people[strings.ToLower(upn)] = true
	}
	seen, err := store.New(e.Pool).KnownExternalGroups(ctx)
	if err != nil {
		return fmt.Errorf("configio: external groups: %w", err)
	}
	external := map[reference]bool{}
	for _, g := range seen {
		external[reference{g.Provider, g.Ref}] = true
	}
	known, err := e.namesHere(ctx)
	if err != nil {
		return err
	}
	connections, err := ticketing.New(e.Pool, "", nil).Connections(ctx)
	if err != nil {
		return err
	}
	mappings := map[reference]*Mapping{}
	var order []reference
	use := func(key reference, as, path string) {
		mp := mappings[key]
		if mp == nil {
			mp = &Mapping{Type: key.kind, Ref: as}
			mappings[key] = mp
			order = append(order, key)
		}
		if !slices.Contains(mp.UsedBy, path) {
			mp.UsedBy = append(mp.UsedBy, path)
		}
	}
	var built map[string]bool // template + "\x00" + version Iglu has built
	for _, o := range objects {
		for _, ref := range references(o) {
			switch ref.kind {
			case "user", "microsoft", "github", "oidc":
				key := ref
				if ref.kind == "user" {
					key.ref = strings.ToLower(ref.ref)
					if people[key.ref] {
						continue
					}
				} else if external[ref] {
					continue
				}
				use(key, ref.ref, o.path)
			default:
				if !have[ref.kind][ref.ref] {
					v.Problems = append(v.Problems, fmt.Sprintf("%s refers to %s %q, which is neither in the bundle nor in this Iglu.",
						o.path, strings.ReplaceAll(ref.kind, "_", " "), ref.ref))
				}
			}
		}
		MapNames(o.value, func(kind, name string) string {
			if key := (reference{kind, name}); !known[key] {
				use(key, name, o.path)
			}
			return name
		})
		switch f := o.value.(type) {
		case *settingsFile:
			for _, key := range slices.Sorted(maps.Keys(f.Ceilings)) {
				if def, ok := registry.Lookup(key); !ok || !def.HasCeiling() {
					v.Problems = append(v.Problems, fmt.Sprintf("%s holds a ceiling for %s, which this Iglu cannot cap.", o.path, key))
				}
			}
			for _, key := range slices.Sorted(maps.Keys(f.Settings)) {
				def, ok := registry.Lookup(key)
				switch {
				case !ok:
					v.Problems = append(v.Problems, fmt.Sprintf("%s holds the setting %s, which this Iglu does not have.", o.path, key))
				case f.Settings[key] == Redacted:
					if def.Sensitive {
						v.Redacted = append(v.Redacted, key)
					}
				}
			}
		case *templateFile:
			if built == nil {
				rows, err := store.New(e.Pool).TemplateMetadata(ctx)
				if err != nil {
					return fmt.Errorf("configio: templates: %w", err)
				}
				built = map[string]bool{}
				for _, t := range rows {
					built[t.ID+"\x00"+t.Version] = true
				}
			}
			for _, tv := range f.Versions {
				if !built[f.ID+"\x00"+tv.Version] {
					v.Warnings = append(v.Warnings, fmt.Sprintf("%s: version %s is not built in this Iglu, so an import leaves its status alone.", o.path, tv.Version))
				}
			}
		case *runtimesFile:
			v.Warnings = append(v.Warnings, fmt.Sprintf("%s: an import adds only missing versions, unpublished and without their artifacts, and changes no status.", o.path))
		case *tutorialFile:
			if _, err := f.Tutorial(); err != nil {
				v.Problems = append(v.Problems, fmt.Sprintf("%s is not a tutorial this Iglu can publish: %v", o.path, err))
			}
		case *tutorialImageFile:
			if _, err := f.Image(slugOf(o.path)); err != nil {
				v.Problems = append(v.Problems, fmt.Sprintf("%s: %v", o.path, err))
			}
		case *TicketIntegrationFile:
			for _, c := range connections {
				if c.ID == f.ID && c.Provider != f.Provider {
					v.Problems = append(v.Problems, fmt.Sprintf("%s is for %s, and this Iglu's connection of that id is for %s.", o.path, f.Provider, c.Provider))
				}
			}
		case *roleFile:
			for _, p := range f.Permissions {
				if _, ok := roles.Lookup(roles.Permission(p)); !ok {
					v.Problems = append(v.Problems, fmt.Sprintf("%s grants the permission %s, which this Iglu does not have.", o.path, p))
				}
			}
		}
	}
	for _, k := range order {
		v.Mappings = append(v.Mappings, *mappings[k])
	}
	return nil
}

// current is the slug or id of every object Iglu holds now, by kind.
func (e *Exporter) current(ctx context.Context) (map[string]map[string]bool, error) {
	files, err := e.files(ctx, Selection{Kinds: slices.DeleteFunc(slices.Clone(Kinds), func(k string) bool { return k == "igloos" })}, "", nil)
	if err != nil {
		return nil, err
	}
	have := map[string]map[string]bool{}
	for _, f := range files {
		if have[f.kind] == nil {
			have[f.kind] = map[string]bool{}
		}
		have[f.kind][slugOf(f.path)] = true
	}
	return have, nil
}

// volatile are fields that differ between environments without being a
// change: a policy's version number and history are this Iglu's own.
var volatile = map[string][]string{"policies": {"version", "versions"}}

// diff compares each object with Iglu's configuration now. Objects Iglu has
// but the bundle lacks are listed as deletes, which only mirror mode
// applies; a scoped or personal bundle holds only part of a kind, so it
// lists none.
func (e *Exporter) diff(ctx context.Context, v *Validation, m Manifest, objects []object) error {
	sel, err := check(m.Selection)
	if err != nil {
		v.Problems = append(v.Problems, "The manifest's selection: "+strings.TrimPrefix(err.Error(), "configio: "))
		return nil
	}
	now, err := e.files(ctx, sel, sel.Owner, nil)
	if err != nil {
		return err
	}
	here := map[string]object{}
	for _, f := range now {
		var generic any
		b, err := encode("json", f.object)
		if err == nil {
			err = json.Unmarshal(b, &generic)
		}
		if err != nil {
			return fmt.Errorf("configio: %s: %w", f.path, err)
		}
		here[f.path] = object{kind: f.kind, path: f.path, generic: generic}
	}
	inBundle := map[string]bool{}
	for _, o := range objects {
		inBundle[o.path] = true
		d := ObjectDiff{Path: o.path, Kind: o.kind, Name: nameOf(o), Action: "create"}
		if h, ok := here[o.path]; ok {
			d.Action = "update"
			// A bundle made before ceilings travelled says nothing about them.
			if m, ok := o.generic.(map[string]any); ok && o.kind == "settings" && m["ceilings"] == nil {
				delete(h.generic.(map[string]any), "ceilings")
			}
			// Nor one made before quotas or budgets travelled about a group's.
			for _, k := range []string{"quotas", "budget"} {
				if m, ok := o.generic.(map[string]any); ok && o.kind == "groups" && m[k] == nil {
					delete(h.generic.(map[string]any), k)
				}
			}
			if same(o.kind, o.generic, h.generic) {
				d.Action = "unchanged"
			}
		}
		if d.Action != "unchanged" {
			d.Changes = fieldChanges(plain(o.kind, here[o.path].generic), plain(o.kind, o.generic))
		}
		v.Objects = append(v.Objects, d)
	}
	if m.Selection.Scoped || m.Selection.Owner != "" {
		return nil
	}
	for _, f := range now {
		if builtin, _ := here[f.path].generic.(map[string]any)["builtin"].(bool); !inBundle[f.path] && !slices.Contains(kept, f.kind) && !builtin {
			v.Objects = append(v.Objects, ObjectDiff{Path: f.path, Kind: f.kind, Name: nameOf(here[f.path]), Action: "delete"})
		}
	}
	return nil
}

// same compares two files as plain values, so YAML and JSON, key order and
// number types do not count, nor a kind's volatile fields.
func same(kind string, a, b any) bool {
	return reflect.DeepEqual(plain(kind, a), plain(kind, b))
}

func plain(kind string, v any) any {
	b, err := json.Marshal(normal(v))
	if err != nil {
		return v
	}
	var out any
	_ = json.Unmarshal(b, &out)
	if m, ok := out.(map[string]any); ok {
		for _, k := range volatile[kind] {
			delete(m, k)
		}
	}
	return out
}

// ownName is the slug or id an object's file gives inside, the role's for
// its assignments, or "" for a kind that has none.
func ownName(o object) string {
	m, _ := o.generic.(map[string]any)
	key := "slug"
	switch _, slug := m["slug"]; {
	case o.kind == "role_assignments":
		key = "role"
	case !slug:
		key = "id"
	}
	name, _ := m[key].(string)
	return name
}

// Hidden stands for a new value of a sensitive setting.
const Hidden = "a new value, not shown"

// fieldChanges lists the fields that differ, by dotted path. Lists compare
// whole, as in the change request's own view.
func fieldChanges(was, is any) []FieldChange {
	out := []FieldChange{}
	var walk func(field string, a, b any)
	walk = func(field string, a, b any) {
		x, old := a.(map[string]any)
		y, new := b.(map[string]any)
		if (old || a == nil) && (new || b == nil) && (old || new) {
			keys := map[string]bool{}
			for k := range x {
				keys[k] = true
			}
			for k := range y {
				keys[k] = true
			}
			for _, k := range slices.Sorted(maps.Keys(keys)) {
				name := strings.TrimPrefix(field+"."+k, ".")
				if def, ok := registry.Lookup(k); !ok || !def.Sensitive {
					walk(name, x[k], y[k])
				} else if y[k] != nil && y[k] != Redacted { // else the bundle does not carry it
					out = append(out, FieldChange{Field: name, To: Hidden})
				}
			}
			return
		}
		if reflect.DeepEqual(a, b) || a == nil && b == "" {
			return
		}
		out = append(out, FieldChange{Field: field, From: brief(a), To: brief(b)})
	}
	walk("", was, is)
	return out
}

// brief shortens a long value, such as an image, for reading; its hash still
// tells one from another.
func brief(v any) any {
	const longest = 4000
	text, ok := v.(string)
	if !ok {
		b, err := json.Marshal(v)
		if err != nil {
			return nil
		}
		text = string(b)
	}
	if len(text) <= longest {
		return v
	}
	return fmt.Sprintf("%s… (%d bytes, SHA-256 %x)", strings.ToValidUTF8(text[:200], ""), len(text), sha256.Sum256([]byte(text)))
}

// normal turns YAML's map[any]any, if any, into JSON's map[string]any.
func normal(v any) any {
	switch t := v.(type) {
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, x := range t {
			m[fmt.Sprint(k)] = normal(x)
		}
		return m
	case map[string]any:
		for k, x := range t {
			t[k] = normal(x)
		}
	case []any:
		for i, x := range t {
			t[i] = normal(x)
		}
	}
	return v
}

// nameOf is how the diff names an object: its name, a role's assignments
// by the role, else its slug.
func nameOf(o object) string {
	if m, ok := o.generic.(map[string]any); ok {
		for _, k := range []string{"name", "title", "role", "email"} {
			if s, ok := m[k].(string); ok && s != "" {
				return s
			}
		}
	}
	return slugOf(o.path)
}

// importKept is how long a dry run waits to be imported.
const importKept = 30 * 24 * time.Hour

// DropStaleImports removes the dry runs of over 30 days ago that neither
// wait for approval nor were applied, bundle included.
func (e *Exporter) DropStaleImports(ctx context.Context) error {
	before := pgtype.Timestamptz{Time: e.Now().Add(-importKept), Valid: true}
	if err := store.New(e.Pool).DeleteStaleConfigImports(ctx, before); err != nil {
		return fmt.Errorf("configio: drop old imports: %w", err)
	}
	return nil
}
