package hostd

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// mounted is where pct mount says it put a container's disk.
var mounted = regexp.MustCompile(`in '(/[^']*)'`)

// viewFiles is view_files: the read-only viewer of a stopped igloo (spec
// §15.2). The disk is mounted with pct mount, read through an os.Root and
// unmounted again; nothing of the container runs. The caller says the
// container is stopped.
func (s *Server) viewFiles(w http.ResponseWriter, r *http.Request) {
	var v hostapi.View
	if !decode(w, r, &v) {
		return
	}
	if err := v.Check(); err != nil {
		refuse(w, r, http.StatusBadRequest, err.Error())
		return
	}
	s.mu.Lock() // one mount of a disk at a time
	defer s.mu.Unlock()
	vmid := strconv.Itoa(v.VMID)
	out, err := s.Output(r.Context(), "pct", "mount", vmid)
	if err != nil {
		refuse(w, r, http.StatusBadGateway, "the container's disk cannot be mounted: "+err.Error())
		return
	}
	// The unmount outlives a caller who hangs up: a disk left mounted keeps the container locked.
	defer func() {
		if err := s.Run(context.WithoutCancel(r.Context()), "pct", "unmount", vmid); err != nil {
			slog.ErrorContext(r.Context(), "hostd.unmount_failed", "vmid", v.VMID, "error", err.Error())
		}
	}()
	// The Proxmox manual does not name the path (D-403), so read it, with its usual place to fall back on.
	rootfs := filepath.Join("/var/lib/lxc", vmid, "rootfs")
	if m := mounted.FindSubmatch(out); m != nil {
		rootfs = string(m[1])
	}
	viewed, err := view(rootfs, v)
	if refused, ok := errors.AsType[*agentapi.Refused](err); ok {
		refuse(w, r, refused.Status, refused.Message)
		return
	}
	if err != nil {
		refuse(w, r, http.StatusNotFound, "the home folder cannot be opened")
		return
	}
	done(r, "vmid", v.VMID, "path", v.Path)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(viewed)
}

func view(rootfs string, v hostapi.View) (hostapi.Viewed, error) {
	var out hostapi.Viewed
	root, err := os.OpenRoot(rootfs)
	if err != nil {
		return out, err
	}
	defer func() { _ = root.Close() }()
	// OpenRoot under root refuses a home that is a link out of the disk.
	home, err := root.OpenRoot("home/dev")
	if err != nil {
		return out, err
	}
	defer func() { _ = home.Close() }()
	rel := path.Clean("/" + v.Path)[1:]
	if rel == "" {
		rel = "."
	}
	if v.Read {
		f, err := agentapi.ViewFile(home, rel, agentapi.MaxFileBytes)
		out.File = &f
		return out, err
	}
	l, err := agentapi.ViewDir(home, rel)
	out.Listing = &l
	return out, err
}
