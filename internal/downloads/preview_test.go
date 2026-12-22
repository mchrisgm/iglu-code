package downloads

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewsShowTextTablesThumbnailsAndPageCounts(t *testing.T) {
	dir := t.TempDir()
	put := func(name string, body []byte) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, body, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	var lines strings.Builder
	for i := range 250 {
		lines.WriteString("line ")
		lines.WriteString(strings.Repeat("x", i%3))
		lines.WriteString("\n")
	}
	text, err := preview(put("t", []byte(lines.String())), File{Path: "notes.md", MIME: "text/plain; charset=utf-8", Size: int64(lines.Len())})
	if err != nil || text.Kind != "text" || len(text.Lines) != 200 || !text.Truncated {
		t.Errorf("text %d lines, truncated %v, %v", len(text.Lines), text.Truncated, err)
	}
	csvBody := "desk,pnl\nRates,\"1,200\"\nCredit,-3\n"
	table, err := preview(put("c", []byte(csvBody)), File{Path: "out/p.csv", MIME: "text/plain; charset=utf-8", Size: int64(len(csvBody))})
	if err != nil || table.Kind != "table" || len(table.Rows) != 3 || table.Rows[1][1] != "1,200" || table.Truncated {
		t.Errorf("csv %+v %v", table, err)
	}

	var book bytes.Buffer
	zw := zip.NewWriter(&book)
	for name, body := range map[string]string{
		"xl/workbook.xml": `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
			`<sheets><sheet name="P&amp;L" sheetId="1" r:id="rId1"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml":       `<sst><si><t>desk</t></si><si><r><t>Ra</t></r><r><t>tes</t></r></si></sst>`,
		"xl/worksheets/sheet1.xml":   `<worksheet><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="C1" t="inlineStr"><is><t>note</t></is></c></row><row><c r="A2" t="s"><v>1</v></c><c r="B2"><v>1200.5</v></c></row></sheetData></worksheet>`,
	} {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	sheet, err := preview(put("x", book.Bytes()), File{Path: "pnl.xlsx", MIME: "application/zip"})
	if err != nil || sheet.Kind != "table" || len(sheet.Rows) != 2 || sheet.Rows[0][2] != "note" || sheet.Rows[1][0] != "Rates" || sheet.Rows[1][1] != "1200.5" {
		t.Errorf("xlsx %+v %v", sheet, err)
	}

	img := image.NewRGBA(image.Rect(0, 0, 1000, 500))
	img.Set(10, 10, color.RGBA{R: 255, A: 255})
	var pic bytes.Buffer
	_ = png.Encode(&pic, img)
	thumb, err := preview(put("i", pic.Bytes()), File{Path: "chart.png", MIME: "image/png"})
	if err != nil || thumb.Kind != "image" || !strings.HasPrefix(thumb.Thumbnail, "data:image/png;base64,") {
		t.Fatalf("image %v", err)
	}

	pdf := "%PDF-1.4\n1 0 obj << /Type /Catalog /Pages 2 0 R >> endobj\n2 0 obj << /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >> endobj\n" +
		"3 0 obj << /Type /Page >> endobj\n4 0 obj << /Type /Page >> endobj\n5 0 obj << /Type /Page >> endobj\n"
	pages, err := preview(put("p", []byte(pdf)), File{Path: "deck.pdf", MIME: "application/pdf"})
	if err != nil || pages.Kind != "pdf" || pages.Pages != 3 || pages.Lines != nil {
		t.Errorf("pdf %+v %v", pages, err)
	}
	// Most PDFs keep their page tree in a compressed object stream.
	var objects bytes.Buffer
	zlw := zlib.NewWriter(&objects)
	_, _ = zlw.Write([]byte("1 0 2 40 << /Type /Catalog /Pages 2 0 R >> << /Type /Pages /Kids [3 0 R] /Count 12 >>"))
	_ = zlw.Close()
	packed := "%PDF-1.7\n5 0 obj\n<< /Type /ObjStm /N 2 /First 9 /Filter /FlateDecode /Length 99 >>\nstream\r\n" + objects.String() + "\nendstream\nendobj\n"
	if got, err := preview(put("q", []byte(packed)), File{Path: "deck.pdf", MIME: "application/pdf"}); err != nil || got.Pages != 12 {
		t.Errorf("a PDF with object streams %+v %v", got, err)
	}
	bin, err := preview(put("b", []byte{0, 1, 2}), File{Path: "x.bin", MIME: "application/octet-stream", Size: 3})
	if err != nil || bin.Kind != "none" {
		t.Errorf("binary %+v", bin)
	}
}
