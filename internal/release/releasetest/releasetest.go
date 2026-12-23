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
	files, key := Release(t, version, map[string]string{program: string(body)})
	for path, f = range files {
	}
	return path, f, key
}

// Release does so for the files of one release, by name: the programs and the
// editor extensions.
func Release(t *testing.T, version string, bodies map[string]string) (files release.Programs, key string) {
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
	run("openssl", "genpkey", "-algorithm", "ed25519", "-out", pem)
	der := run("openssl", "pkey", "-in", pem, "-pubout", "-outform", "DER")
	dir := t.TempDir()
	for name, body := range bodies {
		path, platform := filepath.Join(dir, name), release.AnyPlatform
		if name == release.Agent || name == release.Hostd {
			platform = runtime.GOOS + "/" + runtime.GOARCH
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		run(filepath.Join(filepath.Dir(here), "../../../scripts/sign-release.sh"), pem, version, platform, path)
	}
	files, err := release.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return files, base64.StdEncoding.EncodeToString(der[len(der)-32:])
}
