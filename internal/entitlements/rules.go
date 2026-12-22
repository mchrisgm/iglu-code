package entitlements

import "encoding/json"

// rule is a cross-field rule (spec §5.3 step 6): when needs does not hold,
// field is set to off.
type rule struct {
	field string
	off   any
	needs func(get func(string) any) bool
	// why is for a person who chose field for an igloo that lacks what it needs.
	why string
}

const (
	bypass        = "would bypass file transfer controls"
	needsDownload = "This needs file download on, because it takes data out of the igloo."
)

// rules keep a feature from opening a way round file upload and download:
// a desktop editor over SSH moves files both ways, and export and local port
// forwarding take data out.
var crossRules = []rule{
	{"sync.local_ide", "off", func(get func(string) any) bool {
		return get("features.file_upload") == "on" && get("features.file_download") == "on"
	}, "This needs file upload and file download on, because SSH moves files both ways without those controls."},
	{"features.export", "off", func(get func(string) any) bool { return get("features.file_download") == "on" }, needsDownload},
	{"hosting.local_forward", false, func(get func(string) any) bool { return get("features.file_download") == "on" }, needsDownload},
}

// crossField applies the rules to out after every other step. A rule whose
// field is absent (a test with a few definitions) is skipped.
func crossField(out map[string]Field) error {
	get := func(key string) any {
		v, _ := decode(out[key].Value) // values Compute marshalled
		return v
	}
	for _, r := range crossRules {
		f, ok := out[r.field]
		if !ok || r.needs(get) {
			continue
		}
		off, err := json.Marshal(r.off)
		if err != nil {
			return err
		}
		if string(f.Value) == string(off) {
			continue
		}
		f.Steps = append(f.Steps, Step{Layer: LayerRule, Value: off, Changed: true, Reason: bypass})
		f.Value = off
		out[r.field] = f
	}
	return nil
}
