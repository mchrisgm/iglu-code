package agent

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// The abuse cases of #320: dev controls every name under their home, and
// the agent runs as root, so a link dev plants must never lead a write, a
// removal or a change of owner out of the home.

var prices = agentapi.DataSource{Slug: "prices", Name: "Prices", Type: "http_api", Environment: "prod", Classification: "public",
	Mode: "read", AuthMode: "anonymous", URLs: []string{"https://prices.firm.example/v1"}}

// homeRoot is an igloo root holding dev's home, and a folder outside it
// standing in for /etc, with one file in it.
func homeRoot(t *testing.T) (root, outside, victim string) {
	t.Helper()
	root = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, devHome), 0o750); err != nil {
		t.Fatal(err)
	}
	outside = filepath.Join(root, "etc")
	victim = filepath.Join(outside, "shadow")
	if err := os.MkdirAll(outside, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("root's\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, outside, victim
}

func plant(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func unchanged(t *testing.T, victim string) {
	t.Helper()
	if b, err := os.ReadFile(victim); err != nil || string(b) != "root's\n" { //nolint:gosec // the test's own file
		t.Errorf("the file outside the home was changed: %q, %v", b, err)
	}
}

func TestWriteDataReplacesALinkAtTheReadmeInsteadOfWritingThroughIt(t *testing.T) {
	root, _, victim := homeRoot(t)
	readme := filepath.Join(root, dataReadme)
	plant(t, victim, readme)
	plant(t, victim, readme+".tmp") // the old fixed temporary name

	if err := writeData(root, []agentapi.DataSource{prices}); err != nil {
		t.Fatal(err)
	}
	unchanged(t, victim)
	if info, err := os.Lstat(readme); err != nil || !info.Mode().IsRegular() {
		t.Errorf("README.md is not a file of its own: %v, %v", info, err)
	}
}

func TestWriteDataRemovesNothingThroughALinkedJSONFolder(t *testing.T) {
	root, outside, victim := homeRoot(t)
	plant(t, outside, filepath.Join(root, dataJSONDir))

	if err := writeData(root, nil); err != nil {
		t.Fatal(err)
	}
	unchanged(t, victim)
}

func TestWriteDataRefusesALinkedDataFolder(t *testing.T) {
	root, outside, victim := homeRoot(t)
	plant(t, outside, filepath.Join(root, devHome, "data"))

	if err := writeData(root, []agentapi.DataSource{prices}); err == nil {
		t.Error("the data files were written through a linked ~/data")
	}
	unchanged(t, victim)
	if _, err := os.Lstat(filepath.Join(outside, "README.md")); err == nil {
		t.Error("README.md was written outside the home")
	}
}

func TestGradleInitNeitherWritesNorRemovesThroughALinkedGradleHome(t *testing.T) {
	root, outside, _ := homeRoot(t)
	victim := filepath.Join(outside, "init.d", filepath.Base(agentapi.GradleInit))
	if err := os.MkdirAll(filepath.Dir(victim), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("root's\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	plant(t, outside, filepath.Join(root, devHome, ".gradle"))
	f := Files{Root: root}

	if _, err := f.gradleInit("// iglu\n", true); err == nil {
		t.Error("the init script was written through a linked ~/.gradle")
	}
	if _, err := f.gradleInit("", false); err == nil {
		t.Error("the init script was removed through a linked ~/.gradle")
	}
	unchanged(t, victim)
}

func TestOwnFolderRefusesALink(t *testing.T) {
	root, outside, _ := homeRoot(t)
	work := filepath.Join(root, devHome, "work")
	plant(t, outside, work)
	if err := ownFolder(work, os.Getuid(), os.Getgid()); err == nil {
		t.Error("a linked work folder was accepted")
	}
	if err := ownFolder(filepath.Join(root, devHome, "fresh"), os.Getuid(), os.Getgid()); err != nil {
		t.Error(err)
	}
}

// dev owns the folders, so can put a pipe where a file or folder is
// expected (#330): applying must replace or step over it, not wait on it.
func TestAPipeInTheHomeDoesNotHangApply(t *testing.T) {
	root, _, _ := homeRoot(t)
	pipe := func(p string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := syscall.Mkfifo(p, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	init := filepath.Join(root, agentapi.GradleInit)
	pipe(init)
	mustReturn(t, func() {
		if wrote, err := (Files{Root: root}).gradleInit("// iglu\n", true); err != nil || !wrote {
			t.Errorf("gradleInit = %v, %v", wrote, err)
		}
	})
	if info, err := os.Lstat(init); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the pipe was not replaced: %v, %v", info, err)
	}

	pipe(filepath.Join(root, dataJSONDir)) // the folder itself, which writeData lists
	mustReturn(t, func() {
		if err := writeData(root, nil); err != nil {
			t.Error(err)
		}
	})
}
