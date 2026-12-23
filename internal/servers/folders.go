package servers

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/google/uuid"
)

// markFile tells one folder from another of the same path.
const markFile = ".iglu-servers"

// CheckFolders reports the folders, by what they are for, that are not the
// ones the other servers use (spec §15.3): a file one server wrote would be
// missing on the next. A server alone is not checked.
func (s *Server) CheckFolders(folders map[string]string) error {
	known := s.Known()
	if len(known) < 2 {
		return nil
	}
	marks := map[string]string{}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(folders)) {
		dir := folders[name]
		if dir == "" {
			continue
		}
		id, err := mark(dir)
		if err != nil {
			errs = append(errs, fmt.Errorf("the %s folder: %w", name, err))
			continue
		}
		marks[name] = id
		for _, o := range known {
			if theirs := o.Report.Folders[name]; !o.Here && theirs != "" && id != "" && theirs != id {
				errs = append(errs, fmt.Errorf("the %s folder %s is not the one server %s uses; put it on storage that every Iglu server mounts", name, dir, o.Host))
				break
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folders = marks
	return errors.Join(errs...)
}

// mark reads what a folder is marked with, and marks it when nobody has. It
// is empty while there is no folder, and for the moment another server takes
// to write the mark.
func mark(dir string) (string, error) {
	path := filepath.Join(dir, markFile)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the operator's folder and a fixed name
	switch {
	case errors.Is(err, fs.ErrExist):
		raw, err := os.ReadFile(path) //nolint:gosec // as above
		return string(raw), err
	case errors.Is(err, fs.ErrNotExist): // nothing was put there yet
		return "", nil
	case err != nil:
		return "", err
	}
	id := uuid.NewString()
	_, err = f.WriteString(id)
	return id, errors.Join(err, f.Close())
}
