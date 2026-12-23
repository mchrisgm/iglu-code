package servers

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/mchrisgm/iglu-code/internal/atrest"
)

// CheckFolders reports the folders, by what they are for, that are not the
// ones the other servers use (spec §15.3): a file one server wrote would be
// missing on the next. The marker that Iglu keeps in each of its folders tells
// one from another of the same path. A server alone is not checked.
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
		id, err := atrest.Marker(dir)
		if err != nil {
			errs = append(errs, fmt.Errorf("the %s folder: %w", name, err))
			continue
		}
		marks[name] = id
		for _, o := range known {
			if theirs := o.Report.Folders[name]; !o.Here && theirs != "" && theirs != id {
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
