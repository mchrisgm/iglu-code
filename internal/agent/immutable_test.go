package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImmutableStopsWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	file, err := os.Create(path) // #nosec G304 -- a test's own temporary file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	if err := immutable(file, true); err != nil {
		t.Skipf("this file system or container cannot set the flag: %v", err)
	}
	if err := os.Remove(path); err == nil {
		t.Error("an immutable file was removed")
	}
	if err := immutable(file, false); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Errorf("after clearing the flag: %v", err)
	}
}
