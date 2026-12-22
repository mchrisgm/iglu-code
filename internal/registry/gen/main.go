// Command gen writes the files generated from the settings registry. It is run
// by `go generate` with the paths of the settings and policy references and the
// README, whose generated tables it rewrites.
package main

import (
	"log"
	"os"

	"github.com/mchrisgm/iglu-code/internal/registry"
)

func main() {
	if len(os.Args) != 4 {
		log.Fatal("usage: gen <path to settings-reference.md> <path to policy-reference.md> <path to README.md>")
	}
	// 0644: the reference is public documentation in the repository.
	if err := os.WriteFile(os.Args[1], []byte(registry.Reference()), 0o644); err != nil { //nolint:gosec // G306: see above
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[2], []byte(registry.PolicyReference()), 0o644); err != nil { //nolint:gosec // G306: as above
		log.Fatal(err)
	}
	readme, err := os.ReadFile(os.Args[3]) //nolint:gosec // G304: the path comes from the go:generate line in this repository
	if err != nil {
		log.Fatal(err)
	}
	updated, err := registry.WithTables(string(readme))
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[3], []byte(updated), 0o644); err != nil { //nolint:gosec // G306: the README is public
		log.Fatal(err)
	}
}
