package igloos

import "github.com/mchrisgm/iglu-code/internal/entitlements"

// What an igloo can be (spec §12.18), as in templates.kind and
// igloos.workspace_kind.
const (
	KindContainer = entitlements.KindContainer
	KindLinuxVM   = entitlements.KindLinuxVM
	KindWindowsVM = entitlements.KindWindowsVM
)

// IsVM says whether an igloo of a kind is a virtual machine.
func IsVM(kind string) bool { return kind == KindLinuxVM || kind == KindWindowsVM }
