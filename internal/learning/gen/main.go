// Command gen rewrites the list of targets in the tutorial authoring guide. It
// is run by `go generate` with the guide's path and the web app's source.
package main

import (
	"log"
	"os"

	"github.com/mchrisgm/iglu-code/internal/learning"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: gen <path to tutorial-authoring.md> <path to web/src>")
	}
	guide, err := os.ReadFile(os.Args[1]) //nolint:gosec // G304: the path comes from the go:generate line in this repository
	if err != nil {
		log.Fatal(err)
	}
	out, err := learning.WithTargets(string(guide), os.DirFS(os.Args[2]))
	if err != nil {
		log.Fatal(err)
	}
	// 0644: the guide is public documentation in the repository.
	if err := os.WriteFile(os.Args[1], []byte(out), 0o644); err != nil { //nolint:gosec // G306: see above
		log.Fatal(err)
	}
}
