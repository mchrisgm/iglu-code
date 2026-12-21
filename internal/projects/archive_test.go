package projects

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"testing"
)

// git archive puts a pax_global_header entry first; it is not a file.
func TestCheckArchiveTakesWhatGitArchiveWrites(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, h := range []*tar.Header{
		{Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "0123abc"}},
		{Name: "README.md", Typeflag: tar.TypeReg, Mode: 0o644},
	} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if n, err := CheckArchive(buf.Bytes()); err != nil || n != 1 {
		t.Errorf("CheckArchive = %d, %v; want 1 file", n, err)
	}
}
