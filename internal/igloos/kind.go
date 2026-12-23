package igloos

// What an igloo may be (spec §12.18), as its template says.
const (
	KindContainer = "lxc"
	KindLinuxVM   = "vm_linux"
	KindWindowsVM = "vm_windows"
)

// IsVM says whether an igloo of a kind is a virtual machine.
func IsVM(kind string) bool { return kind == KindLinuxVM || kind == KindWindowsVM }
