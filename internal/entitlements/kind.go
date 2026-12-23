package entitlements

import (
	"encoding/json"
	"maps"
)

// vmSizes are the parts of workspace.vm_sizes, by the igloo setting that each
// is the ceiling of in a virtual machine.
var vmSizes = map[string]string{"igloos.cores": "cores", "igloos.memory_mb": "memory_mb", "igloos.disk_gb": "disk_gb"}

// ForKind is ents as an igloo of a workspace kind is held to (spec §12.18). A
// virtual machine has size ceilings of its own, as it needs more memory than a
// container; a part that no policy sets keeps the container's.
func ForKind(ents map[string]Field, kind string) map[string]Field {
	var sizes map[string]json.RawMessage
	if kind == "lxc" || kind == "" || json.Unmarshal(ents["workspace.vm_sizes"].Value, &sizes) != nil || len(sizes) == 0 {
		return ents
	}
	out := maps.Clone(ents)
	for key, part := range vmSizes {
		if raw, ok := sizes[part]; ok {
			f := out[key]
			f.Value = raw
			out[key] = f
		}
	}
	return out
}
