package webui

import (
	"io/fs"
	"testing"
)

func TestTheBuiltAppIsEmbedded(t *testing.T) {
	if _, err := fs.Stat(Files(), "index.html"); err != nil {
		t.Fatalf("index.html is not in the embedded build: %v", err)
	}
	assets, err := fs.ReadDir(Files(), "assets")
	if err != nil || len(assets) == 0 {
		t.Fatalf("no files under assets/ in the embedded build: %v", err)
	}
}
