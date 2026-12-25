package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/capacity"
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
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen) VALUES ('pve1', true, 4, 65536, 1000, 0, now(), now());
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

	// Proxmox hides the size of the nodes from a token that may not audit them.
	exec(t, pool, `UPDATE capacity_nodes SET cores = 0, memory_mb = 0`)
	if hidden := create("hidden", 1); hidden.Waiting == nil || !strings.Contains(hidden.Waiting.Reason, "may not audit nodes") {
		t.Errorf("nodes of unknown size = %+v", hidden.Waiting)
	}
	exec(t, pool, `DELETE FROM igloos WHERE name = 'hidden'; UPDATE capacity_nodes SET cores = 4, memory_mb = 65536`)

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

func TestAGroupOnLegalHoldHasItsNewIgloosHeld(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	dave, alice := signIn(t, s, "microsoft", "dave"), signIn(t, s, "microsoft", "alice")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	exec(t, pool, `
		INSERT INTO settings (key, value_json) VALUES ('saving.legal_hold_groups', '["held people"]');
		INSERT INTO groups (name) VALUES ('Held People'), ('Held Desk');
		INSERT INTO group_parents (group_id, parent_group_id) SELECT c.id, p.id FROM groups c, groups p WHERE c.name = 'Held Desk' AND p.name = 'Held People';
		INSERT INTO group_members (group_id, user_id) SELECT g.id, u.id FROM groups g, users u WHERE g.name = 'Held Desk' AND u.display_name = 'Alice Adams';
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant',
			'{"igloos.max_igloos": 5, "igloos.max_running_igloos": 5, "igloos.cores": 2, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`)
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s.igloos.Settings = config
	for who, held := range map[*http.Cookie]bool{dave: false, alice: true} {
		made := sendJSONKeyed(s, "/api/igloos", "", `{"name":"work","template_id":"base","settings":{"igloos.cores":1}}`, who)
		if made.Code != http.StatusAccepted || strings.Contains(made.Body.String(), "hold") {
			t.Fatalf("create = %d %s", made.Code, made.Body)
		}
		ig, err := s.igloos.Get(ctx, decode[Igloo](t, made).Id.String())
		if err != nil || ig.LegalHold != held {
			t.Errorf("legal hold %t, want %t (%v)", ig.LegalHold, held, err)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'igloo.legal_hold' AND actor_user_id IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d igloo.legal_hold records of Iglu's own, %v", n, err)
	}
}

func TestPriorityGroupsJumpTheQueueAndAdminsCancelAndPromote(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	dave := signIn(t, s, "microsoft", "dave")
	alice := signIn(t, s, "microsoft", "alice")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var support string
	if err := pool.QueryRow(ctx, `INSERT INTO groups (name) VALUES ('Production Support') RETURNING id::text`).Scan(&support); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO settings (key, value_json) VALUES ('capacity.max_running_igloos_global', '1'), ('capacity.priority_groups', '["production support"]');
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant',
			'{"igloos.max_igloos": 5, "igloos.max_running_igloos": 5, "igloos.cores": 2, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO group_members (group_id, user_id) VALUES ($1, $2)`, support, userID(t, pool, "Alice Adams")); err != nil {
		t.Fatal(err)
	}
	config := settings.New(pool)
	if err := config.Load(ctx); err != nil {
		t.Fatal(err)
	}
	s.igloos.Settings = config
	create := func(who *http.Cookie, name string) Igloo {
		t.Helper()
		rec := sendJSONKeyed(s, "/api/igloos", "", `{"name":"`+name+`","template_id":"base","settings":{"igloos.cores":1}}`, who)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("create %s = %d %s", name, rec.Code, rec.Body)
		}
		return decode[Igloo](t, rec)
	}
	create(dave, "running")
	first, second := create(dave, "first"), create(dave, "second")
	urgent := create(alice, "urgent") // a priority group's request goes ahead of the others
	if urgent.Waiting == nil {
		t.Fatal("past the global cap, the priority request still waits for the running one")
	}
	order := func() []string {
		t.Helper()
		rows, err := pool.Query(ctx, `SELECT name FROM igloos WHERE wait_action IS NOT NULL ORDER BY wait_priority DESC, wait_since, id`)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
			names = append(names, n)
		}
		return names
	}
	if got := order(); strings.Join(got, " ") != "urgent first second" {
		t.Errorf("queue = %v, want urgent first second", got)
	}
	// With room for one, it is the priority request that gets in, though the
	// others asked before it.
	if _, err := pool.Exec(ctx, `UPDATE igloos SET status = 'stopped' WHERE name = 'running'`); err != nil {
		t.Fatal(err)
	}
	if err := s.igloos.AdmitWaiting(ctx); err != nil {
		t.Fatal(err)
	}
	if got := order(); strings.Join(got, " ") != "first second" {
		t.Errorf("after room for one = %v, want first second", got)
	}
	create(alice, "urgent-2")

	// An admin promotes the last request to the front, and cancels another.
	if rec := send(s, http.MethodPost, "/api/admin/capacity/queue/"+second.Id.String()+"/promote", "", carol); rec.Code != http.StatusOK {
		t.Fatalf("promote = %d %s", rec.Code, rec.Body)
	}
	if got := order(); strings.Join(got, " ") != "second urgent-2 first" {
		t.Errorf("after promoting = %v", got)
	}
	if rec := send(s, http.MethodPost, "/api/admin/capacity/queue/"+first.Id.String()+"/promote", "", dave); rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Errorf("an owner promoting their own request = %d", rec.Code)
	}
	if rec := send(s, http.MethodPost, "/api/admin/capacity/queue/"+first.Id.String()+"/cancel", "", carol); rec.Code != http.StatusAccepted {
		t.Fatalf("admin cancel = %d %s", rec.Code, rec.Body)
	}
	if rec := send(s, http.MethodPost, "/api/admin/capacity/queue/"+first.Id.String()+"/cancel", "", carol); rec.Code != http.StatusNotFound {
		t.Errorf("cancelling a deleted request = %d", rec.Code)
	}
	if got := order(); strings.Join(got, " ") != "second urgent-2" {
		t.Errorf("after cancelling = %v", got)
	}
	var told int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'igloo.admission' AND title = 'first was taken out of the queue'`).Scan(&told); err != nil || told != 1 {
		t.Errorf("owner told %d times (%v)", told, err)
	}
}

func TestTheCapacityPageAndTheDialogsEstimate(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	carol := signIn(t, s, "microsoft", "carol") // admin
	dave := signIn(t, s, "microsoft", "dave")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	s.capacity = capacity.New(pool)
	if _, err := pool.Exec(ctx, `
		INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at, last_seen) VALUES ('pve1', true, 4, 65536, 1000, 100, now(), now());
		INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000);
		WITH p AS (INSERT INTO policies (name, kind, fields) VALUES ('All', 'grant',
			'{"igloos.max_igloos": 5, "igloos.max_running_igloos": 5, "igloos.cores": 8, "igloos.allowed_templates": ["base"]}') RETURNING id)
		INSERT INTO group_policies (group_id, policy_id) SELECT g.id, p.id FROM groups g, p WHERE g.name = 'Everyone';`); err != nil {
		t.Fatal(err)
	}
	estimate := func(cores int) CapacityEstimate {
		t.Helper()
		return decode[CapacityEstimate](t, send(s, http.MethodGet, "/api/capacity/estimate?cores="+strconv.Itoa(cores)+"&memory_mb=4096&disk_gb=20", "", dave))
	}
	if e := estimate(8); !e.Admits || e.Waiting != 0 {
		t.Errorf("an empty cluster = %+v", e)
	}
	for _, name := range []string{"one", "two"} {
		if rec := sendJSONKeyed(s, "/api/igloos", "", `{"name":"`+name+`","template_id":"base","settings":{"igloos.cores":8}}`, dave); rec.Code != http.StatusAccepted {
			t.Fatalf("create = %d %s", rec.Code, rec.Body)
		}
	}
	if e := estimate(2); e.Admits || e.Reason == nil || *e.Reason != "Waiting for capacity: requests made earlier go first." || e.Waiting != 1 {
		t.Errorf("behind a waiting request = %+v", e)
	}

	got := decode[CapacityReport](t, send(s, http.MethodGet, "/api/admin/capacity?range=7d", "", carol))
	if got.Cores.Size != 4 || got.Cores.Limit != 12 || got.Cores.Committed != 8 || got.DiskGb.Limit != 850 || got.Range != "7d" {
		t.Errorf("gauges = %+v %+v", got.Cores, got.DiskGb)
	}
	if len(got.Queue) != 1 || got.Queue[0].Igloo.Name != "two" || got.Queue[0].Position != 1 || !got.Queue[0].CanManage || got.Queue[0].Priority != "normal" {
		t.Errorf("queue = %+v", got.Queue)
	}
	if len(got.TopPeople) != 1 || got.TopPeople[0].Name != "Dave Diaz" || got.TopPeople[0].Cores != 8 {
		t.Errorf("top people = %+v", got.TopPeople)
	}
	if rec := send(s, http.MethodGet, "/api/admin/capacity", "", dave); rec.Code != http.StatusForbidden {
		t.Errorf("a person without ops.live.view = %d", rec.Code)
	}
}
