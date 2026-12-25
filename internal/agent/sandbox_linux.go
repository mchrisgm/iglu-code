package agent

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// landlockNet is the first Landlock version that also limits TCP: Linux 6.7.
// Proxmox VE 8.2 and later have it, switched off until the kernel is told to use it.
const landlockNet = 4

// What a guest's editor may read. No other part of the igloo is there for
// it: not the work folder, the owner's home, /etc/iglu or another process.
var (
	sandboxReads = []string{"/usr/lib/code-server", "/usr/lib/x86_64-linux-gnu", "/lib/x86_64-linux-gnu", "/usr/share/zoneinfo", "/etc/ssl/certs"}
	sandboxFiles = []string{"/etc/ld.so.cache", "/etc/localtime", "/etc/passwd", "/etc/group", "/etc/nsswitch.conf", "/etc/os-release", "/etc/ssl/openssl.cnf", "/usr/lib/os-release",
		"/dev/urandom", "/proc/cpuinfo", "/proc/meminfo", "/proc/stat", "/proc/version", "/proc/filesystems", "/proc/sys/vm/overcommit_memory"}
	sandboxRuns = []string{"/usr/lib/code-server/lib/node", "/lib64/ld-linux-x86-64.so.2"}
)

const (
	landlockRead  = unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR
	landlockWrite = unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE | unix.LANDLOCK_ACCESS_FS_MAKE_DIR | unix.LANDLOCK_ACCESS_FS_MAKE_REG |
		unix.LANDLOCK_ACCESS_FS_MAKE_SOCK | unix.LANDLOCK_ACCESS_FS_MAKE_SYM | unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE | unix.LANDLOCK_ACCESS_FS_REFER
	landlockAll = landlockRead | landlockWrite | unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK | unix.LANDLOCK_ACCESS_FS_MAKE_FIFO
)

// GuestEditor is `iglu-agent guest-editor` (spec §12.19), which systemd
// starts as root in a unit of its own: it takes everything from itself but a
// folder of its own and one port on the loopback, becomes the user uid, and
// runs code-server. It fails rather than run without one of these.
func GuestEditor(args []string) error {
	f := flag.NewFlagSet("guest-editor", flag.ContinueOnError)
	dir := f.String("dir", "", "the guest's folder")
	uid := f.Int("uid", 0, "the user to become")
	port := f.Uint64("port", 0, "the port on the loopback that the editor may use")
	role := f.String("role", "", "pair or watch, for the editor's own extensions")
	if err := f.Parse(args); err != nil {
		return err
	}
	if !filepath.IsAbs(*dir) || *uid < guestUID || *port == 0 || *port > 65535 || *role != agentapi.CollabPair && *role != agentapi.CollabWatch {
		return errors.New("-dir, -uid, -port and -role are needed")
	}
	runtime.LockOSThread() // what follows is this thread's, which then becomes code-server
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("no_new_privs: %w", err)
	}
	if err := landlock(*dir, *port); err != nil {
		return err
	}
	if err := errors.Join(syscall.Setgroups(nil), syscall.Setgid(*uid), syscall.Setuid(*uid)); err != nil {
		return fmt.Errorf("the user cannot be changed: %w", err)
	}
	env := []string{"HOME=" + *dir, "TMPDIR=" + filepath.Join(*dir, "tmp"), "XDG_RUNTIME_DIR=" + filepath.Join(*dir, "tmp"), "PATH=/nowhere", "LANG=C.UTF-8", "SHELL=/bin/false",
		"IGLU_COLLAB_ROLE=" + *role, "VSCODE_IPC_HOOK_CLI="}
	return syscall.Exec(sandboxRuns[0], append([]string{"node"}, guestEditorArgs(*dir)...), env) //nolint:gosec // a fixed program
}

func guestEditorArgs(dir string) []string {
	return []string{"/usr/lib/code-server", "--auth", "none", "--socket", filepath.Join(dir, "editor.sock"), "--config", filepath.Join(dir, "code-server.yaml"),
		"--user-data-dir", filepath.Join(dir, "editor"), "--extensions-dir", agentapi.CollabExtensions, "--disable-telemetry", "--disable-update-check",
		"--disable-workspace-trust", "--disable-getting-started-override", "--disable-file-downloads", "--disable-file-uploads", "--disable-proxy"}
}

// landlockABI is the version of this kernel's Landlock, if it is new enough.
func landlockABI() (int, error) {
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 || abi < landlockNet {
		return 0, fmt.Errorf("a guest's editor needs a kernel with Landlock %d or newer switched on; this one has %d (docs/admin/collaboration.md, step 4)", landlockNet, max(int(abi), 0))
	}
	return int(abi), nil
}

// EditorKernel is why GuestEditor cannot run on this kernel, if so.
func EditorKernel() error {
	_, err := landlockABI()
	return err
}

// landlock gives up every file but those above and dir, and every TCP port
// but port. A rule for something that is not there is left out.
// shortcut: Landlock has no rule for UDP, so a guest's editor can ask the igloo's resolver for names; limit it when Landlock can.
func landlock(dir string, port uint64) error {
	abi, err := landlockABI()
	if err != nil {
		return err
	}
	attr := unix.LandlockRulesetAttr{Handled_access_fs: landlockAll, Handled_access_net: unix.LANDLOCK_ACCESS_NET_BIND_TCP | unix.LANDLOCK_ACCESS_NET_CONNECT_TCP}
	if abi >= 5 {
		attr.Handled_access_fs |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	if abi >= 6 {
		attr.Scoped = unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL
	}
	set, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0) //nolint:gosec // the kernel's own interface
	if errno != 0 {
		return fmt.Errorf("landlock: %w", errno)
	}
	defer func() { _ = unix.Close(int(set)) }()
	allow := func(access uint64, names ...string) error {
		for _, name := range names {
			fd, err := unix.Open(name, unix.O_PATH|unix.O_CLOEXEC, 0)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return fmt.Errorf("landlock: %s: %w", name, err)
			}
			rule := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(fd)}                                                      //nolint:gosec // a file descriptor
			_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, set, unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0) //nolint:gosec // the kernel's own interface
			_ = unix.Close(fd)
			if errno != 0 {
				return fmt.Errorf("landlock: %s: %w", name, errno)
			}
		}
		return nil
	}
	const file = unix.LANDLOCK_ACCESS_FS_READ_FILE
	if err := errors.Join(allow(landlockRead, append(sandboxReads, agentapi.CollabExtensions)...), allow(file, sandboxFiles...),
		allow(file|unix.LANDLOCK_ACCESS_FS_EXECUTE, sandboxRuns...), allow(file|unix.LANDLOCK_ACCESS_FS_WRITE_FILE, "/dev/null"), allow(landlockRead|landlockWrite, dir)); err != nil {
		return err
	}
	rule := struct{ access, port uint64 }{unix.LANDLOCK_ACCESS_NET_CONNECT_TCP, port}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, set, 2 /* LANDLOCK_RULE_NET_PORT */, uintptr(unsafe.Pointer(&rule)), 0, 0, 0); errno != 0 { //nolint:gosec // the kernel's own interface
		return fmt.Errorf("landlock: port %d: %w", port, errno)
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, set, 0, 0); errno != 0 {
		return fmt.Errorf("landlock: %w", errno)
	}
	return nil
}
