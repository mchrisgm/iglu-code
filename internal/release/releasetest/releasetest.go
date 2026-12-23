// Package releasetest signs programs for tests, with the script that signs
// the real ones.
package releasetest

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/release"
)

// Signed writes body as a program into a new folder and signs it. It gives the
// program's path, what describes it, and the public key to build into others.
func Signed(t *testing.T, program, version string, body []byte) (path string, f release.File, key string) {
	t.Helper()
	run := func(name string, args ...string) []byte {
		out, err := exec.CommandContext(t.Context(), name, args...).CombinedOutput() //nolint:gosec // a test's own calls
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		return out
	}
	_, here, _, _ := runtime.Caller(0)
	pem := filepath.Join(t.TempDir(), "release.pem")
	path = filepath.Join(t.TempDir(), program)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	run("openssl", "genpkey", "-algorithm", "ed25519", "-out", pem)
	der := run("openssl", "pkey", "-in", pem, "-pubout", "-outform", "DER")
	run(filepath.Join(filepath.Dir(here), "../../../scripts/sign-release.sh"), pem, version, runtime.GOOS+"/"+runtime.GOARCH, path)
	files, err := release.Dir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	return path, files[path], base64.StdEncoding.EncodeToString(der[len(der)-32:])
}
