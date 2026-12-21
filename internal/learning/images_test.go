package learning

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestImagesAreRasterAndAtMostTwoMegabytes(t *testing.T) {
	img, err := ImageOf(tinyPNG(t))
	if err != nil || img.ContentType != "image/png" || len(img.ID) != 64 {
		t.Fatalf("png = %+v, %v", img, err)
	}
	again, _ := ImageOf(tinyPNG(t))
	if again.ID != img.ID {
		t.Error("the same bytes should get the same id")
	}
	for name, data := range map[string][]byte{
		"svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`),
		"html":  []byte("<html><body>hi</body></html>"),
		"empty": nil,
		"large": append(tinyPNG(t), make([]byte, MaxImageBytes)...),
	} {
		if _, err := ImageOf(data); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// An upload keeps only its pixels (spec §31): bytes behind the image and
// words about it are gone, and only a JPEG stays the type it was.
func TestAnUploadIsDrawnAgain(t *testing.T) {
	hidden := []byte("PK\x03\x04 a zip behind the picture")
	var j, g bytes.Buffer
	if err := jpeg.Encode(&j, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	// A comment segment right after the start marker, as a camera's notes are.
	note := append([]byte{0xFF, 0xFE, 0, byte(len(hidden) + 2)}, hidden...) //nolint:gosec // G115: 31 bytes
	photo := append(append(append([]byte{}, j.Bytes()[:2]...), note...), j.Bytes()[2:]...)
	if err := gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 2, 2), color.Palette{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}
	webp, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==") // one pixel
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		data []byte
		want string
	}{
		"png":  {append(tinyPNG(t), hidden...), "image/png"},
		"jpeg": {photo, "image/jpeg"},
		"gif":  {append(g.Bytes(), hidden...), "image/png"},
		"webp": {webp, "image/png"},
	} {
		out, err := Redraw(c.data)
		if err != nil || bytes.Contains(out, hidden) {
			t.Errorf("%s: %v, hidden bytes kept: %v", name, err, bytes.Contains(out, hidden))
			continue
		}
		if img, err := ImageOf(out); err != nil || img.ContentType != c.want {
			t.Errorf("%s came back as %q (%v), want %s", name, img.ContentType, err, c.want)
		}
	}

	var wide bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&wide, image.NewGray(image.Rect(0, 0, 4001, 4001))); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"too many pixels":    wide.Bytes(),
		"a png in name only": append([]byte("\x89PNG\r\n\x1a\n"), hidden...),
		"svg":                []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
		"empty":              nil,
	} {
		if out, err := Redraw(data); err == nil {
			t.Errorf("%s was drawn again as %d bytes", name, len(out))
		}
	}
}

func TestAStepImageNeedsAnIDAndWords(t *testing.T) {
	base := func(step string) string {
		return "id: pics\nversion: 1\ntitle: Pics\naudience: [everyone]\nduration_min: 1\nsteps:\n  - title: One\n" + step
	}
	id := strings.Repeat("a", 64)
	if _, err := Parse([]byte(base("    image: " + id + "\n    image_alt: The Data tab\n"))); err != nil {
		t.Fatalf("good image refused: %v", err)
	}
	for name, step := range map[string]string{
		"no words":   "    image: " + id + "\n",
		"bad id":     "    image: ../etc/passwd\n    image_alt: x\n",
		"words only": "    image_alt: x\n",
	} {
		if _, err := Parse([]byte(base(step))); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
