package learning

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
)

//go:generate go run ./gen ../../docs/tutorial-authoring.md ../../web/src

var (
	targetAttr = regexp.MustCompile(`data-tour="([a-z0-9-]+)"`)
	camelWord  = regexp.MustCompile(`([a-z0-9])([A-Z])`)
)

// WithTargets rewrites the generated part of docs/tutorial-authoring.md: the
// data-tour ids in the web app's source, by the file that draws them.
func WithTargets(guide string, web fs.FS) (string, error) {
	var b strings.Builder
	b.WriteString("<!-- targets:start (generated from web/src by `make generate`) -->\n| Page or part | Targets |\n|---|---|\n")
	err := fs.WalkDir(web, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tsx") || strings.HasSuffix(p, ".test.tsx") {
			return err
		}
		src, err := fs.ReadFile(web, p)
		if err != nil {
			return err
		}
		var ids []string
		for _, m := range targetAttr.FindAllSubmatch(src, -1) {
			ids = append(ids, "`"+string(m[1])+"`")
		}
		if len(ids) == 0 {
			return nil
		}
		slices.Sort(ids)
		name := camelWord.ReplaceAllString(strings.TrimSuffix(path.Base(p), ".tsx"), "$1 $2")
		fmt.Fprintf(&b, "| %s | %s |\n", name, strings.Join(slices.Compact(ids), ", "))
		return nil
	})
	if err != nil {
		return "", err
	}
	const start, end = "<!-- targets:start", "<!-- targets:end -->"
	i, j := strings.Index(guide, start), strings.Index(guide, end)
	if i < 0 || j < i {
		return "", errors.New("the guide has no targets markers")
	}
	return guide[:i] + b.String() + guide[j:], nil
}
