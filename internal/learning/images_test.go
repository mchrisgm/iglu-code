package learning

import (
	"bytes"
	"image"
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
