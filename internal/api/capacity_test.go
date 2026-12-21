package api

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/settings"
)

func TestAdmissionQueuesPastTheClustersCapacityFirstInFirstOut(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	// One 4-core node: with the default 3x overcommit, igloos may take 12 cores.
	if _, err := pool.Exec(ctx, `
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at) VALUES ('pve1', true, 4, 65536, 1000, 0, now());
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant',
			'{"igloos.max_igloos": 5, "igloos.max_running_igloos": 5, "igloos.cores": 8, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`); err != nil {
		t.Fatal(err)
	}
	create := func(name string, cores int) Igloo {
		t.Helper()
		rec := sendJSONKeyed(s, "/api/igloos", "", `{"name":"`+name+`","template_id":"base","settings":{"igloos.cores":`+strconv.Itoa(cores)+`}}`, dave)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("create %s = %d %s", name, rec.Code, rec.Body)
		}
		return decode[Igloo](t, rec)
	}
	if one := create("one", 8); one.Waiting != nil {
		t.Fatalf("8 of 12 cores waits: %+v", one.Waiting)
	}
	two := create("two", 8)
	if two.Status != IglooStatusWaiting || two.Waiting == nil || two.Waiting.Reason != "Waiting for capacity: the cluster has 8 of 12 cores committed." {
		t.Fatalf("past the cluster's cores = %+v", two)
	}
	// A small request that would fit still queues behind the earlier one.
	three := create("three", 1)
	if three.Waiting == nil || three.Waiting.Reason != "Waiting for capacity: requests made earlier go first." {
		t.Fatalf("behind a waiting request = %+v", three)
	}
	list := decode[ListIgloos200JSONResponse](t, send(s, http.MethodGet, "/api/igloos", "", dave))
	at := map[string]int{}
	for _, i := range list.Igloos {
		if i.Waiting != nil {
			at[i.Name] = i.Waiting.Position
		}
	}
	if at["two"] != 1 || at["three"] != 2 {
		t.Errorf("queue positions = %v, want two 1, three 2", at)
	}

	// Once the first igloo stops, both get in, oldest first.
	if _, err := pool.Exec(ctx, `UPDATE igloos SET status = 'stopped' WHERE name = 'one'`); err != nil {
		t.Fatal(err)
	}
	if err := s.igloos.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	var waiting int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM igloos WHERE wait_action IS NOT NULL`).Scan(&waiting); err != nil || waiting != 0 {
		t.Errorf("%d still wait (%v)", waiting, err)
	}

	// The global running cap holds too.
	if _, err := pool.Exec(ctx, `INSERT INTO settings (key, value_json) VALUES ('capacity.max_running_igloos_global', '2')`); err != nil {
		t.Fatal(err)
	}
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s.igloos.Settings = config
	if four := create("four", 1); four.Waiting == nil || four.Waiting.Reason != "Waiting for capacity: 2 of 2 igloos are running." {
		t.Errorf("past the global cap = %+v", four.Waiting)
	}
}
