package downloads

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/zricethezav/gitleaks/v8/detect"
)

// How much of an archive is unpacked to check it. What goes past them is
// refused: a file Iglu cannot check does not leave.
const (
	maxArchiveEntries = 10000
	maxArchiveDepth   = 3
	maxUnpackedBytes  = 1 << 30
	maxFindings       = 500
)

// uncheckable is why a file cannot be let out, in words for its owner.
type uncheckable string

func (u uncheckable) Error() string { return string(u) }

// opaque are archives Iglu does not unpack, by how they start.
var opaque = []struct{ magic, name string }{
	{"7z\xBC\xAF\x27\x1C", "7z"}, {"Rar!\x1A\x07", "RAR"}, {"\xFD7zXZ\x00", "xz"}, {"\x28\xB5\x2F\xFD", "zstd"}, {"\x04\x22\x4D\x18", "LZ4"},
	{"LZIP", "lzip"}, {"\x1F\x9D", "compress"}, {"MSCF\x00\x00\x00\x00", "cabinet"}, {"!<arch>\n", "ar"},
}

// inspection looks inside one staged file (spec §16.2 step 4).
type inspection struct {
	file     string
	rules    Rules
	patterns []*namedPattern
	// detector is nil when the policy asks for no scan. gitleaks does not say
	// a Detector is safe to share, so each file has its own.
	detector *detect.Detector
	entries  int
	unpacked int64
	findings []Finding
}

// contents checks what one file holds: the names and contents of an
// archive's entries, and text for the scan. inside is its path within the
// staged file, empty for that file itself.
func (c *inspection) contents(inside string, r io.ReaderAt, size int64, depth int) error {
	head := make([]byte, 512)
	n, err := r.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	head = head[:n]
	for _, o := range opaque {
		if bytes.HasPrefix(head, []byte(o.magic)) {
			return about(inside, "is a kind of archive Iglu cannot look inside ("+o.name+"). Use zip or tar.gz.")
		}
	}
	all := io.NewSectionReader(r, 0, size)
	// By its directory and not its first bytes: a zip may follow anything.
	if zr, err := zip.NewReader(r, size); err == nil {
		return c.zip(inside, zr, depth)
	} else if bytes.HasPrefix(head, []byte("PK\x03\x04")) {
		return about(inside, unreadable)
	}
	var unpacked io.Reader
	switch {
	case bytes.HasPrefix(head, []byte{0x1F, 0x8B}):
		if unpacked, err = gzip.NewReader(all); err != nil {
			return about(inside, unreadable)
		}
	case len(head) > 10 && bytes.HasPrefix(head, []byte("BZh")) && string(head[4:10]) == "1AY&SY":
		unpacked = bzip2.NewReader(all)
	case isTar(head):
		return c.tar(inside, all, depth)
	default:
		if c.detector == nil {
			return nil
		}
		data, err := io.ReadAll(all)
		if err != nil {
			return err
		}
		c.scan(inside, data)
		return nil
	}
	br := bufio.NewReader(unpacked)
	if head, _ = br.Peek(512); isTar(head) {
		return c.tar(inside, br, depth)
	}
	name := path.Base(c.file)
	if inside != "" {
		name = path.Base(inside)
	}
	return c.entry(path.Dir(inside), strings.TrimSuffix(name, path.Ext(name)), br, false, depth+1)
}

const unreadable = "looks like an archive that cannot be read, so its contents cannot be checked."

// about says something of the staged file, or of a file inside it.
func about(inside, what string) uncheckable {
	if inside == "" {
		return uncheckable("It " + what)
	}
	return uncheckable("It holds " + inside + ", which " + what)
}

func isTar(head []byte) bool {
	if len(head) < 512 {
		return false
	}
	_, err := tar.NewReader(bytes.NewReader(head)).Next()
	return err == nil || errors.Is(err, io.ErrUnexpectedEOF) // a long name's next block is not in head
}

func (c *inspection) zip(inside string, zr *zip.Reader, depth int) error {
	office := false // docx, xlsx, pptx or OpenDocument: text in XML parts
	for _, f := range zr.File {
		office = office || f.Name == "[Content_Types].xml" || f.Name == "mimetype"
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		r, err := f.Open()
		if err != nil || f.Flags&1 != 0 {
			return about(path.Join(inside, f.Name), //nolint:gosec // G305: only named in the answer, never extracted to disk
				"cannot be read (it may have a password), so it cannot be checked.")
		}
		err = c.entry(inside, f.Name, r, office && (path.Ext(f.Name) == ".xml" || path.Ext(f.Name) == ".rels"), depth+1)
		_ = r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *inspection) tar(inside string, r io.Reader, depth int) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return about(inside, unreadable)
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if err := c.entry(inside, h.Name, tr, false, depth+1); err != nil {
			return err
		}
	}
}

// entry checks one file of an archive: its type and size like any other, and
// what it holds in turn. officeXML marks a part of an office file.
func (c *inspection) entry(inside, name string, r io.Reader, officeXML bool, depth int) error {
	at := path.Join(inside, name)
	if c.entries++; c.entries > maxArchiveEntries {
		return uncheckable(fmt.Sprintf("It holds more than %d files, too many to check.", maxArchiveEntries))
	}
	if depth > maxArchiveDepth {
		return uncheckable(fmt.Sprintf("It holds archives nested more than %d deep, which cannot be checked.", maxArchiveDepth))
	}
	if !officeXML && typeRefusal(name, Rules{BlockedExtensions: c.rules.BlockedExtensions}) != "" {
		return uncheckable("It holds " + at + ", a blocked file type.")
	}
	left := maxUnpackedBytes - c.unpacked
	limit := left
	if c.rules.MaxFileMB > 0 {
		limit = min(left, int64(c.rules.MaxFileMB)<<20)
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	switch {
	case err != nil:
		return about(at, "cannot be read, so it cannot be checked.")
	case int64(len(data)) > left:
		return uncheckable(fmt.Sprintf("It unpacks to more than %d MB, too much to check.", maxUnpackedBytes>>20))
	case int64(len(data)) > limit:
		return about(at, fmt.Sprintf("is larger than %d MB.", c.rules.MaxFileMB))
	}
	c.unpacked += int64(len(data))
	if officeXML && path.Ext(name) == ".xml" {
		data = xmlText(data)
	}
	return c.contents(at, bytes.NewReader(data), int64(len(data)), depth)
}

// scan runs gitleaks' rules, then the named patterns, over text. Binary
// content is not scanned (spec §16.2: "on text content").
func (c *inspection) scan(inside string, data []byte) {
	if len(c.findings) >= maxFindings || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return
	}
	text, display := string(data), path.Join(c.file, inside)
	for _, f := range c.detector.DetectString(text) {
		secret := f.Secret
		if secret == "" {
			secret = f.Match
		}
		c.findings = append(c.findings, Finding{File: display, Rule: f.RuleID, Line: f.StartLine + 1, Masked: mask(secret)})
	}
	for _, p := range c.patterns {
		for _, at := range p.re.FindAllStringIndex(text, 100) {
			c.findings = append(c.findings, Finding{File: display, Rule: "pattern:" + p.id, Line: strings.Count(text[:at[0]], "\n") + 1, Masked: mask(text[at[0]:at[1]])})
		}
	}
	c.findings = c.findings[:min(len(c.findings), maxFindings)]
}

// xmlText is the text of an office file's XML part as a reader sees it: runs
// of one paragraph or cell joined, one paragraph, cell or string on a line.
func xmlText(data []byte) []byte {
	var out bytes.Buffer
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = false
	shared := false // a cell whose value is only the number of a shared string
	for {
		t, err := d.RawToken()
		if err != nil {
			return out.Bytes() // the end, or XML too broken to go on
		}
		switch t := t.(type) {
		case xml.CharData:
			if !shared {
				out.Write(t)
			}
		case xml.StartElement:
			if t.Name.Local == "c" {
				shared = false
				for _, a := range t.Attr {
					shared = shared || a.Name.Local == "t" && a.Value == "s"
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "p", "c", "si", "h":
				shared = false
				out.WriteByte('\n')
			case "tab", "br":
				out.WriteByte(' ')
			}
		}
	}
}
