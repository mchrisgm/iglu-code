package main

import (
	"encoding/json"
	"slices"
	"testing"
)

// The staging folder changes at a restart only, so until then the old one is
// judged too (spec §18).
func TestTheStagingFolderInUseIsJudged(t *testing.T) {
	set := map[string]string{"storage.staging_path": "/srv/new", "configio.backup_path": "/srv/backups", "desktop.shared_path": "/srv/desktops"}
	decode := func(key string, into any) error {
		raw, _ := json.Marshal(set[key])
		return json.Unmarshal(raw, into)
	}
	names := func(inUse string) (out []string) {
		t.Helper()
		folders, err := ownFolders(config{}, decode, func(string) string { return "" }, inUse)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range folders {
			out = append(out, f.Name+"="+f.Path)
		}
		return out
	}
	if got := names("/srv/new"); !slices.Equal(got, []string{"Download staging=/srv/new", "Configuration backups=/srv/backups", "Desktop recordings and files=/srv/desktops"}) {
		t.Errorf("after a restart: %q", got)
	}
	for _, was := range []string{"/srv/old", ""} {
		if got := names(was); !slices.Contains(got, "Download staging=/srv/new") || !slices.Contains(got, "Download staging until Iglu restarts="+was) {
			t.Errorf("before a restart, with %q in use: %q", was, got)
		}
	}
}
