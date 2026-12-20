package configio

import (
	"bytes"
	"encoding/json"
	"errors"

	"go.yaml.in/yaml/v3"
)

// ReadIglooSettings reads one igloo settings file (spec §13.4, as
// `GET /api/igloos/{id}/export-settings` writes it): YAML, or JSON, which
// YAML reads too. Fields Iglu does not know are refused.
func ReadIglooSettings(body []byte) (*IglooFile, error) {
	var f iglooFile
	d := yaml.NewDecoder(bytes.NewReader(body))
	d.KnownFields(true)
	if err := d.Decode(&f); err != nil {
		return nil, err
	}
	if f.Version != 1 {
		return nil, errors.New("this is not an igloo settings file of version 1")
	}
	return &f, nil
}

// SavedSettings are the settings a saved definition keeps: the file's
// settings, with its `.iglu.yml` keys on top (someone may have edited those
// as a starting `.iglu.yml`), and redacted values left out.
func (f *iglooFile) SavedSettings() (map[string]json.RawMessage, error) {
	all := map[string]any{}
	for key, v := range f.Settings {
		if v != Redacted {
			all[key] = v
		}
	}
	if f.Size != nil {
		for key, v := range map[string]int{"igloos.cores": f.Size.Cores, "igloos.memory_mb": f.Size.MemoryMB, "igloos.disk_gb": f.Size.DiskGB} {
			if v != 0 {
				all[key] = v
			}
		}
	}
	if f.Network != nil {
		all["network.egress_sets"] = f.Network.EgressSets
	}
	if f.Packages != nil {
		all["packages.package_profiles"] = f.Packages.Profiles
	}
	if f.AIProviders != nil {
		all["ai.ai_providers"] = f.AIProviders
	}
	if f.Secrets != nil {
		all["secrets.secret_names"] = f.Secrets
	}
	out := make(map[string]json.RawMessage, len(all))
	for key, v := range all {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		out[key] = raw
	}
	return out, nil
}

// SavedSettings are a preset's settings with redacted values left out.
func (f *presetFile) SavedSettings() (map[string]json.RawMessage, error) {
	return (&iglooFile{Settings: f.Settings}).SavedSettings()
}
