package api

import (
	"context"
	"encoding/json"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

// ListSettings serves the global values, one category's or all (spec §5.7).
func (s *Server) ListSettings(ctx context.Context, request ListSettingsRequestObject) (ListSettingsResponseObject, error) {
	category := deref(request.Params.Category)
	if _, known := registry.CategoryByID(category); category != "" && !known {
		r := refusals["invalid"]
		r.body.Message = "There is no such category of settings."
		return r, nil
	}
	values, err := s.settings.Values(ctx, category)
	if err != nil {
		return nil, err
	}
	out := ListSettings200JSONResponse{Settings: []SettingValue{}} // never null in JSON
	for _, v := range values {
		def, _ := registry.Lookup(v.Key)
		out.Settings = append(out.Settings, settingValue(def, v))
	}
	return out, nil
}

// settingValue is what the API shows of a value: everything but the value
// itself when the setting is sensitive.
func settingValue(def registry.Definition, v settings.Value) SettingValue {
	out := SettingValue{
		Key:             v.Key,
		Changed:         v.Changed,
		DiffersFromSeed: v.DiffersFromSeed,
		UpdatedAt:       v.UpdatedAt,
		UpdatedBy:       optional(v.UpdatedBy),
	}
	if !def.Sensitive {
		_ = json.Unmarshal(v.Value, &out.Value) // validated when stored; null if not
	}
	return out
}

// GetSettingsRegistry serves every setting's definition, so the dashboard
// builds its forms from the same list the server validates with (spec §5.7).
func (s *Server) GetSettingsRegistry(_ context.Context, _ GetSettingsRegistryRequestObject) (GetSettingsRegistryResponseObject, error) {
	out := GetSettingsRegistry200JSONResponse{
		Categories: []SettingCategory{},
		Settings:   []SettingDefinition{},
	}
	for _, c := range registry.Categories() {
		out.Categories = append(out.Categories, SettingCategory{Id: c.ID, Name: c.Name})
	}
	for _, d := range registry.All() {
		def := SettingDefinition{
			Key:         d.Key,
			Label:       d.Label,
			Help:        d.Help,
			DocsLink:    optional(d.DocsLink),
			Type:        SettingDefinitionType(d.Type),
			Elem:        optional(string(d.Elem)),
			Default:     d.Default,
			Min:         d.Min,
			Max:         d.Max,
			Pattern:     optional(d.Pattern),
			Unit:        optional(d.Unit),
			Category:    d.Category,
			Subcategory: d.Subcategory,
			Scopes:      []SettingDefinitionScopes{},
			Merge:       optional(string(d.Merge)),
			Control:     SettingDefinitionControl(d.Control),
			Restart:     SettingDefinitionRestart(d.Restart),
			Sensitive:   d.Sensitive,
			FourEyes:    d.RequiresFourEyes(),
			Since:       d.Since,
			EnvSeed:     optional(d.EnvSeed),
		}
		if len(d.Allowed) > 0 {
			def.Allowed = &d.Allowed
		}
		for _, scope := range d.Scopes {
			def.Scopes = append(def.Scopes, SettingDefinitionScopes(scope))
		}
		out.Settings = append(out.Settings, def)
	}
	return out, nil
}
