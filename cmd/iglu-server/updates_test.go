package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/release/releasetest"
	"github.com/mchrisgm/iglu-code/internal/servers"
)

func TestIgloosWaitWhileServersRunDifferentVersions(t *testing.T) {
	if got := mixedVersions([]servers.Instance{{Version: "v1.2.0"}, {Version: "v1.2.0"}}); got != "" {
		t.Errorf("servers of one version hold updates: %q", got)
	}
	if mixedVersions([]servers.Instance{{Version: "v1.2.0"}, {Version: "v1.3.0"}}) == "" {
		t.Error("igloos are updated while a server is still the old one")
	}
}

func TestIgloosAreOnlyServedWhatIsForThem(t *testing.T) {
	serve := releaseProgram(igloos.Updates{Programs: release.Programs{
		"/r/agent": {Program: release.Agent, SHA256: "aa"},
		"/r/hostd": {Program: release.Hostd, SHA256: "bb"},
	}})
	for sum, want := range map[string]string{"aa": "/r/agent", "bb": "", "cc": ""} {
		if got, err := serve(context.Background(), sum); got != want || err != nil {
			t.Errorf("program %s = %q, %v, want %q", sum, got, err, want)
		}
	}
}

func TestOnlyProgramsSignedWithTheReleaseKeyAreOffered(t *testing.T) {
	path, _, key := releasetest.Signed(t, release.Agent, "v1.3.0", []byte("new program"))
	t.Setenv("IGLU_RELEASE_DIR", filepath.Dir(path))
	defer func(was string) { release.Key = was }(release.Key)
	for with, want := range map[string]int{key: 1, "": 0} {
		release.Key = with
		if got := updates(false, nil).Programs; len(got) != want {
			t.Errorf("with the key %q %d programs are offered, want %d", with, len(got), want)
		}
	}
	if err := os.WriteFile(path, []byte("another"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := updates(false, nil).Programs; len(got) != 0 {
		t.Errorf("a program that changed after it was signed is offered: %v", got)
	}
}
