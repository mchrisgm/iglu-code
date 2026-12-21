package webui

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/learning"
)

// Every target a built-in tutorial points at is a data-tour id in the built
// web app, so no spotlight points at nothing (spec §29.3, §33: the data-tour
// check). The source check in internal/learning catches it earlier; this one
// reads what ships.
func TestEveryTutorialTargetIsInTheBuiltWebApp(t *testing.T) {
	ids := map[string]bool{}
	attr := regexp.MustCompile("\"data-tour\":[\"`]([a-z0-9-]+)[\"`]")
	scripts := 0
	err := fs.WalkDir(Files(), "assets", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".js") {
			return err
		}
		scripts++
		src, err := fs.ReadFile(Files(), path)
		for _, m := range attr.FindAllSubmatch(src, -1) {
			ids[string(m[1])] = true
		}
		return err
	})
	if scripts == 0 {
		if os.Getenv("CI") != "" {
			t.Fatal("the web app is not built: run make web-build before the Go tests")
		}
		t.Skip("the web app is not built (make web-build)")
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) < 100 {
		t.Fatalf("found only %d data-tour ids: has the bundle's attribute form changed?", len(ids))
	}
	c, err := learning.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range c.IDs() {
		for i, s := range c[id].Steps {
			if s.Target != "" && !ids[s.Target] {
				t.Errorf("%s step %d: the built web app has no data-tour=%q", id, i+1, s.Target)
			}
		}
	}
}
