package agent

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// dev owns ~/work, so it can be a link to a folder only root may read.
func TestDiskUsageAndPinsReadNothingThroughALinkedWorkFolder(t *testing.T) {
	outside, work := t.TempDir(), filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(filepath.Join(outside, "private", ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "private", ".nvmrc"), []byte("22.1.0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, work); err != nil {
		t.Fatal(err)
	}
	if got := measure(context.Background(), work); len(got.Folders) != 0 || got.Rest != 0 {
		t.Errorf("disk usage read through the link: %+v", got)
	}
	s := &Server{Git: Git{WorkDir: work}}
	w := httptest.NewRecorder()
	s.pins(w, httptest.NewRequest("GET", "/pins", nil))
	var pins agentapi.Pins
	_ = json.Unmarshal(w.Body.Bytes(), &pins)
	if len(pins.Repos) != 0 {
		t.Errorf("pins read through the link: %v", pins.Repos)
	}
}
