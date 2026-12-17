package api

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/identity"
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

// ChangeSettings stores new global values, all or none (spec §5.7). Change
// approval (§13.1) is not built yet, so a change applies at once (D-067).
func (s *Server) ChangeSettings(ctx context.Context, request ChangeSettingsRequestObject) (ChangeSettingsResponseObject, error) {
	me, _ := currentSession(ctx)
	if request.Body == nil || len(request.Body.Changes) > 100 { // the limit in api/openapi.yaml
		r := refusals["invalid"]
		r.body.Message = "Send between 1 and 100 changes."
		return r, nil
	}
	changes := make([]settings.Change, 0, len(request.Body.Changes))
	for _, c := range request.Body.Changes {
		change := settings.Change{Key: c.Key, Reset: deref(c.Reset)}
		if c.Value != nil {
			raw, err := json.Marshal(c.Value)
			if err != nil {
				return nil, err
			}
			change.Value = raw
		}
		changes = append(changes, change)
	}
	if why, err := s.locksOut(ctx, me, changes); err != nil {
		return nil, err
	} else if why != "" {
		r := refusals["conflict"]
		r.body.Message = why
		return r, nil
	}
	err := s.settings.Apply(ctx, me.UserID, changes)
	if invalid, ok := errors.AsType[*settings.Invalid](err); ok {
		r := refusals["invalid"]
		r.body.Message = "Some of these changes cannot be made. Nothing was changed."
		details := make(map[string]any, len(invalid.Problems))
		for key, problem := range invalid.Problems {
			details[key] = problem
		}
		r.details = details
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	values, err := s.settings.Values(ctx, "")
	if err != nil {
		return nil, err
	}
	out := ChangeSettings200JSONResponse{Applied: []SettingValue{}}
	for _, c := range changes { // in the order they were sent
		for _, v := range values {
			if v.Key == c.Key {
				def, _ := registry.Lookup(v.Key)
				out.Applied = append(out.Applied, settingValue(def, v))
			}
		}
	}
	return out, nil
}

// locksOut explains a change that would end the person's own admin rights,
// so that nobody saws off the branch they sit on: undoing it would need the
// emergency list and a restart. Values that are not valid give "", and Apply
// refuses them with the reason.
func (s *Server) locksOut(ctx context.Context, me identity.Session, changes []settings.Change) (string, error) {
	for _, c := range changes {
		if c.Value == nil {
			continue
		}
		switch c.Key {
		case "admins.admin_upn_pattern":
			var pattern string
			if json.Unmarshal(c.Value, &pattern) != nil {
				continue
			}
			// An empty rule matches every account, here as in roles.
			rule, err := regexp.Compile("(?i:" + pattern + ")") // as roles applies it
			if err != nil {
				continue
			}
			accounts, err := s.identity.Identities(ctx, me.UserID)
			if err != nil {
				return "", err
			}
			for _, account := range accounts {
				if account.Provider == identity.Microsoft && !rule.MatchString(account.Login) {
					return "This rule does not match your own account, " + account.Login + ", so it would switch off your roles. Sign in with an account the rule matches and set it from there.", nil
				}
			}
		case "identity.login_providers":
			var providers []identity.Provider
			// Roles count only in a Microsoft session (D-040).
			if json.Unmarshal(c.Value, &providers) == nil && !slices.Contains(providers, identity.Microsoft) {
				return "Roles count only when you sign in with Microsoft, so without it nobody could administer Iglu. Keep Microsoft in the list.", nil
			}
		}
	}
	return "", nil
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
