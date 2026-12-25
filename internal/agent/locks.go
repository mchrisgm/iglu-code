package agent

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
)

// override is one user-level package manager file that, while the policy
// locks package configuration, Iglu keeps empty and root-owned so the
// system-wide file is what the tool uses (spec §9.3).
type override struct{ path, content string }

const lockNote = "Locked by Iglu policy: the registries come from the system-wide file."

// userOverrides are relative to the dev user's home. An XML tool needs a
// root element, so its file holds one. shortcut: gradle has no user-level
// file that only names repositories (its init.d is a folder of scripts), so
// it is left to the egress proxy, like a command-line --index-url.
var userOverrides = []override{
	{".pip/pip.conf", "# " + lockNote + "\n"},
	{".config/pip/pip.conf", "# " + lockNote + "\n"},
	{".config/uv/uv.toml", "# " + lockNote + "\n"},
	{".npmrc", "# " + lockNote + "\n"},
	{".condarc", "# " + lockNote + "\n"},
	{".m2/settings.xml", "<!-- " + lockNote + " -->\n<settings/>\n"},
	{".nuget/NuGet/NuGet.Config", "<!-- " + lockNote + " -->\n<configuration/>\n"},
	{".cargo/config.toml", "# " + lockNote + "\n"},
	{".config/go/env", ""}, // go's env file has no comment syntax
	{".Rprofile", "# " + lockNote + "\n"},
}

// windowsOverrides are the same in a Windows igloo, for the tools whose
// system-wide file windowsPackages has. Each is where the tool's own
// documentation says it reads: pip reads two.
var windowsOverrides = []override{
	{"pip/pip.ini", "# " + lockNote + "\n"},
	{"AppData/Roaming/pip/pip.ini", "# " + lockNote + "\n"},
	{"AppData/Roaming/uv/uv.toml", "# " + lockNote + "\n"},
	{".npmrc", "# " + lockNote + "\n"},
	{".condarc", "# " + lockNote + "\n"},
	{"AppData/Roaming/NuGet/NuGet.Config", "<!-- " + lockNote + " -->\n<configuration/>\n"},
	{".m2/settings.xml", "<!-- " + lockNote + " -->\n<settings/>\n"},
	{".cargo/config.toml", "# " + lockNote + "\n"},
	{"AppData/Roaming/go/env", ""},
	{"Documents/.Rprofile", "# " + lockNote + "\n"},
}

func (f Files) locked() []override {
	if f.Windows {
		return windowsOverrides
	}
	return userOverrides
}

// setAside is the suffix a user's own file gets when the lock arrives; it
// comes back when the lock goes.
const setAside = ".before-iglu-lock"

// lock writes the overrides (on) or removes them and puts back what was set
// aside (off). It answers the files it had to write, as "~/path".
func (f Files) lock(on bool) ([]string, error) {
	if !on {
		return nil, f.unlock()
	}
	return f.enforce(true)
}

// recheck puts back any override that was changed or removed, without
// keeping what it finds: that is the drift the policy reports.
func (f Files) recheck() ([]string, error) { return f.enforce(false) }

func (f Files) enforce(keep bool) ([]string, error) {
	home, err := os.OpenRoot(f.Home) // nothing it opens can lead out of the home folder
	if err != nil {
		return nil, err
	}
	defer func() { _ = home.Close() }()
	owner, err := home.Stat(".")
	if err != nil {
		return nil, err
	}
	var fixed []string
	var failed error
	for _, o := range f.locked() {
		if f.isOurs(home, o) {
			continue
		}
		// One file dev has made unwritable must not leave the rest unlocked.
		if err := f.put(home, o, owner, keep); err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		fixed = append(fixed, "~/"+o.path)
	}
	return fixed, failed
}

// put writes one override, clearing what is in its way.
func (f Files) put(home *os.Root, o override, owner fs.FileInfo, keep bool) error {
	// Folders first: a file or an outside link where a folder goes would fail
	// every look at the path below it.
	if err := mkdirs(home, filepath.Dir(o.path), owner); err != nil {
		return err
	}
	if err := f.clear(home, o.path, keep); err != nil {
		return err
	}
	file, err := home.OpenFile(o.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(o.content)
	if err == nil {
		err = file.Chmod(0o644) // the mode passes through the umask
	}
	if err == nil && f.Immutable != nil {
		_ = f.Immutable(file, true) // where the file system and capabilities allow
	}
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	return err
}

// isOurs says whether the override is in place: a plain file, owned by the
// agent, with exactly Iglu's content. dev can swap what is at the path, so
// the owner is read from the file opened, and a pipe is not waited on.
func (f Files) isOurs(home *os.Root, o override) bool {
	info, err := home.Lstat(o.path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	file, err := regular(home.OpenFile(o.path, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	if info, err = file.Stat(); err != nil || !ownedByAgent(info) {
		return false
	}
	have, err := io.ReadAll(io.LimitReader(file, int64(len(o.content))+1))
	return err == nil && bytes.Equal(have, []byte(o.content))
}

// clear makes way for an override: what is there is set aside (keep, and
// nothing set aside yet) or removed.
func (f Files) clear(home *os.Root, path string, keep bool) error {
	info, err := home.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode().IsRegular() {
		f.mutable(home, path)
	}
	if keep {
		if _, err := home.Lstat(path + setAside); errors.Is(err, fs.ErrNotExist) {
			return home.Rename(path, path+setAside)
		}
	}
	return home.RemoveAll(path)
}

// unlock removes the overrides that are Iglu's and puts back what the lock
// set aside.
func (f Files) unlock() error {
	home, err := os.OpenRoot(f.Home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // no home folder, so nothing was locked
	}
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	for _, o := range f.locked() {
		if f.isOurs(home, o) {
			f.mutable(home, o.path)
			if err := home.Remove(o.path); err != nil {
				return err
			}
		}
		if _, err := home.Lstat(o.path); !errors.Is(err, fs.ErrNotExist) {
			continue // the user's own file stays, and so does what was set aside
		}
		if err := home.Rename(o.path+setAside, o.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// mutable takes the immutable flag off a file so it can be replaced.
func (f Files) mutable(home *os.Root, path string) {
	if f.Immutable == nil {
		return
	}
	if file, err := regular(home.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)); err == nil {
		_ = f.Immutable(file, false)
		_ = file.Close()
	}
}

// mkdirs makes the folders of dir that are missing, owned like the home
// folder, so the user can still keep other files in them.
func mkdirs(home *os.Root, dir string, owner fs.FileInfo) error {
	uid, gid, owned := ownerOf(owner)
	at := ""
	for _, part := range strings.Split(filepath.ToSlash(dir), "/") {
		if part == "." || part == "" {
			continue
		}
		at = filepath.Join(at, part)
		if info, err := home.Stat(at); err == nil && info.IsDir() {
			continue // a folder, or a link to one inside the home folder
		}
		if err := home.RemoveAll(at); err != nil { // a file, or a link that leads out
			return err
		}
		if err := home.Mkdir(at, 0o755); err != nil { //nolint:gosec // like the user's other dot folders
			return err
		}
		if owned {
			if err := lchown(home, at, uid, gid); err != nil {
				return err
			}
		}
	}
	return nil
}

// lockState is whether package configuration is locked, and the drift
// found since Iglu last asked.
type lockState struct {
	sync.Mutex
	on    bool
	drift []string
}

// setLock writes or removes the overrides as apply-config says.
func (s *Server) setLock(on bool) error {
	s.locks.Lock()
	defer s.locks.Unlock()
	_, err := s.Files.lock(on)
	if err == nil || on { // a partly written lock is still rechecked
		s.locks.on = on
	}
	return err
}

// RecheckLocks puts back overrides that were changed or removed, and keeps
// their paths for GET /status (spec §9.3: every five minutes).
func (s *Server) RecheckLocks() {
	s.locks.Lock()
	defer s.locks.Unlock()
	if !s.locks.on {
		return
	}
	fixed, err := s.Files.recheck()
	if err != nil {
		slog.Error("locked package settings could not be checked", "error", err.Error())
	}
	for _, p := range fixed {
		if !slices.Contains(s.locks.drift, p) {
			s.locks.drift = append(s.locks.drift, p) // at most one entry per override
		}
	}
}

// takeDrift answers the drift found since it was last taken.
// shortcut: taken by GET /status, so drift found just before Iglu fails to
// record it is lost; the next recheck finds it again if it persists.
func (s *Server) takeDrift() []string {
	s.locks.Lock()
	defer s.locks.Unlock()
	d := s.locks.drift
	s.locks.drift = nil
	return d
}
