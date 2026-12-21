package webui

import (
	"io/fs"
	"testing"
)

func TestTheBuiltAppIsEmbedded(t *testing.T) {
	if _, err := fs.Stat(Files(), "index.html"); err != nil {
		t.Fatalf("index.html is not in the embedded build: %v", err)
	}
	// The installable app (spec §29.4) needs these next to index.html.
	for _, name := range []string{"manifest.webmanifest", "sw.js", "offline.html", "icons/icon-192.png"} {
		if _, err := fs.Stat(Files(), name); err != nil {
			t.Errorf("%s is not in the embedded build: %v", name, err)
		}
	}
	assets, err := fs.ReadDir(Files(), "assets")
	if err != nil || len(assets) == 0 {
		t.Fatalf("no files under assets/ in the embedded build: %v", err)
	}
}
