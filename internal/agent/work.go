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
	"strconv"
	"strings"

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

// archive streams the work folder as a tar: folders, regular files and
// symbolic links, nothing else. The header agentapi.WorkBytesHeader says how
// many bytes of file content follow, so Iglu can refuse a folder over its
// cap before anything moves.
func (s *Server) archive(w http.ResponseWriter, r *http.Request) {
	var total int64
	err := filepath.WalkDir(s.Work.Dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return vanished(err)
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return vanished(err)
			}
			total += info.Size()
		}
		return nil
	})
	if err != nil {
		http.Error(w, "the work folder cannot be read: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set(agentapi.WorkBytesHeader, strconv.FormatInt(total, 10))
	tw := tar.NewWriter(w)
	err = filepath.WalkDir(s.Work.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == s.Work.Dir {
			return vanished(err)
		}
		if err := r.Context().Err(); err != nil {
			return err
		}
		return vanished(addToTar(tw, s.Work.Dir, path, d))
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

// vanished drops the error for a file or folder that went away during a
// walk: the igloo keeps running, so only that entry is left out (#334). A
// work folder that does not exist is an empty archive the same way.
func vanished(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// addToTar adds one entry. It opens a file before writing its header, so a
// vanished one leaves nothing in the stream.
func addToTar(tw *tar.Writer, root, path string, d fs.DirEntry) error {
	info, err := d.Info()
	if err != nil {
		return err
	}
	link := ""
	switch {
	case d.Type()&fs.ModeSymlink != 0:
		if link, err = os.Readlink(path); err != nil {
			return err
		}
	case d.IsDir(), d.Type().IsRegular():
	default:
		return nil // sockets, pipes and devices stay behind
	}
	hdr, err := tar.FileInfoHeader(info, link)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	hdr.Name = filepath.ToSlash(rel)
	if d.IsDir() {
		hdr.Name += "/"
	}
	hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
	if !d.Type().IsRegular() {
		return tw.WriteHeader(hdr)
	}
	f, err := os.Open(path) //nolint:gosec // a path the walk found inside the work folder
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = io.CopyN(tw, f, hdr.Size)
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
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return got, nil
		}
		if err != nil {
			return got, fmt.Errorf("the archive cannot be read: %w", err)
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
		if err := root.Lchown(name, uid, gid); err != nil {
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
