package main

import (
	"encoding/hex"
	"fmt"
	"io"
	"os"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

// verifyArchives checks the chain inside each audit archive file (spec §21).
// Each file's first event links to the checkpoint that replaced it, or to the
// archive before, so the report prints those links for comparing by hand.
func verifyArchives(paths []string, stdout, stderr io.Writer) int {
	code := 0
	for _, path := range paths {
		f, err := os.Open(path) // #nosec G304 -- a file the operator names
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "%s: %v\n", path, err)
			code = 1
			continue
		}
		v, err := audit.VerifyArchive(f)
		_ = f.Close()
		switch {
		case err != nil:
			_, _ = fmt.Fprintf(stderr, "%s: %v\n", path, err)
			code = 1
		case v.BrokenAt != 0:
			_, _ = fmt.Fprintf(stdout, "%s: broken at event %d, after %d good events\n", path, v.BrokenAt, v.Checked)
			code = 1
		default:
			_, _ = fmt.Fprintf(stdout, "%s: %d events, chain intact; first links to %s, last is %s\n",
				path, v.Checked, hex.EncodeToString(v.FirstPrev), hex.EncodeToString(v.LastHash))
		}
	}
	return code
}
