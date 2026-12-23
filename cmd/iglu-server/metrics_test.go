package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/status"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/store/storetest"
)

// A worker name in the status table that nothing registers would leave its
// component operational however long the real worker is silent (spec §19.6).
func TestTheStatusPageWatchesWorkersThatExist(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	registered := map[string]bool{}
	name := regexp.MustCompile(`monitor\.(?:(?:Every|OnLeader)\([a-zA-Z]+|Register\(?)(?:, |)"([a-z-]+)"`)
	for _, f := range files {
		src, err := os.ReadFile(f) //nolint:gosec // G304: this package's own files
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range name.FindAllStringSubmatch(string(src), -1) {
			registered[m[1]] = true
		}
	}
	for _, w := range status.WatchedWorkers() {
		if !registered[w] {
			t.Errorf("the status page watches %q, which no worker here is called", w)
		}
	}
}

func TestTheFeatureGaugesCountWhatIsThere(t *testing.T) {
	ctx := t.Context()
	pool, err := store.Open(ctx, storetest.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := store.Prepare(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO users (id, display_name) VALUES ('00000000-0000-4000-8000-000000000001', 'Jane')`,
		`INSERT INTO igloos (id, owner_id, name, status) VALUES
			('a1000000-0000-4000-8000-000000000000', '00000000-0000-4000-8000-000000000001', 'one', 'running'),
			('a2000000-0000-4000-8000-000000000000', '00000000-0000-4000-8000-000000000001', 'two', 'stopped')`,
		`INSERT INTO sites (igloo_id, owner_id, name, type, port, exposure, state, ended_at) VALUES
			('a1000000-0000-4000-8000-000000000000', '00000000-0000-4000-8000-000000000001', 'alpha', 'live_port', 80, 'firm', 'live', NULL),
			('a1000000-0000-4000-8000-000000000000', '00000000-0000-4000-8000-000000000001', 'beta', 'live_port', 81, 'firm', 'revoked', now())`,
		`INSERT INTO data_sources (id, slug, name, type, environment, classification, auth_modes_allowed, discoverable) VALUES
			('00000000-0000-4000-8000-0000000000d1', 'share', 'Share', 'smb', 'uat', 'internal', '{service}', true), ('00000000-0000-4000-8000-0000000000d2', 'pg', 'Postgres', 'postgres', 'uat', 'internal', '{service}', true),
			('00000000-0000-4000-8000-0000000000d3', 'late', 'Late', 'nfs', 'uat', 'internal', '{service}', true)`,
		`INSERT INTO data_attachments (igloo_id, source_id, mode, auth_mode, status_reason) VALUES
			('a1000000-0000-4000-8000-000000000000', '00000000-0000-4000-8000-0000000000d1', 'read', 'service', ''),
			('a1000000-0000-4000-8000-000000000000', '00000000-0000-4000-8000-0000000000d2', 'read', 'service', ''),
			('a1000000-0000-4000-8000-000000000000', '00000000-0000-4000-8000-0000000000d3', 'read', 'service', 'It appears in /mnt/drives when the igloo next starts.'),
			('a2000000-0000-4000-8000-000000000000', '00000000-0000-4000-8000-0000000000d1', 'read', 'service', '')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
	}
	var state metrics.State
	if err := featureCounts(ctx, store.New(pool), &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Sites) != 1 || state.Sites[0] != (metrics.SiteCount{Exposure: "firm", State: "live", Sites: 1}) {
		t.Errorf("sites = %+v, want the one that has not ended", state.Sites)
	}
	if state.Drives["mounted"] != 1 || state.Drives["pending"] != 1 || len(state.Drives) != 2 {
		t.Errorf("drives = %v, want the running igloo's two drives", state.Drives)
	}
	if len(state.ChangeRequests) != 0 {
		t.Errorf("change requests = %v", state.ChangeRequests)
	}
}
