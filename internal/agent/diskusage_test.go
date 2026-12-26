package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMeasureNamesTheLargestFoldersAndAddsUpTheRest(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, size int) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("big/a/b/data.bin", 900<<10)
	write("big/more.bin", 300<<10)
	write("loose.txt", 64<<10)
	for i := range 11 { // eleven small folders: the smallest ones join the rest
		write("small"+strconv.Itoa(i)+"/f", (i+1)*8<<10)
	}
	if err := os.Symlink("/", filepath.Join(dir, "root-link")); err != nil {
		t.Fatal(err)
	}

	got := measure(context.Background(), dir)
	if !got.Complete || got.Path != dir || len(got.Folders) != 10 {
		t.Fatalf("usage = %+v", got)
	}
	if got.Folders[0].Name != "big" || got.Folders[0].Bytes < 1200<<10 || got.Folders[1].Name != "small10" {
		t.Errorf("largest = %+v", got.Folders[:2])
	}
	// loose.txt, the link itself, and the two smallest folders.
	if got.Rest < 64<<10+8<<10+16<<10 || got.Rest > 1<<20 {
		t.Errorf("rest = %d", got.Rest)
	}
}

func TestMeasureSaysWhenItRanOutOfTime(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o750); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := measure(ctx, dir); got.Complete {
		t.Errorf("a walk that could not run claims to be complete: %+v", got)
	}
	if got := measure(context.Background(), filepath.Join(dir, "missing")); !got.Complete || len(got.Folders) != 0 || got.Folders == nil {
		t.Errorf("no work folder = %+v", got)
	}
}

// dev can nest folders without end, and each level holds a folder open.
func TestDiskUsageStopsCountingBelowTheDeepestLevel(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, strings.Repeat("d/", maxDepth+2)), 0o750); err != nil {
		t.Fatal(err)
	}
	if got := measure(context.Background(), dir); got.Complete || len(got.Folders) != 1 {
		t.Errorf("a tree deeper than is counted: %+v", got)
	}
}
