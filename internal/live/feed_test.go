package live

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryFeedActionIsWritten(t *testing.T) {
	var src strings.Builder
	for _, pattern := range []string{"../api/*.go", "../igloos/*.go", "../hosting/*.go", "../ops/*.go", "../alerts/*.go"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if !strings.HasSuffix(name, "_test.go") {
				b, err := os.ReadFile(name) //nolint:gosec // test reads the repository
				if err != nil {
					t.Fatal(err)
				}
				src.Write(b)
			}
		}
	}
	for action := range feedActions {
		if !strings.Contains(src.String(), `"`+action+`"`) {
			t.Errorf("no code writes the audit action %q", action)
		}
	}
}
