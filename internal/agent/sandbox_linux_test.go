package agent

import (
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// inside is what a guest's editor tries, in a process of its own: Landlock
// cannot be taken off again. It runs as TestAGuestsEditorReachesOnlyItsOwn.
func inside(dir string, port, other int) []string {
	runtime.LockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return []string{err.Error()}
	}
	if err := landlock(dir, uint64(port)); err != nil { //nolint:gosec // a port
		return []string{err.Error()}
	}
	connect := func(port int) error {
		fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)
		if err != nil {
			return err
		}
		defer func() { _ = unix.Close(fd) }()
		return unix.Connect(fd, &unix.SockaddrInet4{Port: port, Addr: [4]byte{127, 0, 0, 1}})
	}
	var wrong []string
	refused := func(what string, err error) {
		if !errors.Is(err, unix.EACCES) && !errors.Is(err, unix.EPERM) {
			wrong = append(wrong, what+": "+errText(err))
		}
	}
	allowed := func(what string, err error) {
		if err != nil {
			wrong = append(wrong, what+": "+err.Error())
		}
	}
	allowed("its own folder", os.WriteFile(filepath.Join(dir, "mine"), []byte("x"), 0o600)) //nolint:gosec // G703: the test's own folder
	allowed("its own port", connect(port))
	_, err := os.ReadFile(filepath.Join(filepath.Dir(dir), "owners")) //nolint:gosec // G703: as above
	refused("a file beside its folder", err)
	_, err = os.ReadDir(filepath.Dir(dir))
	refused("the folder above", err)
	_, err = os.ReadFile("/proc/self/environ")
	refused("/proc", err)
	_, err = os.ReadFile("/etc/passwd-")
	refused("a file of the system", err)
	refused("another port", connect(other))
	refused("a new file elsewhere", os.WriteFile(filepath.Join(filepath.Dir(dir), "new"), nil, 0o600)) //nolint:gosec // G703: as above
	refused("running a shell", unix.Exec("/bin/sh", []string{"sh", "-c", "exit 0"}, nil))
	return wrong
}

func errText(err error) string {
	if err == nil {
		return "it may"
	}
	return err.Error()
}

func TestAGuestsEditorReachesOnlyItsOwn(t *testing.T) {
	if dir := os.Getenv("IGLU_TEST_SANDBOX"); dir != "" {
		port, _ := strconv.Atoi(os.Getenv("IGLU_TEST_PORT"))
		other, _ := strconv.Atoi(os.Getenv("IGLU_TEST_OTHER"))
		if wrong := inside(dir, port, other); wrong != nil {
			t.Fatal(strings.Join(wrong, "\n"))
		}
		return
	}
	if abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION); errno != 0 || abi < landlockNet {
		t.Skipf("this kernel has Landlock %d (%v), and the editor needs %d", int(abi), errno, landlockNet)
	}
	above := t.TempDir()
	dir := filepath.Join(above, "guest")
	if err := errors.Join(os.Mkdir(dir, 0o700), os.WriteFile(filepath.Join(above, "owners"), []byte("secret"), 0o600)); err != nil {
		t.Fatal(err)
	}
	var ports []string
	for range 2 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = ln.Close() }()
		ports = append(ports, strconv.Itoa(ln.Addr().(*net.TCPAddr).Port))
	}
	c := exec.Command(os.Args[0], "-test.run=^TestAGuestsEditorReachesOnlyItsOwn$") //nolint:gosec // this test again
	c.Env = append(os.Environ(), "IGLU_TEST_SANDBOX="+dir, "IGLU_TEST_PORT="+ports[0], "IGLU_TEST_OTHER="+ports[1])
	if out, err := c.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

func TestAGuestsEditorNeedsAUserOfItsOwn(t *testing.T) {
	for _, args := range [][]string{
		{"-dir", "relative", "-uid", "60600", "-port", "41980", "-role", "pair"},
		{"-dir", "/x", "-uid", "0", "-port", "41980", "-role", "pair"},
		{"-dir", "/x", "-uid", "1000", "-port", "41980", "-role", "pair"},
		{"-dir", "/x", "-uid", "60600", "-role", "pair"},
		{"-dir", "/x", "-uid", "60600", "-port", "41980", "-role", "support"},
	} {
		if GuestEditor(args) == nil {
			t.Errorf("%v runs", args)
		}
	}
}
