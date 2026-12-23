package configio

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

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

type protectionFile struct {
	ID                  string   `json:"id" yaml:"id"`
	Name                string   `json:"name" yaml:"name"`
	Description         string   `json:"description,omitempty" yaml:"description,omitempty"`
	RequirePullRequests bool     `json:"require_pull_requests" yaml:"require_pull_requests"`
	MinReviewers        int      `json:"min_reviewers" yaml:"min_reviewers"`
	BlockForcePush      bool     `json:"block_force_push" yaml:"block_force_push"`
	RequiredChecks      []string `json:"required_checks,omitempty" yaml:"required_checks,omitempty"`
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
	ProtectionID        string   `json:"branch_protection_profile_id,omitempty" yaml:"branch_protection_profile_id,omitempty"`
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

// projectFile is one open project (spec §13.4): people by UPN, its group
// by slug, and its repositories as links.
type projectFile struct {
	Slug          string        `json:"slug" yaml:"slug"`
	Name          string        `json:"name" yaml:"name"`
	Description   string        `json:"description,omitempty" yaml:"description,omitempty"`
	Owner         string        `json:"owner" yaml:"owner"`
	Group         string        `json:"group,omitempty" yaml:"group,omitempty"`
	Collaborators []string      `json:"collaborators,omitempty" yaml:"collaborators,omitempty"`
	Repos         []projectRepo `json:"repos,omitempty" yaml:"repos,omitempty"`
}

type projectRepo struct {
	Provider string `json:"provider" yaml:"provider"`
	FullName string `json:"full_name" yaml:"full_name"`
	WebURL   string `json:"web_url" yaml:"web_url"`
	CloneURL string `json:"clone_url" yaml:"clone_url"`
	Created  bool   `json:"created,omitempty" yaml:"created,omitempty"`
}

// ProjectFile is a bundle's projectFile.
type ProjectFile = projectFile

// projectFiles exports the open projects; a personal export, those its
// person owns.
func (e *Exporter) projectFiles(ctx context.Context, r refs) ([]file, error) {
	s := projects.New(e.Pool)
	list, err := s.List(ctx, r.owner, r.owner == "")
	if err != nil {
		return nil, err
	}
	var out []file
	for _, p := range list {
		if p.ArchivedAt != nil || (r.owner != "" && p.OwnerID != r.owner) {
			continue
		}
		f := &projectFile{Slug: p.Slug, Name: p.Name, Description: p.Description, Owner: r.people[p.OwnerID], Group: r.groups[p.GroupID]}
		members, err := s.Members(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		for _, m := range members {
			f.Collaborators = append(f.Collaborators, r.people[m.UserID])
		}
		slices.Sort(f.Collaborators)
		repos, err := s.Repos(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		for _, x := range repos {
			f.Repos = append(f.Repos, projectRepo{Provider: x.Provider, FullName: x.FullName, WebURL: x.WebURL, CloneURL: x.CloneURL, Created: x.Created})
		}
		slices.SortFunc(f.Repos, func(a, b projectRepo) int { return cmp.Compare(a.Provider+a.FullName, b.Provider+b.FullName) })
		out = append(out, file{kind: "projects", path: "projects/" + p.Slug, object: f})
	}
	return out, nil
}

// starterPackFile is an uploaded starter's archive (spec §13.4), named by
// its SHA-256 and carried as base64.
type starterPackFile struct {
	Data string `json:"data" yaml:"data"`
}

// StarterPackFile is a bundle's starterPackFile.
type StarterPackFile = starterPackFile

// Archive is the archive, checked against the name it has in the bundle.
func (f starterPackFile) Archive(ref string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(f.Data)
	if err != nil {
		return nil, errors.New("data is not base64")
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != ref {
		return nil, errors.New("the archive's bytes do not match its name")
	}
	return data, nil
}

const starterPacks = "repo-template-archives/"

// starterPackFiles are the archives the upload templates name.
func (e *Exporter) starterPackFiles(ctx context.Context) ([]file, error) {
	if e.Archives == nil {
		return nil, nil
	}
	list, err := projects.NewTemplates(e.Pool).List(ctx)
	if err != nil {
		return nil, err
	}
	var refs []string
	for _, t := range list {
		if t.Source == "upload" {
			refs = append(refs, t.Ref)
		}
	}
	slices.Sort(refs)
	var out []file
	for _, ref := range slices.Compact(refs) {
		data, err := e.Archives.Open(ctx, ref)
		if err != nil {
			return nil, fmt.Errorf("configio: starter pack %s: %w", ref, err)
		}
		out = append(out, file{kind: "repo_template_archives", path: starterPacks + ref, object: &starterPackFile{Data: base64.StdEncoding.EncodeToString(data)}})
	}
	return out, nil
}

// NamingRuleFile is a bundle's namingRuleFile.
type NamingRuleFile = namingRuleFile

// ProtectionFile is a bundle's protectionFile.
type ProtectionFile = protectionFile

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
	case "branch_protection_profiles":
		list, err := projects.NewProtections(e.Pool).List(ctx)
		if err != nil {
			return nil, err
		}
		for _, p := range list {
			add("branch-protection-profiles", p.ID, &protectionFile{ID: p.ID, Name: p.Name, Description: p.Description,
				RequirePullRequests: p.RequirePullRequests, MinReviewers: p.MinReviewers, BlockForcePush: p.BlockForcePush, RequiredChecks: p.RequiredChecks})
		}
	case "repo_locations":
		list, err := projects.NewLocations(e.Pool).List(ctx)
		if err != nil {
			return nil, err
		}
		for _, l := range list {
			add("repo-locations", l.ID, &repoLocationFile{ID: l.ID, Name: l.Name, Description: l.Description, Provider: l.Provider,
				Org: l.Org, ADOProject: l.ADOProject, GitHubTeamSlug: l.GitHubTeam, DefaultVisibility: l.DefaultVisibility,
				AllowedVisibilities: l.AllowedVisibilities, DefaultBranch: l.DefaultBranch, ProtectionID: l.ProtectionID, Enabled: l.Enabled})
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
