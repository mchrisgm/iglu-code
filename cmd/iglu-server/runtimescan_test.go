package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"

	"github.com/mchrisgm/iglu-code/internal/igloos"
)

func TestARuntimeIsUnpackedAndScannedWithTrivy(t *testing.T) {
	bin := t.TempDir()
	// A stand-in trivy: it reports one finding for each file it finds.
	script := `#!/bin/sh
dir="$7"
[ "$1 $2 $3 $4 $5 $6" = "rootfs --format json --scanners vuln --quiet" ] || { echo "unexpected $*" >&2; exit 2; }
n=$(/usr/bin/find "$dir" -type f | /usr/bin/wc -l)
printf %s "$n" >"${0%/*}/files"
printf '{"SchemaVersion":2,"Results":[{"Vulnerabilities":[{"VulnerabilityID":"CVE-2026-1","PkgName":"openssl","InstalledVersion":"3.0.1","FixedVersion":"3.0.2","Severity":"CRITICAL"}]}],"Files":%s}' "$n"
`
	if err := os.WriteFile(filepath.Join(bin, "trivy"), []byte(script), 0o755); err != nil { //nolint:gosec // a test script must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", bin) // Iglu's image has no program but its own

	store := t.TempDir()
	artifact := filepath.Join(store, strings.Repeat("a", 64))
	f, err := os.Create(artifact) //nolint:gosec // a test folder
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "python/bin/python3", Mode: 0o755, Size: 2, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("#!"))
	_ = tw.Close()
	_ = gz.Close()
	_ = f.Close()

	raw, err := scanRuntime(t.Context(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	var sum igloos.ScanSummary
	if err := json.Unmarshal(raw, &sum); err != nil || sum.Scanner != "trivy" || sum.Fixable["critical"] != 1 {
		t.Errorf("summary %s, %v", raw, err)
	}
	if left, _ := os.ReadDir(store); len(left) != 1 {
		t.Errorf("the scratch folder stays: %v", left)
	}

	// The builds for Windows are ZIP files, and R's is an installer.
	var windows bytes.Buffer
	zw := zip.NewWriter(&windows)
	for _, name := range []string{"node/node.exe", "node/package.json"} {
		if _, err := zw.Create(name); err != nil {
			t.Fatal(err)
		}
	}
	_ = zw.Close()
	for body, files := range map[string]string{windows.String(): "2", "MZ an installer": "0"} {
		if err := os.WriteFile(artifact, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := scanRuntime(t.Context(), artifact); err != nil {
			t.Error(err)
		}
		if n, _ := os.ReadFile(filepath.Join(bin, "files")); string(n) != files { //nolint:gosec // a test folder
			t.Errorf("%.2s: %s files, not %s", body, n, files)
		}
	}

	// Python's and Node.js's builds for Linux have links, and nothing may leave the folder.
	pack := func(headers ...tar.Header) {
		var b bytes.Buffer
		x, err := xz.NewWriter(&b)
		if err != nil {
			t.Fatal(err)
		}
		tw := tar.NewWriter(x)
		for _, h := range headers {
			if err := tw.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
		}
		if err := errors.Join(tw.Close(), x.Close(), os.WriteFile(artifact, b.Bytes(), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	pack(tar.Header{Name: "./node/bin/node", Mode: 0o755, Typeflag: tar.TypeReg}, tar.Header{Name: "node/bin/npm", Linkname: "../../../../etc/passwd", Typeflag: tar.TypeSymlink},
		tar.Header{Name: "node/bin/node24", Linkname: "node/bin/node", Typeflag: tar.TypeLink})
	if _, err := scanRuntime(t.Context(), artifact); err != nil {
		t.Error(err)
	}
	if n, _ := os.ReadFile(filepath.Join(bin, "files")); string(n) != "1" { //nolint:gosec // a test folder
		t.Errorf("a build with links: %s files", n)
	}
	pack(tar.Header{Name: "../outside", Mode: 0o644, Typeflag: tar.TypeReg})
	if _, err := scanRuntime(t.Context(), artifact); err == nil {
		t.Error("a file outside the folder is unpacked")
	}
	if left, _ := os.ReadDir(store); len(left) != 1 {
		t.Errorf("beside the artifact: %v", left)
	}

	if err := os.WriteFile(artifact, []byte("not an archive"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := scanRuntime(t.Context(), artifact); err == nil || !strings.Contains(err.Error(), "unpacked") {
		t.Errorf("a broken archive: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := scanRuntime(t.Context(), artifact); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("without trivy: %v", err)
	}
}
