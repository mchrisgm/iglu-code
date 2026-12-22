package configio

import (
	"context"
	"encoding/json"
	"fmt"
	"path"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// iglooFile is one igloo's configuration (spec §13.4): its settings, never
// its disk. Its first keys follow `.iglu.yml` (§11.1), so the file also
// works as a starting one; the rest are keys `.iglu.yml` warns about and
// ignores, which an import reads.
type iglooFile struct {
	Version     int            `json:"version" yaml:"version"`
	Template    string         `json:"template,omitempty" yaml:"template,omitempty"`
	Size        *iglooSize     `json:"size,omitempty" yaml:"size,omitempty"`
	Network     *iglooNetwork  `json:"network,omitempty" yaml:"network,omitempty"`
	Packages    *iglooPackages `json:"packages,omitempty" yaml:"packages,omitempty"`
	AIProviders []string       `json:"ai_providers,omitempty" yaml:"ai_providers,omitempty"`
	Secrets     []string       `json:"secrets,omitempty" yaml:"secrets,omitempty"`
	Data        []iglooData    `json:"data,omitempty" yaml:"data,omitempty"`

	Name          string         `json:"name" yaml:"name"`
	Description   string         `json:"description,omitempty" yaml:"description,omitempty"`
	Owner         string         `json:"owner" yaml:"owner"`
	WorkspaceKind string         `json:"workspace_kind,omitempty" yaml:"workspace_kind,omitempty"`
	Settings      map[string]any `json:"settings" yaml:"settings"`
}

// iglooData is a data source attached to the igloo (spec §8.4), by slug.
type iglooData struct {
	Source string `json:"source" yaml:"source"`
	Mode   string `json:"mode" yaml:"mode"`
}

type iglooSize struct {
	Cores    int `json:"cores,omitempty" yaml:"cores,omitempty"`
	MemoryMB int `json:"memory_mb,omitempty" yaml:"memory_mb,omitempty"`
	DiskGB   int `json:"disk_gb,omitempty" yaml:"disk_gb,omitempty"`
}

type iglooNetwork struct {
	EgressSets []string `json:"egress_sets" yaml:"egress_sets"`
}

type iglooPackages struct {
	Profiles []string `json:"profiles" yaml:"profiles"`
}

// presetFile is a person's saved new-igloo choices (spec §6).
type presetFile struct {
	Name     string         `json:"name" yaml:"name"`
	Owner    string         `json:"owner" yaml:"owner"`
	Template string         `json:"template,omitempty" yaml:"template,omitempty"`
	Settings map[string]any `json:"settings" yaml:"settings"`
}

// iglooFiles writes igloo configurations and presets: everyone's, or
// r.owner's; only one igloo when only is set (and then no presets).
func (e *Exporter) iglooFiles(ctx context.Context, r refs, only string) ([]file, error) {
	var owner pgtype.UUID
	if r.owner != "" {
		if err := owner.Scan(r.owner); err != nil {
			return nil, fmt.Errorf("configio: owner: %w", err)
		}
	}
	q := store.New(e.Pool)
	covered := map[string]bool{}
	in := func(person string) (bool, error) {
		if r.within == nil {
			return true, nil
		}
		if v, ok := covered[person]; ok {
			return v, nil
		}
		on, err := e.Roles.ResourceOf(ctx, person)
		covered[person] = err == nil && r.within(on)
		return covered[person], err
	}
	rows, err := q.IglooConfigurations(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("configio: igloos: %w", err)
	}
	attached, err := q.IglooDataConfigurations(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("configio: igloo data: %w", err)
	}
	data := map[string][]iglooData{}
	for _, a := range attached {
		data[a.IglooID.String()] = append(data[a.IglooID.String()], iglooData{Source: a.Slug, Mode: a.Mode})
	}
	var out []file
	used := map[string]map[string]bool{} // owner → slugs given out
	presetsUsed := map[string]map[string]bool{}
	for _, ig := range rows {
		person := ig.OwnerID.String()
		if ok, err := in(person); err != nil || !ok {
			if err != nil {
				return nil, err
			}
			continue
		}
		slug := uniqueSlug(used, person, ig.Name)
		if only != "" && ig.ID.String() != only {
			continue
		}
		f := &iglooFile{Version: 1, Template: ig.TemplateID, Name: ig.Name, Description: ig.Description, Owner: r.people[person],
			WorkspaceKind: ig.WorkspaceKind}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(ig.SettingsJson, &raw); err != nil {
			return nil, fmt.Errorf("configio: igloo %s settings: %w", ig.ID, err)
		}
		f.Settings = settingsOf(raw)
		f.fromSettings(raw)
		f.Data = data[ig.ID.String()]
		out = append(out, file{kind: "igloos", path: path.Join("igloos", Slug(f.Owner), slug), object: f})
	}
	if only != "" {
		return out, nil
	}
	presets, err := q.PresetConfigurations(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("configio: presets: %w", err)
	}
	for _, p := range presets {
		person := p.UserID.String()
		if ok, err := in(person); err != nil || !ok {
			if err != nil {
				return nil, err
			}
			continue
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(p.Settings, &raw); err != nil {
			return nil, fmt.Errorf("configio: preset %s settings: %w", p.ID, err)
		}
		f := &presetFile{Name: p.Name, Owner: r.people[person], Template: p.TemplateID, Settings: settingsOf(raw)}
		out = append(out, file{kind: "presets", path: path.Join("presets", Slug(f.Owner), uniqueSlug(presetsUsed, person, p.Name)), object: f})
	}
	return out, nil
}

// uniqueSlug is name's slug, unique among the owner's (see Slugs).
func uniqueSlug(used map[string]map[string]bool, owner, name string) string {
	if used[owner] == nil {
		used[owner] = map[string]bool{}
	}
	return next(used[owner], name)
}

func settingsOf(raw map[string]json.RawMessage) map[string]any {
	out := make(map[string]any, len(raw))
	for key, v := range raw {
		out[key] = masked(key, v)
	}
	return out
}

// fromSettings fills in the `.iglu.yml` keys the settings map onto.
func (f *iglooFile) fromSettings(raw map[string]json.RawMessage) {
	var size iglooSize
	read(raw, "igloos.cores", &size.Cores)
	read(raw, "igloos.memory_mb", &size.MemoryMB)
	read(raw, "igloos.disk_gb", &size.DiskGB)
	if size != (iglooSize{}) {
		f.Size = &size
	}
	var sets, profiles []string
	if read(raw, "network.egress_sets", &sets); len(sets) > 0 {
		f.Network = &iglooNetwork{EgressSets: sets}
	}
	if read(raw, "packages.package_profiles", &profiles); len(profiles) > 0 {
		f.Packages = &iglooPackages{Profiles: profiles}
	}
	read(raw, "ai.ai_providers", &f.AIProviders)
	read(raw, "secrets.secret_names", &f.Secrets)
}

// read decodes one setting into v, leaving v as it is when the setting is
// missing, sensitive or of another shape: the settings block keeps it anyway.
func read(raw map[string]json.RawMessage, key string, v any) {
	if masked(key, raw[key]) == Redacted {
		return
	}
	_ = json.Unmarshal(raw[key], v)
}

// IglooSettings is one igloo's configuration as a file (spec §13.4,
// `GET /api/igloos/{id}/export-settings`); the caller checks who may see it.
func (e *Exporter) IglooSettings(ctx context.Context, id, format string) (name string, body []byte, err error) {
	if format != "yaml" && format != "json" {
		return "", nil, &Problem{"Choose yaml or json."}
	}
	r, err := e.refs(ctx)
	if err != nil {
		return "", nil, err
	}
	files, err := e.iglooFiles(ctx, r, id)
	if err != nil {
		return "", nil, err
	}
	if len(files) != 1 {
		return "", nil, ErrNoObject
	}
	body, err = encode(format, files[0].object)
	return path.Base(files[0].path) + "." + format, body, err
}

// Personal is a signed bundle of one person's igloo configurations and
// presets (spec §13.4, `GET /api/me/export`).
func (e *Exporter) Personal(ctx context.Context, person string, format string, by Person) ([]byte, Manifest, error) {
	return e.export(ctx, Selection{Kinds: []string{"igloos", "projects"}, Owner: by.UPN}, format, by, nil, person)
}
