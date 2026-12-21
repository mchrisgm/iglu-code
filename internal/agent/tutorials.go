package agent

import (
	"embed"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"syscall"
	"time"
)

// tutorialFiles are the notebooks and R Markdown files of ~/tutorials
// (spec §29.3), by the app that opens them.
//
//go:embed tutorials/jupyter/*.ipynb tutorials/rstudio/*.Rmd
var tutorialFiles embed.FS

var tutorialApps = map[string]string{"jupyterlab": "tutorials/jupyter", "rstudio": "tutorials/rstudio"}

// writeTutorials writes ~/tutorials afresh for the apps the igloo has, as
// root's read-only files in a folder of root's, so dev can read and copy them
// but not change them or plant links for root to follow. Anything else at
// ~/tutorials is moved aside, never deleted.
func writeTutorials(root string, apps []string, now time.Time) error {
	home, err := os.OpenRoot(path.Join(root, "home/dev"))
	if err != nil {
		return err
	}
	defer func() { _ = home.Close() }()
	if info, err := home.Lstat("tutorials"); err == nil && !rootsDir(info) {
		if err := home.Rename("tutorials", "tutorials.moved-"+strconv.FormatInt(now.Unix(), 10)); err != nil {
			return err
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := home.Mkdir("tutorials", 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	// The folder is held open from here on, so a rename of ~/tutorials cannot
	// redirect the writes; os.Root refuses links that leave it.
	dir, err := home.OpenRoot("tutorials")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if info, err := dir.Stat("."); err != nil {
		return err
	} else if !rootsDir(info) {
		return errors.New("~/tutorials is not root's folder")
	}
	if err := dir.Chmod(".", 0o755); err != nil {
		return err
	}
	want := map[string][]byte{}
	for app, src := range tutorialApps {
		if !slices.Contains(apps, app) {
			continue
		}
		entries, err := tutorialFiles.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if want[e.Name()], err = tutorialFiles.ReadFile(src + "/" + e.Name()); err != nil {
				return err
			}
		}
	}
	have, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range have {
		if _, ok := want[e.Name()]; !ok {
			if err := dir.RemoveAll(e.Name()); err != nil {
				return err
			}
		}
	}
	for name, content := range want {
		if err := dir.WriteFile(name, content, 0o644); err != nil {
			return err
		}
		if err := dir.Chmod(name, 0o644); err != nil { // WriteFile keeps an older file's mode
			return err
		}
	}
	return nil
}

// rootsDir reports whether info is a real folder that the agent's own user
// owns: root in an igloo, the test's user in tests.
func rootsDir(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return info.IsDir() && ok && int(st.Uid) == os.Geteuid()
}
