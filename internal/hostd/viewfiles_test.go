package hostd

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

func TestViewFilesReadsAStoppedDiskAndStaysInsideTheHome(t *testing.T) {
	disk := t.TempDir()
	if err := os.MkdirAll(filepath.Join(disk, "home/dev"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(disk, "home/dev/.bash_history"), []byte("curl paste.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/shadow", filepath.Join(disk, "home/dev/out")); err != nil {
		t.Fatal(err)
	}
	s, r := mounting(t)
	s.Output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		r.cmds = append(r.cmds, append([]string{name}, args...))
		return []byte("mounted CT 101 in '" + disk + "'\n"), nil
	}

	rec := post(t, s.Handler(), "view_files", hostapi.View{VMID: 101, Path: "../../.bash_history", Read: true})
	var got hostapi.Viewed
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.File == nil || !strings.Contains(got.File.Text, "paste.example") {
		t.Fatalf("read: %d %s", rec.Code, rec.Body)
	}
	if want := "pct mount 101\npct unmount 101"; ranLines(r) != want {
		t.Errorf("ran\n%s", ranLines(r))
	}
	if rec := post(t, s.Handler(), "view_files", hostapi.View{VMID: 101, Path: "out", Read: true}); rec.Code != http.StatusBadRequest {
		t.Errorf("a link out = %d %s", rec.Code, rec.Body)
	}
	if rec := post(t, s.Handler(), "view_files", hostapi.View{VMID: 101, Path: "nothing", Read: true}); rec.Code != http.StatusNotFound {
		t.Errorf("missing = %d %s", rec.Code, rec.Body)
	}
	r.cmds = nil
	if rec := post(t, s.Handler(), "view_files", hostapi.View{VMID: 1}); rec.Code != http.StatusBadRequest || len(r.cmds) != 0 {
		t.Errorf("a bad vmid = %d, ran %s", rec.Code, ranLines(r))
	}
}
