package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/servers"
)

// releaseDir is where the image and docs/admin/upgrading.md put the signed
// programs of a release.
const releaseDir = "/usr/local/share/iglu/release"

// The mock's igloos and nodes run what one release ago came with Iglu, and this
// one came with the next (spec §30 "a fake release with an agent rollout").
const mockOldRelease, mockRelease = "v1.4.0", "v1.5.0"

// updates are the agent and iglu-hostd that came with this Iglu (spec §15.4).
// Without a release key, or without signed programs, there are none.
// What is wrong with them stops no server: it logs, and offers none.
func updates(mock bool, server *servers.Server) igloos.Updates {
	out := igloos.Updates{Hold: func() string { return mixedVersions(server.Known()) }}
	if mock {
		out.Programs = release.Programs{
			"mock-agent": {Program: release.Agent, Version: mockRelease, Platform: release.Platform},
			os.DevNull:   {Program: release.Hostd, Version: mockRelease, Platform: release.Platform},
		}
		return out
	}
	dir := os.Getenv("IGLU_RELEASE_DIR")
	if dir == "" {
		dir = releaseDir
	}
	all, err := release.Dir(dir)
	if err != nil {
		slog.Error("the signed programs for igloos and nodes cannot be read, so none are offered", "event", "release.unreadable", "error", err.Error())
	}
	for path, f := range all {
		// Igloos and nodes check it again, with the key they were built with.
		if err := f.Verify(release.Key); err != nil {
			slog.Error("a program for igloos and nodes is not offered", "event", "release.refused", "path", path, "version", f.Version, "error", err.Error())
			delete(all, path)
		}
	}
	out.Programs = all
	return out
}

// mixedVersions says that igloos and nodes wait while the servers are upgraded:
// only the new ones have the new agent, and any of them may be asked for it.
func mixedVersions(known []servers.Instance) string {
	for _, i := range known {
		if i.Version != known[0].Version {
			return "Iglu's servers run different versions. Igloos are updated once all of them have the same."
		}
	}
	return ""
}

// releaseProgram serves igloos the programs that are for them.
func releaseProgram(u igloos.Updates) func(context.Context, string) (string, error) {
	return func(_ context.Context, sum string) (string, error) {
		path := u.Programs.Path(sum)
		if u.Programs[path].Program == release.Hostd { // nodes are sent theirs
			return "", nil
		}
		return path, nil
	}
}
