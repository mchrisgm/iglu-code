package release_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/release/releasetest"
)

// The script that signs and the program that checks agree on every byte.
func TestTheScriptSignsWhatIsVerified(t *testing.T) {
	path, f, key := releasetest.Signed(t, release.Agent, "v1.3.0", []byte("new program"))
	if err := f.Verify(key); err != nil || f.Version != "v1.3.0" || f.Program != release.Agent {
		t.Errorf("%+v: %v", f, err)
	}
	if err := os.WriteFile(path, []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := release.Dir(filepath.Dir(path)); err == nil {
		t.Error("a program that changed after it was signed was offered")
	}
	if none, err := release.Dir(filepath.Join(filepath.Dir(path), "missing")); err != nil || len(none) != 0 {
		t.Errorf("a folder that is not there gives %v, %v", none, err)
	}
}
