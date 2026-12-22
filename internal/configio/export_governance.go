package configio

import (
	"context"
	"slices"
	"time"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/overrides"
	"github.com/mchrisgm/iglu-code/internal/quotas"
)

// barrierFile is an information barrier (spec §5.9), its sides by group slug.
type barrierFile struct {
	Name        string   `json:"name" yaml:"name"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Mode        string   `json:"mode" yaml:"mode"`
	Owner       string   `json:"owner,omitempty" yaml:"owner,omitempty"`
	Enabled     bool     `json:"enabled" yaml:"enabled"`
	SideA       []string `json:"side_a" yaml:"side_a"`
	SideB       []string `json:"side_b" yaml:"side_b"`
}

// overrideFile is one person's override (spec §5.1), the person by UPN.
type overrideFile struct {
	User      string         `json:"user" yaml:"user"`
	Reason    string         `json:"reason" yaml:"reason"`
	ExpiresAt *time.Time     `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
	Fields    map[string]any `json:"fields" yaml:"fields"`
}

// groupQuotas is a group's pooled quotas (spec §5.8). A group's file always
// has it, empty for none, so a bundle that lacks it predates it.
type groupQuotas struct {
	RunningCores    *int `json:"running_cores,omitempty" yaml:"running_cores,omitempty"`
	RunningMemoryGB *int `json:"running_memory_gb,omitempty" yaml:"running_memory_gb,omitempty"`
	RunningIgloos   *int `json:"running_igloos,omitempty" yaml:"running_igloos,omitempty"`
	TotalDiskGB     *int `json:"total_disk_gb,omitempty" yaml:"total_disk_gb,omitempty"`
	GPUs            *int `json:"gpus,omitempty" yaml:"gpus,omitempty"`
	TeamTemplates   *int `json:"team_templates,omitempty" yaml:"team_templates,omitempty"`
	Sites           *int `json:"sites,omitempty" yaml:"sites,omitempty"`
}

// BarrierFile is a bundle's barrierFile.
type BarrierFile = barrierFile

// OverrideFile is a bundle's overrideFile.
type OverrideFile = overrideFile

// GroupQuotas is a bundle's groupQuotas.
type GroupQuotas = groupQuotas

func (e *Exporter) quotasOf(ctx context.Context, group string) (*groupQuotas, error) {
	q, err := quotas.New(e.Pool).Get(ctx, group)
	if err != nil {
		return nil, err
	}
	out := groupQuotas(q.Limits)
	return &out, nil
}

func (e *Exporter) barrierFiles(ctx context.Context, r refs) ([]file, error) {
	list, err := barriers.New(e.Pool, e.Groups).List(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(list))
	for i, b := range list {
		names[i] = b.Name
	}
	slugs := Slugs(names)
	sides := func(refs []barriers.Ref) []string {
		out := []string{}
		for _, g := range refs {
			out = append(out, r.groups[g.ID])
		}
		slices.Sort(out)
		return out
	}
	out := make([]file, 0, len(list))
	for i, b := range list {
		out = append(out, file{kind: "barriers", path: "barriers/" + slugs[i], object: &barrierFile{Name: b.Name, Description: b.Description,
			Mode: b.Mode, Owner: r.people[b.Owner], Enabled: b.Enabled, SideA: sides(b.SideA), SideB: sides(b.SideB)}})
	}
	return out, nil
}

// overrideFiles are the overrides in force.
func (e *Exporter) overrideFiles(ctx context.Context, r refs) ([]file, error) {
	list, err := overrides.New(e.Pool).List(ctx)
	if err != nil {
		return nil, err
	}
	list = slices.DeleteFunc(list, func(o overrides.Override) bool { return o.ExpiresAt != nil && !o.ExpiresAt.After(time.Now()) })
	upns := make([]string, len(list))
	for i, o := range list {
		upns[i] = r.people[o.UserID]
	}
	slugs := Slugs(upns)
	out := make([]file, 0, len(list))
	for i, o := range list {
		out = append(out, file{kind: "overrides", path: "overrides/" + slugs[i], object: &overrideFile{User: upns[i], Reason: o.Reason,
			ExpiresAt: utc(o.ExpiresAt), Fields: settingsOf(o.Fields)}})
	}
	return out, nil
}
