package entitlements

import (
	"encoding/json"
	"maps"
)

// The kinds of igloo, as workspace.kinds and the templates name them (spec
// §12.18).
const (
	KindContainer = "lxc"
	KindLinuxVM   = "vm_linux"
	KindWindowsVM = "vm_windows"
)

// IsVM says whether an igloo of a kind is a virtual machine.
func IsVM(kind string) bool { return kind == KindLinuxVM || kind == KindWindowsVM }

// linuxOnly are the features that a Windows igloo does not have, each with its
// value for off (D-926).
var linuxOnly = map[string]string{
	"features.terminal": "false", "features.docker": "false", "sync.settings_sync": "false", "sync.dotfiles": "false", "sync.local_ide": `"off"`,
	"jobs.jobs": `"off"`, "hosting.enabled": "false", "hosting.local_forward": "false",
}

// vmSizes are the parts of workspace.vm_sizes, by the igloo setting that each
// is the ceiling of in a virtual machine.
var vmSizes = map[string]string{"igloos.cores": "cores", "igloos.memory_mb": "memory_mb", "igloos.disk_gb": "disk_gb"}

// ForKind is ents as an igloo of a workspace kind is held to (spec §12.18). A
// virtual machine has size ceilings of its own, as it needs more memory than a
// container; a part that no policy sets keeps the container's. What Windows does
// not have is off there, whatever the policies say.
func ForKind(ents map[string]Field, kind string) map[string]Field {
	if kind == KindContainer || kind == "" {
		return ents
	}
	out := maps.Clone(ents)
	if kind == KindWindowsVM {
		for key, off := range linuxOnly {
			if f, ok := out[key]; ok {
				f.Value = json.RawMessage(off)
				out[key] = f
			}
		}
	}
	var sizes map[string]json.RawMessage
	if json.Unmarshal(ents["workspace.vm_sizes"].Value, &sizes) != nil {
		return out
	}
	for key, part := range vmSizes {
		if raw, ok := sizes[part]; ok {
			f := out[key]
			f.Value = raw
			out[key] = f
		}
	}
	return out
}
