package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// Exec runs a mount command with its arguments, never through a shell, and
// gives back what it printed when it fails.
func Exec(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput() //nolint:gosec // name is mount or umount; args are built from validated fields
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

var (
	// Host names and share or export paths, with no commas (the option
	// separator), control characters or dot-dot segments. SMB paths may
	// hold spaces, as Windows shares often do: mount takes the remote as
	// its own argument, never inside -o.
	smbRemote = regexp.MustCompile(`^//[A-Za-z0-9.-]+/[A-Za-z0-9._$/-][A-Za-z0-9._$/ -]*$`)
	nfsRemote = regexp.MustCompile(`^[A-Za-z0-9.-]+:/[A-Za-z0-9._/-]*$`)
	// SMB 3 only; vers=3 means 3.0 or newer.
	smbVersions = []string{"3", "3.0", "3.02", "3.1.1"}
)

// The container's dev user (1000) as the host sees it through the
// unprivileged offset of 100000 (spec §8.5).
const devID = "101000"

// path is where a drive goes on this node.
func (s *Server) path(d hostapi.Drive) (string, error) {
	p, err := d.Path()
	if err != nil || s.Root == "" {
		return p, err
	}
	return s.Root + strings.TrimPrefix(p, hostapi.DrivesRoot), nil
}

// mountArgs checks a mount request and builds mount's arguments.
func (s *Server) mountArgs(m hostapi.MountRequest, path string) ([]string, error) {
	if strings.Contains(m.Remote, "/../") || strings.HasSuffix(m.Remote, "/..") {
		return nil, errors.New("the remote cannot hold a .. segment")
	}
	access := m.Mode
	switch m.Type {
	case "smb":
		switch {
		case !smbRemote.MatchString(m.Remote):
			return nil, errors.New("an smb remote is //server/share[/subpath]")
		case !hostapi.ValidCredentialID(m.Credential):
			return nil, errors.New("an smb mount needs a credential put with put_credential")
		case !slices.Contains(smbVersions, m.SMBVersion):
			return nil, errors.New("the smb version must be 3, 3.0, 3.02 or 3.1.1")
		case m.NFSVersion != "" || m.Sec != "":
			return nil, errors.New("an smb mount takes no nfs version or sec")
		}
		file, dir := "0640", "0750"
		if m.Mode == "rw" {
			file, dir = "0660", "0770"
		}
		opts := []string{"vers=" + m.SMBVersion}
		if m.Seal {
			opts = append(opts, "seal") // sealing signs as well
		} else {
			opts = append(opts, "sign") // spec §8.1: signing is required
		}
		if m.NoDFS {
			opts = append(opts, "nodfs")
		}
		opts = append(opts, access, "credentials="+filepath.Join(s.Creds, m.Credential),
			"uid="+devID, "gid="+devID, "file_mode="+file, "dir_mode="+dir, "nosuid", "nodev", "noexec")
		return []string{"-t", "cifs", "-o", strings.Join(opts, ","), m.Remote, path}, nil
	case "nfs":
		switch {
		case !nfsRemote.MatchString(m.Remote):
			return nil, errors.New("an nfs remote is server:/export[/subpath]")
		case m.Credential != "" || m.SMBVersion != "" || m.Seal || m.NoDFS:
			return nil, errors.New("an nfs mount takes no credential, smb version, seal or dfs")
		case m.NFSVersion != "" && m.NFSVersion != "4.1" && m.NFSVersion != "4.2":
			return nil, errors.New("the nfs version must be 4.1 or 4.2")
		case m.Sec != "" && m.Sec != "sys" && m.Sec != "krb5":
			return nil, errors.New("sec must be sys or krb5")
		}
		var opts []string
		if m.NFSVersion != "" {
			opts = append(opts, "vers="+m.NFSVersion)
		}
		if m.Sec != "" {
			opts = append(opts, "sec="+m.Sec)
		}
		opts = append(opts, access, "nosuid", "nodev", "noexec")
		return []string{"-t", "nfs", "-o", strings.Join(opts, ","), m.Remote, path}, nil
	}
	return nil, errors.New("the type must be smb or nfs")
}

func (s *Server) mounted(path string) (bool, error) {
	mounts, err := ReadMounts(s.MountInfo)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(mounts, func(m hostapi.Mount) bool { return m.Path == path }), nil
}

func (s *Server) mountSource(w http.ResponseWriter, r *http.Request) {
	var m hostapi.MountRequest
	if !decode(w, r, &m) {
		return
	}
	// The credential is read once, by this mount; it never outlives the try.
	if hostapi.ValidCredentialID(m.Credential) {
		defer func() {
			if err := os.Remove(filepath.Join(s.Creds, m.Credential)); err != nil && !errors.Is(err, os.ErrNotExist) {
				slog.Error("a credential cannot be dropped after its mount", "id", m.Credential, "error", err.Error())
			}
		}()
	}
	path, err := s.path(m.Drive)
	if err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	args, err := s.mountArgs(m, path)
	if err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock() // one mount or unmount at a time, so two calls cannot both mount
	defer s.mu.Unlock()
	already, err := s.mounted(path)
	if err != nil {
		slog.Error("the mount table cannot be read", "error", err.Error())
		http.Error(w, "the mount table cannot be read", http.StatusInternalServerError)
		return
	}
	if !already {
		if err := os.MkdirAll(path, 0o755); err != nil { //nolint:gosec // a mount point the container user must traverse
			slog.Error("a mount point cannot be made", "path", path, "error", err.Error())
			http.Error(w, "the mount point cannot be made", http.StatusInternalServerError)
			return
		}
		if err := s.Run(r.Context(), "mount", args...); err != nil {
			refuse(w, r, http.StatusBadGateway, "the drive could not be mounted: "+err.Error())
			_ = os.Remove(path)
			return
		}
	}
	done(r, "path", path, "remote", m.Remote, "type", m.Type, "already", already)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(hostapi.Mounted{Path: path})
}

func (s *Server) unmountSource(w http.ResponseWriter, r *http.Request) {
	var d hostapi.Drive
	if !decode(w, r, &d) {
		return
	}
	path, err := s.path(d)
	if err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	mounted, err := s.mounted(path)
	if err != nil {
		slog.Error("the mount table cannot be read", "error", err.Error())
		http.Error(w, "the mount table cannot be read", http.StatusInternalServerError)
		return
	}
	if mounted {
		if err := s.Run(r.Context(), "umount", path); err != nil {
			refuse(w, r, http.StatusBadGateway, "the drive could not be unmounted: "+err.Error())
			return
		}
	}
	_ = os.Remove(path) // the empty mount point; a busy or missing one is left
	done(r, "path", path, "was_mounted", mounted)
	w.WriteHeader(http.StatusNoContent)
}
