package downloads

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // decoders for previews
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Preview is a safe look at one staged file for its approvers (spec §16.2
// step 6): text as lines, a table, a re-encoded thumbnail, or a PDF's page
// count. Nothing in it is the file's own bytes served as they are.
type Preview struct {
	Kind      string // text, table, image, pdf or none
	Lines     []string
	Rows      [][]string
	Thumbnail string // a data: URL of a PNG Iglu drew
	Pages     int
	Truncated bool
	Note      string
}

// The limits of a preview.
const (
	previewLines    = 200
	previewRows     = 100
	previewColumns  = 50
	previewCell     = 200
	previewTextMax  = 256 << 10
	thumbnailSide   = 320
	maxImagePixels  = 16_000_000
	maxXMLPartBytes = 32 << 20
)

// Preview returns a preview of the request's n-th file.
func (s *Service) Preview(ctx context.Context, req Request, n int) (Preview, error) {
	if n < 0 || n >= len(req.Files) || req.Kind == Work { // an export has a manifest
		return Preview{}, &Problem{Code: "not_found", Message: "There is no such file in this request."}
	}
	if !req.Staged {
		return Preview{}, &Problem{Code: "unstaged", Message: "The files of this request have been deleted."}
	}
	f := req.Files[n]
	return preview(filepath.Join(s.Dir, req.ID, strconv.Itoa(n)), f)
}

func preview(name string, f File) (Preview, error) {
	ext := strings.ToLower(path.Ext(f.Path))
	switch {
	case ext == ".xlsx" && f.MIME == "application/zip":
		rows, truncated, err := xlsxRows(name)
		if err != nil {
			return Preview{Kind: "none", Note: "This workbook could not be read for a preview."}, nil
		}
		return Preview{Kind: "table", Rows: rows, Truncated: truncated}, nil
	case f.MIME == "image/png" || f.MIME == "image/jpeg" || f.MIME == "image/gif":
		thumb, err := thumbnail(name)
		if err != nil {
			return Preview{Kind: "none", Note: "This image could not be read for a preview."}, nil
		}
		return Preview{Kind: "image", Thumbnail: thumb}, nil
	case f.MIME == "application/pdf":
		pages, err := pdfPages(name)
		if err != nil {
			return Preview{}, err
		}
		if pages == 0 {
			return Preview{Kind: "none", Note: "This PDF could not be read for its page count."}, nil
		}
		return Preview{Kind: "pdf", Pages: pages, Note: "PDFs show their page count only."}, nil
	}
	head, err := readHead(name, previewTextMax)
	if err != nil {
		return Preview{}, err
	}
	cut := int64(len(head)) < f.Size
	for i := 1; cut && i < utf8.UTFMax && len(head) > 0 && !utf8.Valid(head); i++ {
		head = head[:len(head)-1] // a cut may split a character
	}
	if !utf8.Valid(head) || bytes.IndexByte(head, 0) >= 0 {
		return Preview{Kind: "none", Note: "Binary files have no preview."}, nil
	}
	if ext == ".csv" || ext == ".tsv" {
		r := csv.NewReader(bytes.NewReader(head))
		r.FieldsPerRecord, r.LazyQuotes, r.ReuseRecord = -1, true, false
		if ext == ".tsv" {
			r.Comma = '\t'
		}
		var rows [][]string
		for len(rows) < previewRows {
			rec, err := r.Read()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				break // a cut last line, or a malformed one: show what parsed
			}
			rows = append(rows, clip(rec))
		}
		_, more := r.Read()
		return Preview{Kind: "table", Rows: rows, Truncated: more == nil || cut}, nil
	}
	var lines []string
	sc := bufio.NewScanner(bytes.NewReader(head))
	sc.Buffer(make([]byte, 64<<10), previewTextMax)
	for len(lines) < previewLines && sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return Preview{Kind: "text", Lines: lines, Truncated: sc.Scan() || cut}, nil
}

func readHead(name string, n int64) ([]byte, error) {
	f, err := os.Open(name) //nolint:gosec // G304: a name Iglu made
	if err != nil {
		return nil, fmt.Errorf("downloads: preview: %w", err)
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, n))
}

// clip bounds a row's columns and cells.
func clip(rec []string) []string {
	if len(rec) > previewColumns {
		rec = rec[:previewColumns]
	}
	out := make([]string, len(rec))
	for i, c := range rec {
		if r := []rune(c); len(r) > previewCell {
			c = string(r[:previewCell]) + "…"
		}
		out[i] = c
	}
	return out
}

// thumbnail decodes an image within a pixel budget and draws it again as a
// PNG at most thumbnailSide on its longer side (nearest neighbour).
func thumbnail(name string) (string, error) {
	f, err := os.Open(name) //nolint:gosec // G304: a name Iglu made
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxImagePixels {
		return "", errors.New("downloads: the image is too large to preview")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	src, _, err := image.Decode(f)
	if err != nil {
		return "", err
	}
	b := src.Bounds()
	scale := max(float64(b.Dx()), float64(b.Dy())) / thumbnailSide
	if scale < 1 {
		scale = 1
	}
	w, h := max(int(float64(b.Dx())/scale), 1), max(int(float64(b.Dy())/scale), 1)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			dst.Set(x, y, src.At(b.Min.X+int(float64(x)*scale), b.Min.Y+int(float64(y)*scale)))
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}

var (
	pdfPage  = regexp.MustCompile(`/Type\s*/Page\b`)
	pdfCount = regexp.MustCompile(`/Type\s*/Pages\b[^>]*?/Count\s+(\d+)|/Count\s+(\d+)[^>]*?/Type\s*/Pages\b`)
)

// pdfObjects starts a stream of compressed objects, where most PDFs since
// version 1.5 keep their page tree.
var pdfObjects = regexp.MustCompile(`/Type\s*/ObjStm\b[^\x00]{0,400}?>>\s*stream\r?\n`)

// pdfPages counts a PDF's pages from its page tree, 0 when it finds none.
func pdfPages(name string) (int, error) {
	data, err := readHead(name, 64<<20)
	if err != nil {
		return 0, err
	}
	unpacked := int64(maxXMLPartBytes)
	for _, at := range pdfObjects.FindAllIndex(data, -1) {
		if zr, err := zlib.NewReader(bytes.NewReader(data[at[1]:])); err == nil && unpacked > 0 {
			objects, _ := io.ReadAll(io.LimitReader(zr, unpacked)) // what came out before a fault still counts
			unpacked -= int64(len(objects))
			data = append(data, objects...)
		}
	}
	best := len(pdfPage.FindAll(data, -1))
	for _, m := range pdfCount.FindAllSubmatch(data, -1) {
		for _, g := range m[1:] {
			if n, err := strconv.Atoi(string(g)); err == nil && n > best && n < 1_000_000 {
				best = n
			}
		}
	}
	return best, nil
}

// xlsxRows reads the first sheet of a workbook, up to previewRows rows.
func xlsxRows(name string) ([][]string, bool, error) {
	zr, err := zip.OpenReader(name)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = zr.Close() }()
	part := func(p string) ([]byte, error) {
		for _, f := range zr.File {
			if f.Name == p {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer func() { _ = rc.Close() }()
				return io.ReadAll(io.LimitReader(rc, maxXMLPartBytes))
			}
		}
		return nil, fmt.Errorf("downloads: %s is missing", p)
	}
	var book struct {
		Sheets []struct {
			RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	var rels struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	raw, err := part("xl/workbook.xml")
	if err == nil {
		err = xml.Unmarshal(raw, &book)
	}
	if err == nil && len(book.Sheets) == 0 {
		err = errors.New("downloads: a workbook without sheets")
	}
	if err != nil {
		return nil, false, err
	}
	if raw, err = part("xl/_rels/workbook.xml.rels"); err == nil {
		err = xml.Unmarshal(raw, &rels)
	}
	if err != nil {
		return nil, false, err
	}
	sheet := ""
	for _, r := range rels.Rels {
		if r.ID == book.Sheets[0].RID {
			sheet = path.Clean(path.Join("xl", strings.TrimPrefix(r.Target, "/xl/")))
		}
	}
	var shared []string
	if raw, err := part("xl/sharedStrings.xml"); err == nil {
		var sst struct {
			SI []struct {
				T string `xml:"t"`
				R []struct {
					T string `xml:"t"`
				} `xml:"r"`
			} `xml:"si"`
		}
		if err := xml.Unmarshal(raw, &sst); err != nil {
			return nil, false, err
		}
		for _, si := range sst.SI {
			t := si.T
			for _, r := range si.R {
				t += r.T
			}
			shared = append(shared, t)
		}
	}
	raw, err = part(sheet)
	if err != nil {
		return nil, false, err
	}
	var data struct {
		Rows []struct {
			Cells []struct {
				Ref  string `xml:"r,attr"`
				Type string `xml:"t,attr"`
				V    string `xml:"v"`
				IS   string `xml:"is>t"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.Unmarshal(raw, &data); err != nil {
		return nil, false, err
	}
	var rows [][]string
	for _, r := range data.Rows {
		if len(rows) == previewRows {
			return rows, true, nil
		}
		var row []string
		for _, c := range r.Cells {
			col := len(row) // a writer may leave out the reference
			if c.Ref != "" {
				col = column(c.Ref)
			}
			if col < 0 || col >= previewColumns {
				continue
			}
			for len(row) <= col {
				row = append(row, "")
			}
			v := c.V
			switch c.Type {
			case "s":
				if i, err := strconv.Atoi(c.V); err == nil && i >= 0 && i < len(shared) {
					v = shared[i]
				}
			case "inlineStr":
				v = c.IS
			}
			row[col] = v
		}
		rows = append(rows, clip(row))
	}
	return rows, false, nil
}

// column is the 0-based column of a cell reference such as "C7".
func column(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		n = n*26 + int(r-'A'+1)
	}
	return n - 1
}
