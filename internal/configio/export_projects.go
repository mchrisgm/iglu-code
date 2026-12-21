package configio

import (
	"context"

	"github.com/mchrisgm/iglu-code/internal/naming"
	"github.com/mchrisgm/iglu-code/internal/projects"
)

// The projects catalogues (spec §10.1). Their fields are named as the admin
// API's create bodies, so an import sends them as they are.

type namingRuleFile struct {
	ID             string   `json:"id" yaml:"id"`
	Name           string   `json:"name" yaml:"name"`
	Description    string   `json:"description,omitempty" yaml:"description,omitempty"`
	AppliesTo      string   `json:"applies_to" yaml:"applies_to"`
	Template       string   `json:"template" yaml:"template"`
	AllowedPattern string   `json:"allowed_pattern" yaml:"allowed_pattern"`
	MinLen         int      `json:"min_len" yaml:"min_len"`
	MaxLen         int      `json:"max_len" yaml:"max_len"`
	Case           string   `json:"case" yaml:"case"`
	Separator      string   `json:"separator" yaml:"separator"`
	ReservedWords  []string `json:"reserved_words" yaml:"reserved_words"`
	Uniqueness     string   `json:"uniqueness" yaml:"uniqueness"`
	UserEditable   string   `json:"user_editable" yaml:"user_editable"`
}

type repoLocationFile struct {
	ID                  string   `json:"id" yaml:"id"`
	Name                string   `json:"name" yaml:"name"`
	Description         string   `json:"description,omitempty" yaml:"description,omitempty"`
	Provider            string   `json:"provider" yaml:"provider"`
	Org                 string   `json:"org" yaml:"org"`
	ADOProject          string   `json:"ado_project,omitempty" yaml:"ado_project,omitempty"`
	GitHubTeamSlug      string   `json:"github_team_slug,omitempty" yaml:"github_team_slug,omitempty"`
	DefaultVisibility   string   `json:"default_visibility" yaml:"default_visibility"`
	AllowedVisibilities []string `json:"allowed_visibilities" yaml:"allowed_visibilities"`
	DefaultBranch       string   `json:"default_branch" yaml:"default_branch"`
	Enabled             bool     `json:"enabled" yaml:"enabled"`
}

// repoTemplateFile is a starter's definition; an uploaded starter's
// tarball is not in a bundle.
type repoTemplateFile struct {
	ID                     string   `json:"id" yaml:"id"`
	Name                   string   `json:"name" yaml:"name"`
	Description            string   `json:"description,omitempty" yaml:"description,omitempty"`
	Source                 string   `json:"source" yaml:"source"`
	Ref                    string   `json:"ref,omitempty" yaml:"ref,omitempty"`
	Placeholders           []string `json:"placeholders" yaml:"placeholders"`
	SuggestedIglooTemplate string   `json:"suggested_igloo_template,omitempty" yaml:"suggested_igloo_template,omitempty"`
	Enabled                bool     `json:"enabled" yaml:"enabled"`
}

// NamingRuleFile is a bundle's namingRuleFile.
type NamingRuleFile = namingRuleFile

// RepoLocationFile is a bundle's repoLocationFile.
type RepoLocationFile = repoLocationFile

// RepoTemplateFile is a bundle's repoTemplateFile.
type RepoTemplateFile = repoTemplateFile

// projectCatalogueFiles exports one of the projects catalogues, or only the
// entry only when set.
func (e *Exporter) projectCatalogueFiles(ctx context.Context, kind, only string) ([]file, error) {
	var out []file
	add := func(folder, id string, v any) {
		if only == "" || id == only {
			out = append(out, file{kind: kind, path: folder + "/" + id, object: v})
		}
	}
	switch kind {
	case "naming_rules":
		list, err := naming.NewRules(e.Pool).List(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range list {
			add("naming-rules", r.ID, &namingRuleFile{ID: r.ID, Name: r.Name, Description: r.Description, AppliesTo: r.AppliesTo,
				Template: r.Template, AllowedPattern: r.AllowedPattern, MinLen: r.MinLen, MaxLen: r.MaxLen, Case: r.Case,
				Separator: r.Separator, ReservedWords: r.ReservedWords, Uniqueness: r.Uniqueness, UserEditable: r.UserEditable})
		}
	case "repo_locations":
		list, err := projects.NewLocations(e.Pool).List(ctx)
		if err != nil {
			return nil, err
		}
		for _, l := range list {
			add("repo-locations", l.ID, &repoLocationFile{ID: l.ID, Name: l.Name, Description: l.Description, Provider: l.Provider,
				Org: l.Org, ADOProject: l.ADOProject, GitHubTeamSlug: l.GitHubTeam, DefaultVisibility: l.DefaultVisibility,
				AllowedVisibilities: l.AllowedVisibilities, DefaultBranch: l.DefaultBranch, Enabled: l.Enabled})
		}
	case "repo_templates":
		list, err := projects.NewTemplates(e.Pool).List(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			add("repo-templates", t.ID, &repoTemplateFile{ID: t.ID, Name: t.Name, Description: t.Description, Source: t.Source,
				Ref: t.Ref, Placeholders: t.Placeholders, SuggestedIglooTemplate: t.SuggestedIglooTemplate, Enabled: t.Enabled})
		}
	}
	return out, nil
}
