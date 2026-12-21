package learning

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"

	"github.com/mchrisgm/iglu-code/releasenotes"
)

// Note is one release note as "What's new" shows it (spec §29.1, §15.4).
type Note struct {
	Version  string `yaml:"version"`
	ID       string `yaml:"id"`
	Title    string `yaml:"title"`
	Body     string `yaml:"body"`
	Requires string `yaml:"requires"`
	// Tutorial is about the feature, offered with the note (spec §29.3).
	Tutorial string `yaml:"tutorial"`
}

// Notes are the release notes embedded in the server, newest release first,
// parsed and checked once.
var Notes = sync.OnceValues(func() ([]Note, error) { return parseNotes(releasenotes.YAML) })

func parseNotes(src []byte) ([]Note, error) {
	var notes []Note
	d := yaml.NewDecoder(bytes.NewReader(src))
	d.KnownFields(true)
	if err := d.Decode(&notes); err != nil {
		return nil, fmt.Errorf("release notes: %w", err)
	}
	ids := map[string]bool{}
	var errs []error
	for i, n := range notes {
		switch {
		case n.ID == "" || n.Title == "" || n.Body == "":
			errs = append(errs, fmt.Errorf("release note %d: id, title and body are required", i))
		case ids[n.ID]:
			errs = append(errs, fmt.Errorf("release note %s: id used twice", n.ID))
		case !validVersion(n.Version):
			errs = append(errs, fmt.Errorf("release note %s: version %q is not MAJOR.MINOR.PATCH", n.ID, n.Version))
		case i > 0 && compareVersions(n.Version, notes[i-1].Version) > 0:
			errs = append(errs, fmt.Errorf("release note %s: notes must run newest release first", n.ID))
		}
		if err := checkExpr(n.Requires); err != nil {
			errs = append(errs, fmt.Errorf("release note %s: requires: %w", n.ID, err))
		}
		ids[n.ID] = true
	}
	return notes, errors.Join(errs...)
}

// LatestNotes is the newest release that has notes: what a person has seen
// once they have seen everything.
func LatestNotes(notes []Note) string {
	if len(notes) == 0 {
		return ""
	}
	return notes[0].Version
}

// WhatsNew is the notes of releases newer than seen that the person can use.
func WhatsNew(notes []Note, seen string, f Facts) []Note {
	out := []Note{}
	for _, n := range notes {
		if (seen == "" || compareVersions(n.Version, seen) > 0) && Holds(n.Requires, f) {
			out = append(out, n)
		}
	}
	return out
}

func validVersion(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if _, err := strconv.ParseUint(p, 10, 32); err != nil {
			return false
		}
	}
	return true
}

// compareVersions orders MAJOR.MINOR.PATCH versions; an invalid one sorts
// first, so a bad stored value shows everything rather than nothing.
func compareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	if !validVersion(a) || !validVersion(b) {
		return strings.Compare(boolKey(validVersion(a)), boolKey(validVersion(b)))
	}
	for i := range 3 {
		x, _ := strconv.ParseUint(pa[i], 10, 32)
		y, _ := strconv.ParseUint(pb[i], 10, 32)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func boolKey(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
