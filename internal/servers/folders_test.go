package servers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServersNoticeAFolderTheyDoNotShare(t *testing.T) {
	shared, mine, theirs := t.TempDir(), t.TempDir(), t.TempDir()
	a, b := &Server{}, &Server{}
	alone := map[string]string{"downloads": shared, "runtimes": mine, "bundles": ""}
	if err := a.CheckFolders(alone); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(shared); len(left) != 0 {
		t.Error("a server alone marks its folders")
	}

	meet := func() { // as after a beat of each
		one, other := Instance{Host: "iglu-1", Report: Report{Folders: a.folders}}, Instance{Host: "iglu-2", Report: Report{Folders: b.folders}}
		one.Here = true
		a.known = []Instance{one, other}
		one.Here, other.Here = false, true
		b.known = []Instance{one, other}
	}
	meet()
	if err := a.CheckFolders(alone); err != nil {
		t.Errorf("before the other has told: %v", err)
	}
	meet()
	err := b.CheckFolders(map[string]string{"downloads": shared, "runtimes": theirs})
	if err == nil || !strings.Contains(err.Error(), "runtimes") || !strings.Contains(err.Error(), "iglu-1") || strings.Contains(err.Error(), "downloads") {
		t.Errorf("err = %v; want the runtimes folder only", err)
	}
	meet()
	if err := a.CheckFolders(map[string]string{"downloads": shared, "runtimes": theirs}); err != nil {
		t.Errorf("once both use one folder: %v", err)
	}
	if err := a.CheckFolders(map[string]string{"downloads": filepath.Join(shared, "later")}); err != nil {
		t.Errorf("a folder that nothing was put in yet: %v", err)
	}
	file := filepath.Join(shared, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.CheckFolders(map[string]string{"downloads": file}); err == nil {
		t.Error("a folder that cannot be used passes")
	}
}
