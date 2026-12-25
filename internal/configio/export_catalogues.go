package configio

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/accessreviews"
	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/alerts"
	"github.com/mchrisgm/iglu-code/internal/codequality"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/status"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// statusFile is a status page component set by hand (spec §13.4). The
// components themselves are fixed, so only their overrides travel.
type statusFile struct {
	Component string     `json:"component" yaml:"component"`
	State     string     `json:"state" yaml:"state"`
	Message   string     `json:"message,omitempty" yaml:"message,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
}

// StatusFile is a bundle's statusFile.
type StatusFile = statusFile

func (e *Exporter) statusFiles(ctx context.Context) ([]file, error) {
	list, err := status.NewStore(e.Pool).Overrides(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]file, 0, len(list))
	for _, o := range list {
		f := &statusFile{Component: o.Component, State: string(o.State), Message: o.Message}
		if !o.ExpiresAt.IsZero() {
			t := o.ExpiresAt.UTC()
			f.ExpiresAt = &t
		}
		out = append(out, file{kind: "status_components", path: "status-components/" + o.Component, object: f})
	}
	return out, nil
}

// The catalogues already have slug ids, so files are named by id.

type egressSetFile struct {
	ID          string   `json:"id" yaml:"id"`
	Name        string   `json:"name" yaml:"name"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Domains     []string `json:"domains" yaml:"domains"`
	Owner       string   `json:"owner,omitempty" yaml:"owner,omitempty"`
	ReviewDue   string   `json:"review_due,omitempty" yaml:"review_due,omitempty"`
}

type registryFile struct {
	ID          string `json:"id" yaml:"id"`
	Name        string `json:"name" yaml:"name"`
	Ecosystem   string `json:"ecosystem" yaml:"ecosystem"`
	URL         string `json:"url" yaml:"url"`
	Auth        string `json:"auth" yaml:"auth"`
	SecretName  string `json:"keyvault_secret_name,omitempty" yaml:"keyvault_secret_name,omitempty"`
	CABundle    string `json:"ca_bundle,omitempty" yaml:"ca_bundle,omitempty"`
	TrustedHost bool   `json:"trusted_host,omitempty" yaml:"trusted_host,omitempty"`
	Public      bool   `json:"public,omitempty" yaml:"public,omitempty"`
	Enabled     bool   `json:"enabled" yaml:"enabled"`
	Notes       string `json:"notes,omitempty" yaml:"notes,omitempty"`
}

type profileFile struct {
	ID          string                    `json:"id" yaml:"id"`
	Name        string                    `json:"name" yaml:"name"`
	Description string                    `json:"description,omitempty" yaml:"description,omitempty"`
	Entries     map[string][]string       `json:"entries" yaml:"entries"`
	Options     map[string]map[string]any `json:"options,omitempty" yaml:"options,omitempty"`
}

type codeQualityFile struct {
	ID          string   `json:"id" yaml:"id"`
	Name        string   `json:"name" yaml:"name"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Hooks       []string `json:"hooks" yaml:"hooks"`
	MaxFileKB   int      `json:"max_file_kb" yaml:"max_file_kb"`
	RuffTOML    string   `json:"ruff_toml" yaml:"ruff_toml"`
	Prettierrc  string   `json:"prettierrc" yaml:"prettierrc"`
}

type dlpPatternFile struct {
	ID          string `json:"id" yaml:"id"`
	Name        string `json:"name" yaml:"name"`
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Regex       string `json:"regex" yaml:"regex"`
}

// anomalyRuleFile is one anomaly rule (spec §17.2), naming its groups by slug.
type anomalyRuleFile struct {
	ID              string           `json:"id" yaml:"id"`
	Name            string           `json:"name" yaml:"name"`
	Description     string           `json:"description,omitempty" yaml:"description,omitempty"`
	Signal          string           `json:"signal" yaml:"signal"`
	Condition       alerts.Condition `json:"condition" yaml:"condition"`
	WindowMinutes   int              `json:"window_minutes" yaml:"window_minutes"`
	Threshold       float64          `json:"threshold" yaml:"threshold"`
	Severity        string           `json:"severity" yaml:"severity"`
	Scope           []string         `json:"scope_groups,omitempty" yaml:"scope_groups,omitempty"`
	Exempt          []string         `json:"exempt_groups,omitempty" yaml:"exempt_groups,omitempty"`
	Actions         []string         `json:"actions" yaml:"actions"`
	CooldownMinutes int              `json:"cooldown_minutes" yaml:"cooldown_minutes"`
	Enabled         bool             `json:"enabled" yaml:"enabled"`
	Builtin         bool             `json:"builtin,omitempty" yaml:"builtin,omitempty"`
}

type aiProviderFile struct {
	ID            string   `json:"id" yaml:"id"`
	Name          string   `json:"name" yaml:"name"`
	Description   string   `json:"description,omitempty" yaml:"description,omitempty"`
	EgressDomains []string `json:"egress_domains" yaml:"egress_domains"`
	ExtensionIDs  []string `json:"extension_ids,omitempty" yaml:"extension_ids,omitempty"`
	ViaGateway    bool     `json:"via_gateway" yaml:"via_gateway"`
	DataTermsURL  string   `json:"data_terms_url,omitempty" yaml:"data_terms_url,omitempty"`
	Enabled       bool     `json:"enabled" yaml:"enabled"`
}

type caBundleFile struct {
	ID    string `json:"id" yaml:"id"`
	Name  string `json:"name" yaml:"name"`
	PEM   string `json:"pem" yaml:"pem"`
	Notes string `json:"notes,omitempty" yaml:"notes,omitempty"`
}

// secretFile is a catalogue entry: the name in the secrets store, never its value.
type secretFile struct {
	ID             string `json:"id" yaml:"id"`
	Name           string `json:"name" yaml:"name"`
	Description    string `json:"description,omitempty" yaml:"description,omitempty"`
	VaultName      string `json:"keyvault_secret_name" yaml:"keyvault_secret_name"`
	EnvVar         string `json:"env_var" yaml:"env_var"`
	Owner          string `json:"owner,omitempty" yaml:"owner,omitempty"`
	Classification string `json:"classification" yaml:"classification"`
}

// dataSourceFile is a data source (spec §8.1): people by UPN, its steward
// and barrier side by group slug, its service account by its secret's name only.
type dataSourceFile struct {
	Slug           string         `json:"slug" yaml:"slug"`
	Name           string         `json:"name" yaml:"name"`
	Description    string         `json:"description,omitempty" yaml:"description,omitempty"`
	Type           string         `json:"type" yaml:"type"`
	Environment    string         `json:"environment" yaml:"environment"`
	Classification string         `json:"classification" yaml:"classification"`
	Owners         []string       `json:"owners" yaml:"owners"`
	Steward        string         `json:"steward,omitempty" yaml:"steward,omitempty"`
	Config         map[string]any `json:"config" yaml:"config"`
	AuthModes      []string       `json:"auth_modes" yaml:"auth_modes"`
	Secrets        dataSecrets    `json:"keyvault_secret_names,omitzero" yaml:"keyvault_secret_names,omitempty"`
	Discoverable   bool           `json:"discoverable" yaml:"discoverable"`
	BarrierSide    string         `json:"barrier_side,omitempty" yaml:"barrier_side,omitempty"`
	Tags           []string       `json:"tags,omitempty" yaml:"tags,omitempty"`
	DocsURL        string         `json:"docs_url,omitempty" yaml:"docs_url,omitempty"`
	ReviewDue      string         `json:"review_due,omitempty" yaml:"review_due,omitempty"`
	OwnerCanGrant  bool           `json:"owner_can_grant,omitempty" yaml:"owner_can_grant,omitempty"`
	Enabled        bool           `json:"enabled" yaml:"enabled"`
}

type dataSecrets struct {
	Read      string `json:"read,omitempty" yaml:"read,omitempty"`
	ReadWrite string `json:"read_write,omitempty" yaml:"read_write,omitempty"`
}

// dataSourceFileOf is s as a bundle holds it. Its config goes through JSON
// so YAML and JSON bundles name the type's fields alike.
func dataSourceFileOf(s datasources.Source, r refs) (*dataSourceFile, error) {
	raw, err := json.Marshal(s.Config)
	if err != nil {
		return nil, err
	}
	f := &dataSourceFile{Slug: s.Slug, Name: s.Name, Description: s.Description, Type: s.Type, Environment: s.Environment,
		Classification: s.Classification, Steward: r.groups[s.Steward], AuthModes: s.AuthModes,
		Secrets: dataSecrets{Read: s.Secrets.Read, ReadWrite: s.Secrets.ReadWrite}, Discoverable: s.Discoverable,
		BarrierSide: r.groups[s.BarrierSide], Tags: s.Tags, DocsURL: s.DocsURL, OwnerCanGrant: s.OwnerCanGrant, Enabled: s.Enabled}
	if err := json.Unmarshal(raw, &f.Config); err != nil {
		return nil, err
	}
	for _, o := range s.Owners {
		f.Owners = append(f.Owners, r.people[o])
	}
	slices.Sort(f.Owners)
	if s.ReviewDue != nil {
		f.ReviewDue = s.ReviewDue.UTC().Format(time.DateOnly)
	}
	return f, nil
}

type templateFile struct {
	ID          string            `json:"id" yaml:"id"`
	Name        string            `json:"name" yaml:"name"`
	Description string            `json:"description,omitempty" yaml:"description,omitempty"`
	Flavour     string            `json:"flavour" yaml:"flavour"`
	Versions    []templateVersion `json:"versions" yaml:"versions"`
}

type templateVersion struct {
	Version string     `json:"version" yaml:"version"`
	Status  string     `json:"status" yaml:"status"`
	MinRole string     `json:"min_role,omitempty" yaml:"min_role,omitempty"`
	BuiltAt *time.Time `json:"built_at,omitempty" yaml:"built_at,omitempty"`
}

// accessReviewFile is a campaign definition: what a scheduled or running
// review covers and how, not its items.
type accessReviewFile struct {
	Slug         string    `json:"slug" yaml:"slug"`
	Name         string    `json:"name" yaml:"name"`
	Groups       []string  `json:"groups,omitempty" yaml:"groups,omitempty"` // absent: everything
	ReviewerRule string    `json:"reviewer_rule" yaml:"reviewer_rule"`
	Reviewers    []string  `json:"reviewers,omitempty" yaml:"reviewers,omitempty"`
	Cadence      string    `json:"cadence" yaml:"cadence"`
	StartAt      time.Time `json:"start_at" yaml:"start_at"`
	DueAt        time.Time `json:"due_at" yaml:"due_at"`
	AutoAction   string    `json:"auto_action_on_no_response" yaml:"auto_action_on_no_response"`
}

// runtimesFile is one language's part of the runtime catalogue: metadata
// and checksums, never the artifacts (spec §13.4).
type runtimesFile struct {
	Lang     string           `json:"lang" yaml:"lang"`
	Versions []runtimeVersion `json:"versions" yaml:"versions"`
}

type runtimeVersion struct {
	Version string `json:"version" yaml:"version"`
	// Status is empty for a version not yet published.
	Status      string `json:"status,omitempty" yaml:"status,omitempty"`
	Sha256      string `json:"sha256" yaml:"sha256"`
	SignatureOK bool   `json:"signature_ok" yaml:"signature_ok"`
	// WindowsSha256 is of the build for Windows igloos, if there is one.
	WindowsSha256 string `json:"windows_sha256,omitempty" yaml:"windows_sha256,omitempty"`
	EOLDate       string `json:"eol_date,omitempty" yaml:"eol_date,omitempty"`
	Notes         string `json:"notes,omitempty" yaml:"notes,omitempty"`
}

// catalogueFiles writes every object of kind, or only the one with id only.
func (e *Exporter) catalogueFiles(ctx context.Context, kind string, r refs, only string) ([]file, error) {
	var out []file
	add := func(folder, name string, v any) {
		out = append(out, file{kind: kind, path: folder + "/" + name, object: v})
	}
	skip := func(id string) bool { return only != "" && id != only }
	switch kind {
	case "naming_rules", "branch_protection_profiles", "repo_locations", "repo_templates":
		return e.projectCatalogueFiles(ctx, kind, only)
	case "ticket_integrations":
		return e.ticketConnectionFiles(ctx, only)
	case "ticket_mappings":
		return e.ticketMappingFiles(ctx, only)
	case "egress_sets":
		list, err := e.EgressSets.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range list {
			if skip(s.ID) {
				continue
			}
			f := &egressSetFile{ID: s.ID, Name: s.Name, Description: s.Description, Domains: slices.Sorted(slices.Values(s.Domains)), Owner: r.people[s.Owner]}
			if !s.ReviewDue.IsZero() {
				f.ReviewDue = s.ReviewDue.Format(time.DateOnly)
			}
			add("egress-sets", s.ID, f)
		}
	case "package_registries":
		list, err := e.Registries.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, g := range list {
			if skip(g.ID) {
				continue
			}
			add("package-registries", g.ID, &registryFile{ID: g.ID, Name: g.Name, Ecosystem: g.Ecosystem, URL: g.URL, Auth: g.Auth,
				SecretName: g.SecretName, CABundle: g.CABundle, TrustedHost: g.TrustedHost, Public: g.Public, Enabled: g.Enabled, Notes: g.Notes})
		}
	case "package_profiles":
		list, err := e.Profiles.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			if skip(p.ID) {
				continue
			}
			add("package-profiles", p.ID, &profileFile{ID: p.ID, Name: p.Name, Description: p.Description, Entries: p.Entries, Options: p.Options})
		}
	case "ca_bundles":
		list, err := e.CABundles.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, b := range list {
			if skip(b.ID) {
				continue
			}
			add("ca-bundles", b.ID, &caBundleFile{ID: b.ID, Name: b.Name, PEM: b.PEM, Notes: b.Notes})
		}
	case "secrets":
		list, err := e.Secrets.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, s := range list {
			if skip(s.ID) {
				continue
			}
			add("secrets", s.ID, &secretFile{ID: s.ID, Name: s.Name, Description: s.Description, VaultName: s.VaultName, EnvVar: s.EnvVar,
				Owner: r.people[s.Owner], Classification: s.Classification})
		}
	case "data_sources":
		list, err := e.DataSources.List(ctx)
		if err != nil {
			return nil, err
		}
		for _, d := range list {
			if skip(d.Slug) && skip(d.ID) {
				continue
			}
			f, err := dataSourceFileOf(d, r)
			if err != nil {
				return nil, fmt.Errorf("configio: data source %s: %w", d.Slug, err)
			}
			add("data-sources", d.Slug, f)
		}
	case "code_quality_profiles":
		list, err := codequality.NewProfiles(e.Pool).List(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			if skip(p.ID) {
				continue
			}
			add("code-quality-profiles", p.ID, &codeQualityFile{ID: p.ID, Name: p.Name, Description: p.Description, Hooks: p.Hooks,
				MaxFileKB: p.MaxFileKB, RuffTOML: p.RuffTOML, Prettierrc: p.Prettierrc})
		}
	case "ai_providers":
		list, err := aiproviders.New(e.Pool).List(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			if skip(p.ID) {
				continue
			}
			add("ai-providers", p.ID, &aiProviderFile{ID: p.ID, Name: p.Name, Description: p.Description, EgressDomains: p.EgressDomains,
				ExtensionIDs: p.ExtensionIDs, ViaGateway: p.ViaGateway, DataTermsURL: p.DataTermsURL, Enabled: p.Enabled})
		}
	case "dlp_patterns":
		list, err := downloads.NewPatterns(e.Pool).List(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			if skip(p.ID) {
				continue
			}
			add("dlp-patterns", p.ID, &dlpPatternFile{ID: p.ID, Name: p.Name, Description: p.Description, Regex: p.Regex})
		}
	case "anomaly_rules":
		list, err := alerts.New(e.Pool, nil).Rules(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range list {
			if skip(a.ID) {
				continue
			}
			// As with access reviews, a rule about everyone is the whole
			// organisation's.
			named := slices.Concat(a.Scope, a.Exempt)
			in := r.within == nil || len(a.Scope) > 0
			for _, g := range named {
				if !in {
					break
				}
				if in, err = r.covers(ctx, e, g, r.centres[g]); err != nil {
					return nil, err
				}
			}
			if !in {
				continue
			}
			slugs := func(ids []string) (out []string) {
				for _, id := range ids {
					out = append(out, r.groups[id])
				}
				slices.Sort(out)
				return out
			}
			add("anomaly-rules", a.ID, &anomalyRuleFile{ID: a.ID, Name: a.Name, Description: a.Description, Signal: a.Signal, Condition: a.Condition,
				WindowMinutes: a.WindowMinutes, Threshold: a.Threshold, Severity: a.Severity, Scope: slugs(a.Scope), Exempt: slugs(a.Exempt),
				Actions: a.Actions, CooldownMinutes: a.CooldownMinutes, Enabled: a.Enabled, Builtin: a.Builtin})
		}
	case "templates":
		rows, err := store.New(e.Pool).TemplateMetadata(ctx)
		if err != nil {
			return nil, fmt.Errorf("configio: templates: %w", err)
		}
		byID := map[string]*templateFile{}
		for _, t := range rows {
			if skip(t.ID) {
				continue
			}
			f := byID[t.ID]
			if f == nil {
				f = &templateFile{ID: t.ID}
				byID[t.ID] = f
				add("templates", t.ID, f)
			}
			// The newest version names and describes the template.
			f.Name, f.Description, f.Flavour = t.Name, t.Description, t.Flavour
			v := templateVersion{Version: t.Version, Status: t.Status, MinRole: t.MinRole}
			if t.BuiltAt.Valid {
				at := t.BuiltAt.Time.UTC()
				v.BuiltAt = &at
			}
			f.Versions = append(f.Versions, v)
		}
	case "runtimes":
		rows, err := store.New(e.Pool).Runtimes(ctx)
		if err != nil {
			return nil, fmt.Errorf("configio: runtimes: %w", err)
		}
		byLang := map[string]*runtimesFile{}
		for _, r := range rows {
			if skip(r.Lang) {
				continue
			}
			f := byLang[r.Lang]
			if f == nil {
				f = &runtimesFile{Lang: r.Lang}
				byLang[r.Lang] = f
				add("runtimes", r.Lang, f)
			}
			v := runtimeVersion{Version: r.Version, Sha256: r.Sha256, SignatureOK: r.SignatureOk, WindowsSha256: r.WindowsSha256, Notes: r.Notes}
			if r.PublishedAt.Valid || r.WindowsPublishedAt.Valid {
				v.Status = r.Status
			}
			if r.EolDate.Valid {
				v.EOLDate = r.EolDate.Time.Format(time.DateOnly)
			}
			f.Versions = append(f.Versions, v)
		}
		for _, f := range byLang {
			slices.SortFunc(f.Versions, func(a, b runtimeVersion) int { return strings.Compare(a.Version, b.Version) })
		}
	case "access_reviews":
		list, err := e.Reviews.List(ctx)
		if err != nil {
			return nil, err
		}
		followed := map[string]bool{}
		for _, c := range list {
			followed[c.PreviousID] = true
		}
		// A bundle holds each review's definition: a recurring review's next
		// run, an open one-off; a closed one-off is history. Their slugs are
		// the bundle's; one review asked for by id is exported whatever it is.
		var heads []accessreviews.Campaign
		var names []string
		for _, c := range list {
			if !followed[c.ID] && c.Status != "closed" {
				heads, names = append(heads, c), append(names, c.Name)
			}
		}
		slugs := Slugs(names)
		if only != "" {
			n := slices.IndexFunc(heads, func(c accessreviews.Campaign) bool { return c.ID == only })
			if n < 0 {
				n = slices.Index(slugs, only)
			}
			switch {
			case n >= 0:
				heads, slugs = heads[n:n+1], slugs[n:n+1]
			default:
				heads, slugs = nil, nil
				if i := slices.IndexFunc(list, func(c accessreviews.Campaign) bool { return c.ID == only }); i >= 0 {
					heads, slugs = list[i:i+1], []string{Slug(list[i].Name)}
				}
			}
		}
		for n, c := range heads {
			// A scoped export holds a review only if each of its groups is in
			// scope; one over everything is the whole organisation's.
			in := r.within == nil || len(c.GroupIDs) > 0
			for _, g := range c.GroupIDs {
				if !in {
					break
				}
				if in, err = r.covers(ctx, e, g, r.centres[g]); err != nil {
					return nil, err
				}
			}
			if !in {
				continue
			}
			f := &accessReviewFile{Slug: slugs[n], Name: c.Name, ReviewerRule: c.ReviewerRule, Cadence: c.Cadence,
				StartAt: c.StartAt.UTC(), DueAt: c.DueAt.UTC(), AutoAction: c.AutoAction}
			for _, g := range c.GroupIDs {
				f.Groups = append(f.Groups, r.groups[g])
			}
			for _, u := range c.ReviewerIDs {
				f.Reviewers = append(f.Reviewers, r.people[u])
			}
			slices.Sort(f.Groups)
			slices.Sort(f.Reviewers)
			add("access-reviews", f.Slug, f)
		}
	}
	return out, nil
}
