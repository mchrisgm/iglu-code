// Command gen writes the files generated from the settings registry. It is run
// by `go generate` with the output path of the settings reference.
package main

import (
	"log"
	"os"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: gen <path to settings-reference.md>")
	}
	// 0644: the reference is public documentation in the repository.
	if err := os.WriteFile(os.Args[1], []byte(registry.Reference()), 0o644); err != nil { //nolint:gosec // G306: see above
		log.Fatal(err)
	}
}
