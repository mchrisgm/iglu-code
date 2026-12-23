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

func (s *Server) mounted(path string) (bool, error) {
	mounts, err := ReadMounts(s.MountInfo, hostapi.DrivesRoot)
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
	args, err := hostapi.MountArgs(m, path, s.Creds, devID)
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
