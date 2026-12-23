package entitlements

import (
	"encoding/json"
	"testing"
)

func TestAVirtualMachineHasCeilingsOfItsOwn(t *testing.T) {
	field := func(raw string) Field { return Field{Value: json.RawMessage(raw)} }
	ents := map[string]Field{
		"igloos.cores": field("2"), "igloos.memory_mb": field("4096"), "igloos.disk_gb": field("20"),
		"workspace.vm_sizes": field(`{"cores": 8, "memory_mb": 0}`),
	}
	for kind, want := range map[string][3]string{"lxc": {"2", "4096", "20"}, "vm_linux": {"8", "0", "20"}} {
		got := ForKind(ents, kind)
		if have := [3]string{string(got["igloos.cores"].Value), string(got["igloos.memory_mb"].Value), string(got["igloos.disk_gb"].Value)}; have != want {
			t.Errorf("%s: %v, want %v", kind, have, want)
		}
	}
	if string(ents["igloos.cores"].Value) != "2" {
		t.Error("the container's own ceilings changed")
	}
}
