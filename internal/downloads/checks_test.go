package downloads

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestTypeRefusalBlocksFirstThenAllows(t *testing.T) {
	rules := Rules{AllowedExtensions: []string{".csv", ".py"}, BlockedExtensions: []string{".env", ".pem"}}
	for name, want := range map[string]string{
		"out/a.csv":    "",
		"out/A.CSV":    "",
		"config/.env":  "Files of type .env are blocked.",
		"prod.env":     "Files of type .env are blocked.",
		"key.PEM":      "Files of type .pem are blocked.",
		"notes.md":     "Files of type .md are not on the allowed list.",
		"Makefile":     "Files without an extension are not on the allowed list.",
		"tool.csv.exe": "Files of type .exe are not on the allowed list.",
	} {
		if got := typeRefusal(name, rules); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if got := typeRefusal("anything.bin", Rules{}); got != "" {
		t.Errorf("an empty allow list refused %q", got)
	}
}

func TestChecksLookInsideArchivesAndScanText(t *testing.T) {
	dir := t.TempDir()
	write := func(i int, body []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	for _, n := range []string{"data/a.csv", "data/id_rsa.pem"} {
		w, _ := zw.Create(n)
		_, _ = w.Write([]byte("x"))
	}
	_ = zw.Close()
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "prod.env", Size: 1, Mode: 0o600, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("x"))
	_ = tw.Close()
	_ = gz.Close()
	secret := "TOKEN = \"ghp_" + "8kQ2mZ7xV4nR1tY6uW3pL9sD5fH0jC2bA7eG\"\n"
	write(0, zipped.Bytes())
	write(1, tgz.Bytes())
	write(2, []byte("# notes\nISIN US0378331005 here\n"+secret))
	write(3, bytes.Repeat([]byte("a"), 2<<20))
	files := []File{
		{Path: "bundle.zip", MIME: "application/zip", Size: int64(zipped.Len())},
		{Path: "bundle.tgz", MIME: "application/x-gzip", Size: int64(tgz.Len())},
		{Path: "notes.txt", MIME: "text/plain; charset=utf-8", Size: 60},
		{Path: "big.txt", MIME: "text/plain; charset=utf-8", Size: 2 << 20},
	}
	s := &Service{}
	blocked, findings, err := s.check(context.Background(), dir, files, Rules{BlockedExtensions: []string{".pem", ".env"}, MaxFileMB: 1, DLPScan: "secrets"})
	if err != nil {
		t.Fatal(err)
	}
	if len(blocked) != 3 || !strings.Contains(blocked[0].Reason, "data/id_rsa.pem") || !strings.Contains(blocked[1].Reason, "prod.env") || !strings.Contains(blocked[2].Reason, "larger than 1 MB") {
		t.Errorf("blocked %+v", blocked)
	}
	if len(findings) != 1 || findings[0].Rule != "github-pat" || findings[0].Line != 3 || findings[0].File != "notes.txt" || strings.Contains(findings[0].Masked, "8kQ2") {
		t.Errorf("findings %+v", findings)
	}

	isin := &namedPattern{id: "isin", re: regexp.MustCompile(`\b[A-Z]{2}[A-Z0-9]{9}[0-9]\b`)}
	found, err := scan(filepath.Join(dir, "2"), "notes.txt", []*namedPattern{isin})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[1].Rule != "pattern:isin" || found[1].Line != 2 || found[1].Masked != "U••••••••••5" {
		t.Errorf("with patterns %+v", found)
	}
}

func TestMaskKeepsOnlyTheEnds(t *testing.T) {
	for in, want := range map[string]string{"ab": "••", "abc": "a•c", strings.Repeat("x", 40): "x" + strings.Repeat("•", 22) + "x"} {
		if got := mask(in); got != want {
			t.Errorf("mask(%q) = %q", in, got)
		}
	}
}
