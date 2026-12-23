package agent

import (
	"archive/tar"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Work is the dev user's work folder, which "Move to new template" carries
// from one igloo to another as a tar stream through Iglu (spec §12.7).
type Work struct {
	Dir string
	// Owner is the dev user's uid and gid, which restored files get.
	Owner func() (uid, gid int, err error)
}

// DefaultWork is /home/dev/work, owned by dev.
func DefaultWork() Work {
	return Work{Dir: "/home/dev/work", Owner: func() (int, int, error) {
		dev, err := user.Lookup("dev")
		if err != nil {
			return 0, 0, err
		}
		uid, err := strconv.Atoi(dev.Uid)
		if err != nil {
			return 0, 0, err
		}
		gid, err := strconv.Atoi(dev.Gid)
		return uid, gid, err
	}}
}

// maxEntries is the most files, folders and links one restore unpacks
// (spec §31: every archive has a count limit). Iglu bounds the bytes.
var maxEntries = 2_000_000

// archive streams the work folder as a tar: folders, regular files and
// symbolic links, nothing else. The header agentapi.WorkBytesHeader says how
// many bytes of file content follow, so Iglu can refuse a folder over its
// cap before anything moves. ?without=node_modules leaves out every folder of
// that name (spec §25.3).
func (s *Server) archive(w http.ResponseWriter, r *http.Request) {
	// dev owns ~/work and everything in it, so it is read through an os.Root
	// opened on the home: a folder swapped for a link mid-walk cannot put a
	// root-only file in the copy (#335).
	root, err := openBelow(filepath.Dir(s.Work.Dir), s.Work.Dir)
	if errors.Is(err, fs.ErrNotExist) { // no work folder: an empty archive
		w.Header().Set("Content-Type", "application/x-tar")
		w.Header().Set(agentapi.WorkBytesHeader, "0")
		_ = tar.NewWriter(w).Close()
		return
	}
	without := r.URL.Query()["without"]
	leave := func(info fs.FileInfo) bool { return info.IsDir() && slices.Contains(without, info.Name()) }
	var total int64
	if err == nil {
		defer func() { _ = root.Close() }()
		err = walkRoot(root, ".", func(_ string, info fs.FileInfo) error {
			if leave(info) {
				return fs.SkipDir
			}
			if info.Mode().IsRegular() {
				total += info.Size()
			}
			return nil
		})
	}
	if err != nil {
		http.Error(w, "the work folder cannot be read: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set(agentapi.WorkBytesHeader, strconv.FormatInt(total, 10))
	tw := tar.NewWriter(w)
	err = walkRoot(root, ".", func(name string, info fs.FileInfo) error {
		if err := r.Context().Err(); err != nil {
			return err
		}
		if leave(info) {
			return fs.SkipDir
		}
		return addToTar(tw, root, name, info)
	})
	if err == nil {
		err = tw.Close()
	}
	if err != nil {
		// The status is sent: cutting the stream short is how Iglu learns.
		slog.Error("the work folder could not be archived", "event", "agent.archive_failed", "error", err.Error())
		panic(http.ErrAbortHandler)
	}
}

// walkRoot calls fn for everything under dir in root, a folder before what
// is in it, names in order, links not followed. fs.SkipDir from fn skips a
// folder. Not fs.WalkDir over root.FS(), which refuses names that are not
// UTF-8.
func walkRoot(root *os.Root, dir string, fn func(name string, info fs.FileInfo) error) error {
	f, err := root.Open(dir)
	if err != nil {
		return vanished(err)
	}
	entries, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil {
		return vanished(err)
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	for _, e := range entries {
		name := filepath.Join(dir, e.Name())
		info, err := root.Lstat(name) // not e.Info(), which goes by path
		if err == nil {
			err = fn(name, info)
		}
		if errors.Is(err, fs.SkipDir) {
			continue
		}
		if err != nil {
			if err = vanished(err); err != nil {
				return err
			}
			continue
		}
		if info.IsDir() {
			if err := walkRoot(root, name, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

// vanished drops the error for a file or folder that went away during a
// walk: the igloo keeps running, so only that entry is left out (#334).
func vanished(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// addToTar adds one entry. It opens a file before writing its header, so a
// vanished one leaves nothing in the stream.
func addToTar(tw *tar.Writer, root *os.Root, name string, info fs.FileInfo) error {
	var f *os.File
	var err error
	link := ""
	switch mode := info.Mode(); {
	case mode&fs.ModeSymlink != 0:
		if link, err = root.Readlink(name); err != nil {
			return err
		}
	case mode.IsRegular():
		// dev can swap it for a pipe after the walk saw a file: do not wait on one
		if f, err = regular(root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)); err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
	case !mode.IsDir():
		return nil // sockets, pipes and devices stay behind
	}
	hdr, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	hdr.Name = filepath.ToSlash(name)
	if info.IsDir() {
		hdr.Name += "/"
	}
	hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if f != nil {
		_, err = io.CopyN(tw, f, hdr.Size)
	}
	return err
}

// restore unpacks a tar from archive into the work folder, as the dev
// user's files. It refuses names outside the folder, writing through a
// symbolic link, replacing anything already there, and every entry type
// but folders, files and symbolic links.
func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	uid, gid, err := s.Work.Owner()
	if err == nil {
		err = ownFolder(s.Work.Dir, uid, gid)
	}
	if err != nil {
		http.Error(w, "the work folder cannot be prepared: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	got, err := untar(r.Body, s.Work.Dir, uid, gid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(got)
}

func untar(r io.Reader, dir string, uid, gid int) (agentapi.Restored, error) {
	var got agentapi.Restored
	// dev owns the work folder, so every step goes through an os.Root: a
	// link swapped in mid-restore still cannot lead out of it (#320), and
	// one swapped in for the folder itself is not followed out (#332).
	root, err := openBelow(filepath.Dir(dir), dir)
	if err != nil {
		return got, err
	}
	defer func() { _ = root.Close() }()
	tr := tar.NewReader(r)
	for entries := 0; ; entries++ {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return got, nil
		}
		if err != nil {
			return got, fmt.Errorf("the archive cannot be read: %w", err)
		}
		if entries == maxEntries {
			return got, fmt.Errorf("the work folder holds more than %d files, folders and links", maxEntries)
		}
		name, err := within(root, hdr.Name)
		if err != nil {
			return got, err
		}
		mode := fs.FileMode(hdr.Mode).Perm() //nolint:gosec // a tar mode; only the permission bits are kept
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.Mkdir(name, mode|0o700); err != nil && !isDir(root, name) {
				return got, err
			}
		case tar.TypeReg:
			n, err := writeNew(root, name, tr, mode)
			if err != nil {
				return got, err
			}
			got.Files++
			got.Bytes += n
		case tar.TypeSymlink:
			if err := root.Symlink(hdr.Linkname, name); err != nil {
				return got, err
			}
		default:
			return got, fmt.Errorf("%s: only folders, files and symbolic links are restored", hdr.Name)
		}
		if err := lchown(root, name, uid, gid); err != nil {
			return got, err
		}
		if hdr.Typeflag != tar.TypeSymlink {
			_ = root.Chtimes(name, hdr.ModTime, hdr.ModTime)
		}
	}
}

// within is where name goes under root, refusing a name that leaves it or
// passes through a symbolic link.
func within(root *os.Root, name string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(name))
	if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%s: the name leaves the work folder", name)
	}
	dir := "."
	for _, part := range strings.Split(filepath.Dir(clean), string(filepath.Separator)) {
		if part == "." {
			continue
		}
		dir = filepath.Join(dir, part)
		if info, err := root.Lstat(dir); err == nil && !info.IsDir() {
			return "", fmt.Errorf("%s: the name passes through a link or a file", name)
		}
	}
	return clean, nil
}

// writeNew writes a file that must not exist yet.
func writeNew(root *os.Root, name string, r io.Reader, mode fs.FileMode) (int64, error) {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return n, err
}

func isDir(root *os.Root, name string) bool {
	info, err := root.Lstat(name)
	return err == nil && info.IsDir()
}
