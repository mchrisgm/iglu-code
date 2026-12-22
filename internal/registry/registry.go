// Package registry is the one typed list of everything configurable in Iglu:
// global settings and policy fields alike (spec §5.7). Definitions live here in
// code; only values are stored. The reference docs, and later the admin forms'
// types, are generated from this package so they cannot drift.
package registry

import "slices"

//go:generate go run ./gen ../../docs/settings-reference.md ../../docs/policy-reference.md ../../README.md

// Type is the kind of value a setting holds.
type Type string

// The value types a setting can have (spec §5.7). Cron, naming-template and
// secret-reference values get their validators with the first setting that
// uses them; until then Validate rejects them.
const (
	TypeBool           Type = "bool"
	TypeInt            Type = "int"
	TypeNumber         Type = "number"
	TypeDuration       Type = "duration"
	TypeEnum           Type = "enum"
	TypeList           Type = "list"
	TypeObject         Type = "object"
	TypeString         Type = "string"
	TypeRegex          Type = "regex"
	TypeCIDR           Type = "cidr"
	TypeDomain         Type = "domain"
	TypeCron           Type = "cron"
	TypeNamingTemplate Type = "naming_template"
	TypeSecretRef      Type = "secret_ref"
)

// Scope is a level at which a setting can be given a value.
type Scope string

// The scopes of spec §5.7.
const (
	ScopeGlobal       Scope = "global"
	ScopePolicy       Scope = "policy"
	ScopeUserOverride Scope = "user_override"
	ScopeIgloo        Scope = "igloo"
)

// Merge is how values from several policies combine (spec §5.3).
type Merge string

// The merge rules of spec §5.7.
const (
	MergeOr              Merge = "or"
	MergeAnd             Merge = "and"
	MergeMax             Merge = "max"
	MergeMin             Merge = "min"
	MergeUnion           Merge = "union"
	MergeIntersect       Merge = "intersect"
	MergeMostPermissive  Merge = "most_permissive"
	MergeLeastPermissive Merge = "least_permissive"
	MergeStrictest       Merge = "strictest"
	// MergeFieldwise merges an object part by part, each by its own rule
	// (spec §5.3, "nested objects merge field by field").
	MergeFieldwise Merge = "fieldwise"
	// MergePreference is for a suggested value, such as the default app,
	// rather than a permission: a user override wins, and among policies the
	// one whose group is nearest the person (D-086).
	MergePreference Merge = "preference"
	// MergeRules keeps each policy's rules apart rather than combining them:
	// any rule whose conditions are met may be used, and restrict entries cap
	// every matching rule (spec §8.3). The parts of a rule have no merge.
	MergeRules Merge = "rules"
)

// Control says whether a setting is enforced outside the user's reach (hard)
// or is best-effort because the user controls their own container (advisory).
// The risk team's hard-versus-soft table is generated from it (spec §5.6).
type Control string

// The control levels of spec §5.6.
const (
	ControlHard     Control = "hard"
	ControlAdvisory Control = "advisory"
)

// Restart says what must restart before a changed value takes effect.
type Restart string

// The restart requirements of spec §5.7.
const (
	RestartNone   Restart = "none"
	RestartIgloo  Restart = "igloo"
	RestartServer Restart = "server"
)

// Definition declares one setting (spec §5.7, "Setting definitions").
type Definition struct {
	// Identity.
	Key      string // for example "igloos.max_running"
	Label    string
	Help     string
	DocsLink string

	// Value. Default is the Go value that marshals to the default JSON. Min and
	// Max bound int and number values, and duration values in seconds. Pattern
	// constrains string values; Elem is the element type of a list. Allowed
	// lists enum values in order: for a policy field, from least to most
	// permissive, or for a requirement (merge strictest) from least to most
	// strict, so a merge can compare them (spec §5.2). ZeroIsUnlimited marks a
	// number where 0 means no limit, such as a lifetime of 0 days, and
	// EmptyMeansAll a list where empty means every value, such as repo
	// patterns (an empty list then wins a union).
	Type    Type
	Default any
	Min     *float64
	Max     *float64
	Pattern string
	Allowed []string
	Elem    Type
	Unit    string

	ZeroIsUnlimited bool
	EmptyMeansAll   bool
	// PickFromGlobs marks an igloo list chosen from an entitlement of glob
	// patterns (path.Match), such as secrets.secret_names: a chosen name
	// stays when it matches a pattern, and an igloo that chooses nothing
	// gets nothing, because a pattern is not a choice.
	PickFromGlobs bool
	// OptIn marks an igloo setting that starts at its default, however much
	// its owner may have: they turn it on for each igloo that needs it.
	OptIn bool

	// Objects. Fields are the parts of an object with fixed keys, each declared
	// like a setting (Key is the part's name). Values is the type of every value
	// of an object with free keys, which must match KeyPattern. Item declares
	// the elements of a list of objects. KeyLabel names the free keys.
	Fields     []Definition
	Required   bool // for a part of an object: it must be present
	Values     *Definition
	KeyPattern string
	KeyLabel   string
	Item       *Definition

	// Placement in the dashboard.
	Category    string // a Category ID
	Subcategory string

	Scopes []Scope
	Merge  Merge // required when Scopes includes ScopePolicy

	// Flags.
	Control   Control
	Restart   Restart
	Sensitive bool  // masked in the UI, in exports and in validation errors
	FourEyes  *bool // nil means the category default; see RequiresFourEyes
	Since     string

	// EnvSeed is the upper-case name the spec gives the setting, if it has one.
	// An environment variable of that name sets the value on first start only;
	// after that the database wins (spec §5.7).
	EnvSeed string

	// PersonalData says what personal data the value can hold, such as
	// people named as approvers; empty for none. docs/privacy.md lists every
	// setting that sets it (spec §21.1).
	PersonalData string
}

// RequiresFourEyes reports whether changing the setting needs a second
// approver (spec §13.1). Unless the definition says otherwise, it does for the
// categories the spec names.
func (d Definition) RequiresFourEyes() bool {
	if d.FourEyes != nil {
		return *d.FourEyes
	}
	switch d.Category {
	case "admins_roles", "network_egress", "data_access", "security_monitoring", "identity_sessions":
		return true
	}
	return false
}

// Category is one section of Admin → Settings.
type Category struct {
	ID    string
	Order int // position in the left-hand navigation, from 1
	Name  string
}

// categoryNames are the spec's 27 categories, in dashboard order.
var categoryNames = [...][2]string{
	{"general", "General"},
	{"identity_sessions", "Identity & sessions"},
	{"admins_roles", "Admins & roles"},
	{"igloos_resources", "Igloos & resources"},
	{"templates", "Templates"},
	{"capacity_queue", "Capacity & queue"},
	{"saving_archive", "Saving & archive"},
	{"network_egress", "Network & egress"},
	{"data_access", "Data access"},
	{"packages", "Packages"},
	{"projects_repositories", "Projects & repositories"},
	{"source_control", "Source control"},
	{"ai_assistants", "AI assistants"},
	{"files_downloads", "Files & downloads"},
	{"hosting_web_names", "Hosting & web names"},
	{"jobs", "Jobs"},
	{"security_monitoring", "Security & monitoring"},
	{"usage_billing", "Usage & billing"},
	{"audit_retention", "Audit & retention"},
	{"notifications", "Notifications"},
	{"encryption_storage", "Encryption & storage"},
	{"config_export_import", "Configuration export & import"},
	{"cluster_backup_dr", "Cluster, backup & DR"},
	{"integrations", "Integrations"},
	{"privacy_records", "Privacy & records"},
	{"languages_tools_quality", "Languages, tools & code quality"},
	{"system", "System"},
}

// Categories returns every category in dashboard order.
func Categories() []Category {
	out := make([]Category, len(categoryNames))
	for i, c := range categoryNames {
		out[i] = Category{ID: c[0], Order: i + 1, Name: c[1]}
	}
	return out
}

// CategoryByID finds a category.
func CategoryByID(id string) (Category, bool) {
	for i, c := range categoryNames {
		if c[0] == id {
			return Category{ID: c[0], Order: i + 1, Name: c[1]}, true
		}
	}
	return Category{}, false
}

// All returns every definition, in declaration order.
func All() []Definition { return definitions }

// Lookup finds a definition by key.
func Lookup(key string) (Definition, bool) {
	for _, d := range definitions {
		if d.Key == key {
			return d, true
		}
	}
	return Definition{}, false
}

// Global reports whether the setting has a value for everyone, the one Admin →
// Settings shows; a restrict-only policy field has none.
func (d Definition) Global() bool { return slices.Contains(d.Scopes, ScopeGlobal) }

// HasCeiling reports whether the setting may have a global ceiling, which
// caps what any policy gives (spec §5.3 step 5): a number or enum set in
// policies, or an object with number or enum parts, which the ceiling caps.
// Suggestions (preferences) have none.
func (d Definition) HasCeiling() bool {
	if !d.Global() || !slices.Contains(d.Scopes, ScopePolicy) || d.Merge == MergePreference {
		return false
	}
	switch d.Type {
	case TypeInt, TypeNumber, TypeEnum:
		return true
	case TypeObject:
		return d.Merge == MergeFieldwise && slices.ContainsFunc(d.Fields, func(p Definition) bool {
			return p.Merge != MergePreference && (p.Type == TypeInt || p.Type == TypeNumber || p.Type == TypeEnum)
		})
	}
	return false
}
