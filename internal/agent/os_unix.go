//go:build !windows

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// This file has what the agent does in its own way on Linux; os_windows.go has
// the same names for Windows igloos (spec §12.18).

const (
	noFollow   = syscall.O_NOFOLLOW
	onlyFolder = syscall.O_DIRECTORY
)

// GitSocket is where the agent answers git-credential-iglu (spec §10). The
// template's provisioning makes /run/iglu; the agent makes the socket
// root:dev 0660, so only the igloo's own user can ask.
const GitSocket = "/run/iglu/git.sock"

// ownerOf is who owns a file.
func ownerOf(info fs.FileInfo) (uid, gid int, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

// ownedByAgent says whether the agent made the file.
func ownedByAgent(info fs.FileInfo) bool {
	uid, _, ok := ownerOf(info)
	return ok && uid == os.Getuid()
}

// changedAt is when a file or anything about it last changed.
func changedAt(info fs.FileInfo) time.Time {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}
	}
	return time.Unix(st.Ctim.Unix())
}

func lchown(r *os.Root, name string, uid, gid int) error { return r.Lchown(name, uid, gid) }

func lchownPath(name string, uid, gid int) error { return os.Lchown(name, uid, gid) }

func chown(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }

// shortName is for Windows, whose files have a second name.
func shortName(string) bool { return false }

// editorUser is code-server's User folder in dev's home, where the person's
// own settings, key bindings and snippets are.
const editorUser = ".local/share/code-server/User"

// onDisk is where a path that Iglu names is, under root.
func onDisk(root, name string) string { return filepath.Join(root, name) }

// deviceOf is a terminal's device number as /proc/<pid>/stat has it.
func deviceOf(tty string) (uint64, bool) {
	var st unix.Stat_t
	if !strings.HasPrefix(tty, "/dev/") || unix.Stat(tty, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFCHR {
		return 0, false
	}
	major, minor := uint64(unix.Major(st.Rdev)), uint64(unix.Minor(st.Rdev))
	return minor&0xff | major<<8 | minor&^0xff<<12, true
}

// listenCommands makes the socket that the shell hook sends to. Each Read is one
// message.
func listenCommands(socket string, group int) (io.ReadCloser, error) {
	if err := os.MkdirAll(filepath.Dir(socket), 0o755); err != nil { //nolint:gosec // /run/iglu holds other files dev reads
		return nil, err
	}
	_ = os.Remove(socket) // left by the last run
	ln, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: socket, Net: "unixgram"})
	if err != nil {
		return nil, err
	}
	if err = os.Chown(socket, -1, group); err == nil {
		err = os.Chmod(socket, 0o620) //nolint:gosec // G302: the dev group must write to the socket; it cannot read it
	}
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	return ln, nil
}

// diskSpace is the size of the file system root is on, and what is used of it.
func diskSpace(root string) (total, used uint64) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(root, &fs); err != nil {
		return 0, 0
	}
	bsize := uint64(fs.Bsize) //nolint:gosec // block sizes are positive
	return fs.Blocks * bsize, (fs.Blocks - fs.Bfree) * bsize
}

// AsDev runs argv as the dev user in dir with a plain environment and no
// input, and returns the last of what it printed. When ctx ends, everything
// in its process group is killed.
func AsDev(ctx context.Context, dir string, argv []string) ([]byte, error) {
	dev, err := user.Lookup("dev")
	if err != nil {
		return nil, err
	}
	uid, _ := strconv.ParseUint(dev.Uid, 10, 32)
	gid, _ := strconv.ParseUint(dev.Gid, 10, 32)
	return runGroup(ctx, dir, argv, &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)})
}

// runGroup is AsDev for the user cred names, or for the agent's own.
func runGroup(ctx context.Context, dir string, argv []string, cred *syscall.Credential) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // argv is built in this file from checked requests
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + rootPath, "HOME=" + devHome, "USER=dev", "LOGNAME=dev", "SHELL=/bin/bash", "LANG=C.UTF-8"}
	var out outputTail
	cmd.Stdout, cmd.Stderr = &out, &out
	err := runAs(cmd, cred)
	return out, err
}

// runAs runs cmd as cred in a process group of its own, all of which is
// killed when the command's context ends.
func runAs(cmd *exec.Cmd, cred *syscall.Credential) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred, Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	// A program it left running keeps the output open; that is not waited for.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); !errors.Is(err, exec.ErrWaitDelay) {
		return err
	}
	return nil
}

// StopDev ends every program of the dev user, and Docker with its containers,
// and keeps the services from starting them again.
func StopDev(ctx context.Context) error {
	uid, _, err := DevOwner()
	if err != nil {
		return err
	}
	units := []string{"stop", "docker.socket", "docker.service", "containerd.service"}
	for _, u := range appUnits {
		units = append(units, u)
	}
	_ = exec.CommandContext(ctx, "systemctl", units...).Run() //nolint:gosec // fixed unit names; one that is not there is fine
	return stopAll("/proc", uid, syscall.Kill)
}

// DefaultGit clones into /home/dev/work as the dev user.
func DefaultGit() Git {
	work := "/home/dev/work"
	return Git{WorkDir: work, Owner: DevOwner, Run: func(ctx context.Context, argv, env []string, watch io.Writer) ([]byte, error) {
		dev, err := user.Lookup("dev")
		if err != nil {
			return nil, err
		}
		uid, _ := strconv.ParseUint(dev.Uid, 10, 32)
		gid, _ := strconv.ParseUint(dev.Gid, 10, 32)
		if err := ownFolder(work, int(uid), int(gid)); err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...) //nolint:gosec // argv is built by clone from a checked request
		cmd.Env, cmd.Dir = env, work
		var out bytes.Buffer
		both := io.Writer(&out)
		if watch != nil {
			both = io.MultiWriter(&out, watch)
		}
		// One writer for both, so exec writes to it from one goroutine.
		cmd.Stdout, cmd.Stderr = both, both
		err = runAs(cmd, &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}) // a repository's filters are dev's programs
		return out.Bytes(), err
	}}
}

// onTmpfs refuses a folder that is not in memory, so a secret never lands
// on a disk that snapshots and backups copy.
func onTmpfs(dir string) error {
	var fs unix.Statfs_t
	if err := unix.Statfs(dir, &fs); err != nil {
		return err
	}
	if fs.Type != unix.TMPFS_MAGIC {
		return fmt.Errorf("%s is not on tmpfs, so secrets would reach the disk", dir)
	}
	return nil
}

// allocated is the space an entry takes on disk.
func allocated(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Blocks) * 512 //nolint:gosec // st_blocks counts 512-byte units and is never negative
	}
	return uint64(info.Size()) //nolint:gosec // sizes are never negative
}

// fsImmutableFL is FS_IMMUTABLE_FL from linux/fs.h.
const fsImmutableFL = 0x00000010

// immutable sets or clears FS_IMMUTABLE_FL on an open file, as chattr +i
// does, without following a path.
func immutable(f *os.File, on bool) error {
	fd := int(f.Fd()) //nolint:gosec // file descriptors fit an int
	flags, err := unix.IoctlGetUint32(fd, unix.FS_IOC_GETFLAGS)
	if err != nil {
		return err
	}
	if on {
		flags |= fsImmutableFL
	} else {
		flags &^= fsImmutableFL
	}
	return unix.IoctlSetPointerInt(fd, unix.FS_IOC_SETFLAGS, int(flags))
}

// outputTail keeps the last tailSize bytes written to it.
type outputTail []byte

const tailSize = 64 << 10

func (t *outputTail) Write(p []byte) (int, error) {
	*t = append(*t, p...)
	if over := len(*t) - tailSize; over > 0 {
		*t = slices.Delete(*t, 0, over)
	}
	return len(p), nil
}

// stopAll kills the processes of uid until there are none: one may start
// another meanwhile.
func stopAll(proc string, uid int, kill func(int, syscall.Signal) error) error {
	want := strconv.Itoa(uid)
	for try := range 50 {
		left := 0
		dirs, err := filepath.Glob(filepath.Join(proc, "[0-9]*"))
		if err != nil {
			return err
		}
		for _, d := range dirs {
			pid, err := strconv.Atoi(filepath.Base(d))
			if err != nil {
				continue
			}
			// Not the folder's owner: that is root for a program that hides itself.
			var mine, ended bool
			for line := range strings.Lines(readText(filepath.Join(d, "status"))) {
				if v, ok := strings.CutPrefix(line, "Uid:"); ok {
					mine = slices.Contains(strings.Fields(v), want)
				} else if v, ok := strings.CutPrefix(line, "State:"); ok {
					ended = strings.HasPrefix(strings.TrimSpace(v), "Z") // it waits to be read
				}
			}
			if mine && !ended {
				left++
				_ = kill(pid, syscall.SIGKILL)
			}
		}
		if left == 0 {
			return nil
		}
		if try > 0 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	return errors.New("the dev user's programs do not stop")
}
