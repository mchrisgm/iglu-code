package agent

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// devHome is the dev user's home folder. dev controls every name in it, so
// the agent, running as root, reaches it only through an os.Root: a link dev
// plants can never lead a write, a removal or a change of owner out of it
// (#320, spec §31).
const devHome = "/home/dev"

// inHome reports whether p, an absolute path, is under dev's home, and its
// path relative to the home.
func inHome(p string) (string, bool) {
	rel, ok := strings.CutPrefix(p, devHome+"/")
	return rel, ok && rel != ""
}

// openHome opens dev's home under root.
func openHome(root string) (*os.Root, error) {
	return os.OpenRoot(filepath.Join(root, devHome))
}

// regular passes on an opened file only if it is a regular file. Open with
// O_NONBLOCK where dev can name the file, so a pipe there cannot block.
func regular(f *os.File, err error) (*os.File, error) {
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", f.Name())
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// holds says whether rel inside r is a regular file with exactly data. It
// does not wait on a pipe there: the caller's rename replaces that.
func holds(r *os.Root, rel string, data []byte) bool {
	f, err := regular(r.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	have, err := io.ReadAll(io.LimitReader(f, int64(len(data))+1))
	return err == nil && bytes.Equal(have, data)
}

// openBelow opens dir, a folder at or under home, through an os.Root on
// home: a link at dir or on the way to it that leads out of home is refused
// (os.OpenRoot(dir) would follow it), and so is every absolute link.
func openBelow(home, dir string) (*os.Root, error) {
	rel, err := filepath.Rel(home, dir)
	if err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return r.OpenRoot(rel)
}

// replaceIn writes data to rel inside r unless it already holds exactly
// that, through a new file with a random name renamed into place, and
// reports whether it wrote. A link at rel is replaced, never followed.
func replaceIn(r *os.Root, rel string, data []byte, mode os.FileMode) (bool, error) {
	if holds(r, rel, data) {
		return false, nil
	}
	return true, putIn(r, rel, data, mode, -1, -1)
}

// putIn is replaceIn for a file that uid and gid own; -1 is the agent.
func putIn(r *os.Root, rel string, data []byte, mode os.FileMode, uid, gid int) error {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(rel), "."+filepath.Base(rel)+".iglu-"+hex.EncodeToString(b[:]))
	f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if uid >= 0 {
		werr = errors.Join(werr, f.Chown(uid, gid))
	}
	err = errors.Join(werr, f.Chmod(mode), f.Close()) // Chmod: the mode passed through the umask
	if err == nil {
		err = r.Rename(tmp, rel)
	}
	if err != nil {
		_ = r.Remove(tmp)
		return fmt.Errorf("~/%s cannot be saved: %w", rel, err)
	}
	return nil
}

// removeIn removes rel inside r, a link itself rather than what it names,
// and reports whether there was one.
func removeIn(r *os.Root, rel string) (bool, error) {
	err := r.Remove(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// devDirs makes the folders under dev's home that the files go in as dev's,
// so ~/data stays dev's own folder while the files Iglu writes are root's.
// A folder already there must be a real folder, not a link.
func devDirs(root string, dirs ...string) error {
	r, err := openHome(root)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	info, err := r.Stat(".")
	if err != nil {
		return err
	}
	uid, gid, ok := ownerOf(info)
	if !ok {
		return errors.New("the dev user's home folder has no owner")
	}
	for _, d := range dirs {
		if err := r.Mkdir(d, 0o755); err == nil { //nolint:gosec // dev's own folders, readable like the home
			if err := lchown(r, d, uid, gid); err != nil {
				return err
			}
			continue
		} else if !errors.Is(err, fs.ErrExist) {
			return err
		}
		if info, err := r.Lstat(d); err != nil {
			return err
		} else if !info.IsDir() {
			return fmt.Errorf("~/%s is not a folder", d)
		}
	}
	return nil
}

// ownFolder makes dir, if it is missing, and gives it to uid and gid. An
// existing dir must be a real folder: a link there is refused, so a change
// of owner never reaches what it names.
func ownFolder(dir string, uid, gid int) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	return lchownPath(dir, uid, gid)
}
