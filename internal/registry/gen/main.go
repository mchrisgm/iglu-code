// Command gen writes the files generated from the settings registry. It is run
// by `go generate` with the paths of the settings reference and the README,
// whose hard-versus-advisory table it rewrites.
package main

import (
	"log"
	"os"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: gen <path to settings-reference.md> <path to README.md>")
	}
	// 0644: the reference is public documentation in the repository.
	if err := os.WriteFile(os.Args[1], []byte(registry.Reference()), 0o644); err != nil { //nolint:gosec // G306: see above
		log.Fatal(err)
	}
	readme, err := os.ReadFile(os.Args[2]) //nolint:gosec // G304: the path comes from the go:generate line in this repository
	if err != nil {
		log.Fatal(err)
	}
	updated, err := registry.WithControlTable(string(readme))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[2], []byte(updated), 0o644); err != nil { //nolint:gosec // G306: the README is public
		log.Fatal(err)
	}
}
