package projects

import (
	"bytes"
	"compress/gzip"
	"testing"

	"archive/tar"
	"io"
)

// A starter's own file wins over the firm's.
func TestAddFilesKeepsTheStartersOwnFiles(t *testing.T) {
	base, err := BuiltinArchive("blank")
	if err != nil {
		t.Fatal(err)
	}
	out, err := AddFiles(base, map[string]string{"README.md": "firm", "ruff.toml": "line-length = 100\n"})
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for tr := tar.NewReader(zr); ; {
		h, err := tr.Next()
		if err != nil {
			break
		}
		body, _ := io.ReadAll(tr)
		got[h.Name] = append(got[h.Name], string(body))
	}
	if len(got["README.md"]) != 1 || got["README.md"][0] == "firm" || len(got["ruff.toml"]) != 1 {
		t.Errorf("files = %q", got)
	}
}
