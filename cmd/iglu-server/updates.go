package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/servers"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/upgrade"
)

// releaseDir is where the image and docs/admin/upgrading.md put the signed
// programs of a release.
const releaseDir = "/usr/local/share/iglu/release"

// The mock's igloos and nodes run what one release ago came with Iglu, and this
// one came with the next (spec §30 "a fake release with an agent rollout").
// The one after that was only checked.
const mockOldRelease, mockRelease, mockNextRelease = "v1.4.0", "v1.5.0", "v1.6.0"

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
	out.Programs, out.Settled = all, igloos.UpdateSettled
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

// seedMockUpgrades is what `iglu-admin upgrade` left behind in the mock: one
// upgrade that went back by itself, the one after it, and the check of the
// next release (spec §15.4, §30).
func seedMockUpgrades(ctx context.Context, pool *pgxpool.Pool) error {
	works, tooOld := true, false
	next := upgrade.Report{
		Version: mockNextRelease, CheckedAt: time.Now().Add(-3 * time.Hour).UTC(), Servers: []upgrade.Server{{Host: "iglu-1", Version: mockRelease}},
		Notes: []upgrade.Note{
			{Version: "1.6.0", Title: "Hand an igloo to a colleague", Body: "Give an igloo to someone on your team, with its files and its jobs, from its **Settings** tab."},
			{Version: "1.6.0", Title: "Jobs that start from a tag", Body: "A job can run each time somebody pushes a tag to its repository."},
		},
		Steps:      []upgrade.Step{{Version: "1.6.0", Step: "Give the Proxmox token the privilege Mapping.Use first, or igloos with a GPU do not start."}},
		Migrations: []store.Migration{{Name: "01000_transfers.sql"}, {Name: "01001_job_tags.sql"}, {Name: "01002_drop_old_job_runs.sql", Needs: mockOldRelease}},
		Agents:     []upgrade.Agent{{Version: mockOldRelease, Protocol: 1, Supported: true, Igloos: 1}},
		Templates:  []upgrade.Template{{ID: "base", Version: "2026.12.1", Agent: mockOldRelease, Supported: &works}, {ID: "base", Version: "2026.11.1", Agent: "v1.2.0", Supported: &tooOld}},
		Nodes:      []upgrade.Node{{Node: "pve-mock-2", Hostd: mockOldRelease}}, Problems: []string{},
	}
	if err := next.Save(ctx, pool); err != nil {
		return err
	}
	_, err := pool.Exec(ctx, `INSERT INTO upgrades (host, from_version, version, state, detail, started_at, ended_at) VALUES
		('iglu-1', $1, $2, 'rolled_back', $2 || ' was not ready, so the release before runs again: these checks fail: proxmox', now() - interval '9 days', now() - interval '9 days' + interval '6 minutes'),
		('iglu-1', $1, $2, 'done', '', now() - interval '8 days', now() - interval '8 days' + interval '3 minutes')`, mockOldRelease, mockRelease)
	return err
}
