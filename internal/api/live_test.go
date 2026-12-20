package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

func TestTheLiveSnapshotShowsWhatTheRoleReaches(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	jane := signIn(t, s, "microsoft", "jane") // helpdesk: ops.live.view everywhere
	carol := signIn(t, s, "microsoft", "carol")
	alice := signIn(t, s, "microsoft", "alice")
	erin := signIn(t, s, "microsoft", "erin") // viewer: no ops.live.view
	dave := signIn(t, s, "microsoft", "dave") // no role
	signIn(t, s, "microsoft", "bob")          // CC-100
	signIn(t, s, "microsoft", "nina")         // CC-700

	if rec := call(s, http.MethodGet, "/api/admin/live/snapshot", jane); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("without Proxmox = %d, want 503", rec.Code)
	}

	fake := proxmox.NewFake(9000)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-bobs"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		err = fake.Configure(ctx, proxmox.FakeNode, 20001, url.Values{"cores": {"2"}, "memory": {"4096"}})
	}
	if err == nil {
		upid, err = fake.Start(ctx, proxmox.FakeNode, 20001)
	}
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		_, err = pool.Exec(ctx, `INSERT INTO igloos (owner_id, name, status, node, vmid)
			SELECT id, 'bobs', 'running', $1, 20001 FROM users WHERE display_name = 'Bob Brown'
			UNION ALL SELECT id, 'ninas', 'stopped', $1, NULL FROM users WHERE display_name = 'Nina Nash'`, proxmox.FakeNode)
	}
	if err != nil {
		t.Fatal(err)
	}
	s.live = live.NewSampler(live.Sources{Resources: fake.Resources, Workers: func() []live.Worker { return nil }}.WithDatabase(store.New(pool)))

	get := func(who *http.Cookie) []string {
		t.Helper()
		rec := call(s, http.MethodGet, "/api/admin/live/snapshot", who)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d %s", rec.Code, rec.Body)
		}
		// The body is the LiveSnapshot schema, and nothing else.
		dec := json.NewDecoder(bytes.NewReader(rec.Body.Bytes()))
		dec.DisallowUnknownFields()
		var snap LiveSnapshot
		if err := dec.Decode(&snap); err != nil {
			t.Fatalf("not a LiveSnapshot: %v\n%s", err, rec.Body)
		}
		names := []string{}
		for _, ig := range snap.Igloos {
			names = append(names, ig.Name)
			if ig.Name == "bobs" && (ig.Cpu == nil || ig.MemoryMax == nil || *ig.MemoryMax == 0) {
				t.Errorf("a running igloo has no usage: %+v", ig)
			}
		}
		if snap.Header.Nodes == nil || len(*snap.Header.Nodes) == 0 {
			t.Error("no nodes in the header")
		}
		return names
	}
	if got := get(jane); len(got) != 2 {
		t.Errorf("helpdesk everywhere sees %v", got)
	}
	get(jane)

	rec := send(s, http.MethodPost, "/api/admin/role-assignments", `{"role_id":"`+roleNamed(t, s, carol, "helpdesk").Id.String()+
		`","principal_type":"user","principal_id":"`+userID(t, pool, "Alice Adams")+`","scope":{"type":"cost_centres","values":["CC-100"]}}`, carol)
	if rec.Code != http.StatusCreated {
		t.Fatalf("giving helpdesk = %d %s", rec.Code, rec.Body)
	}
	if got := get(alice); len(got) != 1 || got[0] != "bobs" {
		t.Errorf("helpdesk for CC-100 sees %v, want only bobs", got)
	}
	for _, who := range []*http.Cookie{erin, dave} {
		if rec := call(s, http.MethodGet, "/api/admin/live/snapshot", who); rec.Code != http.StatusForbidden {
			t.Errorf("without ops.live.view = %d, want 403", rec.Code)
		}
	}

	// Opening is audited once per session, not on every poll.
	var opened int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'live.open'`).Scan(&opened); err != nil {
		t.Fatal(err)
	}
	if opened != 2 {
		t.Errorf("live.open events = %d, want 2 (jane and alice)", opened)
	}
}
