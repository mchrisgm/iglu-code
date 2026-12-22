package downloads

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
	rules := Rules{DLPScan: "secrets_and_patterns"}
	detector, err := newDetector(rules)
	if err != nil {
		t.Fatal(err)
	}
	found, err := inspectFile(filepath.Join(dir, "2"), "notes.txt", rules, []*namedPattern{isin}, detector)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 2 || found[1].Rule != "pattern:isin" || found[1].Line != 2 || found[1].Masked != "U••••••••••5" {
		t.Errorf("with patterns %+v", found)
	}
}

// zipOf is a zip of name, content pairs.
func zipOf(t *testing.T, pairs ...string) string {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for pair := range slices.Chunk(pairs, 2) {
		w, err := zw.Create(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, pair[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func gzipOf(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	_, _ = gz.Write([]byte(s))
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestChecksReachIntoNestedArchivesAndOfficeFiles(t *testing.T) {
	secret := "TOKEN = \"ghp_" + "8kQ2mZ7xV4nR1tY6uW3pL9sD5fH0jC2bA7eG\"\n"
	book := zipOf(t, "[Content_Types].xml", "<Types/>",
		"xl/sharedStrings.xml", `<sst><si><t>desk</t></si><si><r><t>US0378</t></r><r><t>331005</t></r></si></sst>`,
		"xl/worksheets/sheet1.xml", `<worksheet><c t="s"><v>1</v></c><c><v>42</v></c></worksheet>`)
	letter := zipOf(t, "[Content_Types].xml", "<Types/>",
		"word/document.xml", `<w:document xmlns:w="w"><w:p><w:r><w:t>To</w:t></w:r></w:p><w:p><w:r><w:t>US0378</w:t></w:r><w:r><w:t>331005</w:t></w:r></w:p></w:document>`)
	encrypted := []byte(zipOf(t, "a.txt", "x"))
	encrypted[6] |= 1 // the local header's and, below, the directory's flag
	encrypted[bytes.Index(encrypted, []byte("PK\x01\x02"))+8] |= 1
	deep := zipOf(t, "a.txt", "x")
	for range 4 {
		deep = zipOf(t, "in.zip", deep)
	}
	isin := &namedPattern{id: "isin", re: regexp.MustCompile(`\b[A-Z]{2}[A-Z0-9]{9}[0-9]\b`)}
	rules := Rules{BlockedExtensions: []string{".pem", ".env", ".xml"}, MaxFileMB: 1, DLPScan: "secrets_and_patterns"}
	for _, c := range []struct{ name, content, refused, found string }{
		{"a zip in a zip", zipOf(t, "in/b.zip", zipOf(t, "keys/id.pem", "x")), "It holds in/b.zip/keys/id.pem, a blocked file type.", ""},
		{"a secret in a zip in a gzip", gzipOf(t, zipOf(t, "conf.txt", secret)), "", "f/f/conf.txt:github-pat"},
		{"a zip behind other bytes", "GIF89a" + zipOf(t, "id.pem", "x"), "It holds id.pem, a blocked file type.", ""},
		{"a workbook", book, "", "f/xl/sharedStrings.xml:pattern:isin"},
		{"a letter", letter, "", "f/word/document.xml:pattern:isin"},
		{"a zip with a password", string(encrypted), "It holds a.txt, which cannot be read (it may have a password), so it cannot be checked.", ""},
		{"too deep", deep, "It holds archives nested more than 3 deep, which cannot be checked.", ""},
		{"a large file in a zip", zipOf(t, "big.csv", strings.Repeat("a", 2<<20)), "It holds big.csv, which is larger than 1 MB.", ""},
		{"a 7z archive", "7z\xBC\xAF\x27\x1C\x00\x04", "It is a kind of archive Iglu cannot look inside (7z). Use zip or tar.gz.", ""},
		{"a broken zip", "PK\x03\x04 and nothing", "It looks like an archive that cannot be read, so its contents cannot be checked.", ""},
		{"a broken gzip", gzipOf(t, secret)[:20], "It holds f, which cannot be read, so it cannot be checked.", ""},
		{"text that begins like bzip2", "BZh is a name", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			detector, err := newDetector(rules)
			if err != nil {
				t.Fatal(err)
			}
			found, err := inspect(strings.NewReader(c.content), int64(len(c.content)), "f", rules, []*namedPattern{isin}, detector)
			got := ""
			for _, f := range found {
				got += f.File + ":" + f.Rule
			}
			reason, _ := errors.AsType[uncheckable](err)
			if string(reason) != c.refused || err != nil && reason == "" || got != c.found {
				t.Errorf("refused %q (%v), found %q; want %q and %q", reason, err, got, c.refused, c.found)
			}
		})
	}
}

func TestMaskKeepsOnlyTheEnds(t *testing.T) {
	for in, want := range map[string]string{"ab": "••", "abc": "a•c", strings.Repeat("x", 40): "x" + strings.Repeat("•", 22) + "x"} {
		if got := mask(in); got != want {
			t.Errorf("mask(%q) = %q", in, got)
		}
	}
}
