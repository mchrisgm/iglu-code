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
	// dev owns ~/work and everything in it, and the agent is root: read it
	// through an os.Root opened on the home, as the work archive is (#335).
	root, err := openBelow(filepath.Dir(dir), dir)
	if err != nil {
		return out // no work folder yet, or a link out of the home: nothing is used
	}
	defer func() { _ = root.Close() }()
	var folders []agentapi.FolderUsage
	for _, name := range names(root) {
		info, err := root.Lstat(name)
		if err != nil {
			continue
		}
		size := allocated(info)
		if info.IsDir() {
			addUp(ctx, root, name, maxDepth, &size, &out.Complete)
			folders = append(folders, agentapi.FolderUsage{Name: name, Bytes: size})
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

// maxDepth is how many folders deep disk usage is counted. Every level holds
// a folder open, and dev can nest folders without end.
const maxDepth = 256

// addUp adds what is in the folder name of parent to size, at most depth
// folders down. Each folder is held open as its own root, so an entry costs
// one lookup however deep it is and nothing is reached by path.
func addUp(ctx context.Context, parent *os.Root, name string, depth int, size *uint64, complete *bool) {
	if ctx.Err() != nil || depth == 0 {
		*complete = false
		return
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return // unreadable: count what can be read
	}
	defer func() { _ = dir.Close() }()
	for _, n := range names(dir) {
		if ctx.Err() != nil {
			*complete = false
			return
		}
		info, err := dir.Lstat(n)
		if err != nil {
			continue
		}
		*size += allocated(info)
		if info.IsDir() {
			addUp(ctx, dir, n, depth-1, size, complete)
		}
	}
}

// names are the entries of a root's top folder; what cannot be read is left out.
func names(root *os.Root) []string {
	f, err := root.Open(".")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	out, _ := f.Readdirnames(-1)
	return out
}

// allocated is the space an entry takes on disk.
func allocated(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Blocks) * 512 //nolint:gosec // st_blocks counts 512-byte units and is never negative
	}
	return uint64(info.Size()) //nolint:gosec // sizes are never negative
}
