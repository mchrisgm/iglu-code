package status

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheStaticCopyStandsAloneAndReadsBack(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	s := Status{State: Degraded, UpdatedAt: at, Components: []Component{{ID: "egress", Name: "Egress", State: Degraded, Days: []Day{{Date: at.Truncate(24 * time.Hour), State: Degraded}}}},
		Active: []Incident{{ID: "11111111-1111-1111-1111-111111111111", Kind: KindIncident, Title: "Slow egress", Impact: Degraded, Components: []string{"egress"}, StartsAt: at, CreatedAt: at, UpdatedAt: at}}}
	if err := Export(dir, s, "https://iglu.firm.example"); err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(filepath.Join(dir, "status.html")) //nolint:gosec // G304: the test's own temp folder
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), `href="status.json"`) || !strings.Contains(string(html), "a copy written by Iglu every minute") || !strings.Contains(string(html), "Slow egress") {
		t.Fatalf("status.html = %s", html)
	}
	back, err := ReadExport(dir)
	if err != nil {
		t.Fatal(err)
	}
	if back.State != Degraded || len(back.Active) != 1 || back.Active[0].Title != "Slow egress" || back.Components[0].Days[0].State != Degraded || !back.UpdatedAt.Equal(at) {
		t.Fatalf("read back = %+v", back)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Fatalf("the folder holds %d files, want only the three", len(entries))
	}
	if err := Export(filepath.Join(dir, "status.html"), s, ""); err == nil {
		t.Fatal("a file is not a folder")
	}
}
