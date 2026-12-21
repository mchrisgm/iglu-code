// Command gen writes docs/privacy.md, the personal data inventory, from the
// privacy package's table annotations and the settings registry (spec
// §21.1). It is run by `go generate` with the path of the file.
package main

import (
	"log"
	"os"

	"github.com/mchrisgm/iglu-code/internal/privacy"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: gen <path to privacy.md>")
	}
	// 0644: the inventory is public documentation in the repository.
	if err := os.WriteFile(os.Args[1], []byte(privacy.Inventory()), 0o644); err != nil { //nolint:gosec // G306: see above
		log.Fatal(err)
	}
}
