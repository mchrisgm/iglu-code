package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestTutorialsAreWrittenAfreshForTheIgloosApps(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home/dev")
	if err := os.MkdirAll(home, 0o750); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(home, "tutorials")
	names := func() []string {
		entries, _ := os.ReadDir(dir)
		var out []string
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	now := time.Unix(1766300000, 0)

	if err := writeTutorials(root, []string{"jupyterlab", "vscode"}, now); err != nil {
		t.Fatal(err)
	}
	if got := names(); len(got) != 5 || !slices.Contains(got, "02-load-demo-data.ipynb") || slices.Contains(got, "01-r-basics.Rmd") {
		t.Errorf("JupyterLab only = %v", got)
	}
	if info, _ := os.Stat(filepath.Join(dir, "01-notebook-basics.ipynb")); info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v", info.Mode())
	}

	// A change or a deleted file is put back on the next start, and RStudio adds its files.
	_ = os.WriteFile(filepath.Join(dir, "01-notebook-basics.ipynb"), []byte("edited"), 0o600)
	_ = os.Remove(filepath.Join(dir, "03-make-a-chart.ipynb"))
	if err := writeTutorials(root, []string{"jupyterlab", "rstudio"}, now); err != nil {
		t.Fatal(err)
	}
	if got := names(); len(got) != 10 || !slices.Contains(got, "03-make-a-chart.ipynb") {
		t.Errorf("both apps = %v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "01-notebook-basics.ipynb")); string(b) == "edited" { //nolint:gosec // the test's own folder
		t.Error("an edited tutorial was kept")
	}

	// Without either app the folder is emptied.
	if err := writeTutorials(root, []string{"vscode"}, now); err != nil || len(names()) != 0 {
		t.Errorf("no notebook app = %v %v", names(), err)
	}

	// A link someone put at ~/tutorials is moved aside, never followed.
	elsewhere := t.TempDir()
	_ = os.Remove(dir)
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}
	if err := writeTutorials(root, []string{"rstudio"}, now); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(elsewhere); len(left) != 0 {
		t.Errorf("wrote through the link: %v", left)
	}
	if info, err := os.Lstat(filepath.Join(home, "tutorials.moved-1766300000")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was not moved aside: %v", err)
	}
	if got := names(); len(got) != 5 || !slices.Contains(got, "01-r-basics.Rmd") {
		t.Errorf("after the link = %v", got)
	}
}
