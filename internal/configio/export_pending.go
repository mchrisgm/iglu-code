package configio

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/mchrisgm/iglu-code/internal/pending"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// pendingFile is an open invitation (spec §4.2, §13.4): the person by
// email, their groups and roles by slug, and their onboarding settings.
// Claimed, expired and revoked ones are history and stay out.
type pendingFile struct {
	Slug        string           `json:"slug" yaml:"slug"`
	Email       string           `json:"email" yaml:"email"`
	GitHubLogin string           `json:"github_login,omitempty" yaml:"github_login,omitempty"`
	Persona     string           `json:"persona,omitempty" yaml:"persona,omitempty"`
	WelcomeNote string           `json:"welcome_note,omitempty" yaml:"welcome_note,omitempty"`
	Note        string           `json:"note,omitempty" yaml:"note,omitempty"`
	ActiveFrom  string           `json:"active_from,omitempty" yaml:"active_from,omitempty"` // YYYY-MM-DD
	ExpiresAt   *time.Time       `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
	Groups      []pendingGroup   `json:"groups,omitempty" yaml:"groups,omitempty"`
	Roles       []pendingRoleRef `json:"roles,omitempty" yaml:"roles,omitempty"`
}

type pendingGroup struct {
	Group     string     `json:"group" yaml:"group"`
	ExpiresAt *time.Time `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
}

type pendingRoleRef struct {
	Role  string          `json:"role" yaml:"role"`
	Scope assignmentScope `json:"scope" yaml:"scope"`
}

// PendingFile is a bundle's pendingFile.
type PendingFile = pendingFile

func (e *Exporter) pendingFiles(ctx context.Context, r refs, only string) ([]file, error) {
	if e.Pending == nil {
		return nil, nil
	}
	list, err := e.Pending.List(ctx)
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(p pending.Person) bool { return p.Status != pending.Pending })
	emails := make([]string, len(list))
	for i, p := range list {
		emails[i] = p.Email
	}
	slugs := Slugs(emails)
	var out []file
	for n, p := range list {
		if only != "" && p.ID != only && slugs[n] != only {
			continue
		}
		// A scoped export holds an invitation only if each of its groups is in scope.
		in := r.within == nil || len(p.Groups) > 0
		for _, m := range p.Groups {
			if !in {
				break
			}
			if in, err = r.covers(ctx, e, m.GroupID, r.centres[m.GroupID]); err != nil {
				return nil, err
			}
		}
		if !in || (r.within != nil && len(p.Roles) > 0) {
			continue // roles belong to the whole organisation's export
		}
		f := &pendingFile{Slug: slugs[n], Email: p.Email, GitHubLogin: p.GitHubLogin, Persona: p.Persona, WelcomeNote: p.WelcomeNote,
			Note: p.Note, ExpiresAt: utc(p.ExpiresAt)}
		if p.ActiveFrom != nil {
			f.ActiveFrom = p.ActiveFrom.Format(time.DateOnly)
		}
		for _, m := range p.Groups {
			f.Groups = append(f.Groups, pendingGroup{Group: r.groups[m.GroupID], ExpiresAt: utc(m.ExpiresAt)})
		}
		for _, role := range p.Roles {
			var sc roles.Scope
			_ = json.Unmarshal(role.Scope, &sc) // stored from a roles.Scope
			x := pendingRoleRef{Role: r.roles[role.RoleID], Scope: assignmentScope{Type: sc.Type, IncludeDescendants: sc.IncludeDescendants, CostCentres: sc.Values}}
			for _, g := range sc.GroupIDs {
				x.Scope.Groups = append(x.Scope.Groups, r.groups[g])
			}
			f.Roles = append(f.Roles, x)
		}
		out = append(out, file{kind: "pending_users", path: "pending-users/" + f.Slug, object: f})
	}
	return out, nil
}
