package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// diskUsageLimit bounds one walk, so a work folder with millions of files
// answers late rather than never.
const diskUsageLimit = 20 * time.Second

func (s *Server) diskUsage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), diskUsageLimit)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(measure(ctx, s.Git.WorkDir))
}

// measure adds up the disk space each folder directly inside dir takes, as
// du does: allocated blocks, symbolic links not followed, each hard link
// counted. It stops where ctx ends and says so.
func measure(ctx context.Context, dir string) agentapi.DiskUsage {
	out := agentapi.DiskUsage{Path: dir, Folders: []agentapi.FolderUsage{}, Complete: true}
	top, err := os.ReadDir(dir)
	if err != nil {
		return out // no work folder yet: nothing is used
	}
	var folders []agentapi.FolderUsage
	for _, e := range top {
		var size uint64
		_ = filepath.WalkDir(filepath.Join(dir, e.Name()), func(_ string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				out.Complete = false
				return filepath.SkipAll
			}
			if err != nil {
				return nil // unreadable: count what can be read
			}
			size += allocated(d)
			return nil
		})
		if e.IsDir() {
			folders = append(folders, agentapi.FolderUsage{Name: e.Name(), Bytes: size})
		} else {
			out.Rest += size
		}
	}
	slices.SortFunc(folders, func(a, b agentapi.FolderUsage) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), cmp.Compare(a.Name, b.Name))
	})
	for i, f := range folders {
		if i < agentapi.TopFolders {
			out.Folders = append(out.Folders, f)
		} else {
			out.Rest += f.Bytes
		}
	}
	return out
}

// allocated is the space an entry takes on disk.
func allocated(d fs.DirEntry) uint64 {
	info, err := d.Info()
	if err != nil {
		return 0
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Blocks) * 512 //nolint:gosec // st_blocks counts 512-byte units and is never negative
	}
	return uint64(info.Size()) //nolint:gosec // sizes are never negative
}
