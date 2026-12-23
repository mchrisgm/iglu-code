package store

import (
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/mchrisgm/iglu-code/migrations"
)

// A server that goes back one release, or that waits for its turn, runs on
// the schema of the next one (spec §15.4).
func TestAnOlderReleaseStartsOnANewerSchema(t *testing.T) {
	pool := openTestPool(t)
	if err := prepare(t.Context(), pool, withExtraMigration(t)); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(t.Context(), pool); err != nil {
		t.Errorf("the older release does not start: %v", err)
	}
	if err := CheckMigrations(t.Context(), pool); err != nil {
		t.Errorf("the older release is not ready: %v", err)
	}
}

func TestMigrationsSayWhatIsPendingAndWhatTheyTakeAway(t *testing.T) {
	pool := openTestPool(t)
	if err := Prepare(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	fsys := withExtraMigration(t).(fstest.MapFS)
	fsys["99998_gone.sql"] = &fstest.MapFile{Data: []byte("-- Nothing reads it since the release before.\n-- contract: v1.3.0\n\n-- +goose Up\nDROP TABLE settings;\n")}
	all, err := listMigrations(t.Context(), pool, fsys)
	if err != nil {
		t.Fatal(err)
	}
	pending := slices.DeleteFunc(all, func(m Migration) bool { return m.Applied })
	want := []Migration{{Name: "99998_gone.sql", Needs: "v1.3.0"}, {Name: "99999_newer.sql"}}
	if !slices.Equal(pending, want) {
		t.Errorf("pending = %+v, want %+v", pending, want)
	}
}

// takesAway is what the release before could still use or be stopped by.
// It cannot see a constraint that became narrower; a review has to.
var takesAway = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bDROP\s+(TABLE|COLUMN|VIEW|MATERIALIZED|TYPE|SCHEMA|EXTENSION|FUNCTION)\b`),
	regexp.MustCompile(`(?i)\bRENAME\s+(TO|COLUMN|CONSTRAINT)\b`),
	regexp.MustCompile(`(?i)\bSET\s+NOT\s+NULL\b`),
	regexp.MustCompile(`(?i)\bALTER\s+COLUMN\s+\w+\s+(SET\s+DATA\s+)?TYPE\b`),
	regexp.MustCompile(`(?i)\bADD\s+COLUMN\s+(IF\s+NOT\s+EXISTS\s+)?[^,;]*\bNOT\s+NULL\b[^,;]*[,;]`),
}

// beforeTheFirstRelease are the migrations that take something away and came
// before there was a release to go back to. No others join them.
var beforeTheFirstRelease = []string{"00035_workspaces.sql", "00906_archive_is_backup.sql"}

func TestAMigrationThatTakesSomethingAwaySaysSo(t *testing.T) {
	comment := regexp.MustCompile(`(?m)--.*$`)
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		sql, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		up, _, _ := strings.Cut(string(sql), "-- +goose Down")
		up = comment.ReplaceAllString(up, "")
		takes := ""
		for i, r := range takesAway {
			for _, found := range r.FindAllString(up, -1) {
				if i == len(takesAway)-1 && regexp.MustCompile(`(?i)\bDEFAULT\b|\bGENERATED\b`).MatchString(found) {
					continue // what the older release leaves out is filled in
				}
				takes = found
			}
		}
		if takes == "" || needs.Match(sql) || slices.Contains(beforeTheFirstRelease, name) {
			continue
		}
		t.Errorf("%s: %q is something the release before may still need. Leave it for a later release, and give the migration a line \"-- contract: vX.Y.Z\" with the release that stopped using it (migrations/migrations.go).", name, strings.TrimSpace(takes))
	}
}
