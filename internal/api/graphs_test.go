package api

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

func TestIglooGraphsAreForWhoeverMaySeeTheIgloo(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave") // no role
	erin := signIn(t, s, "microsoft", "erin") // auditor: igloos.read_all

	fake := proxmox.NewFake(9000)
	s.igloos = igloos.New(pool, fake, s.audit, nil, 20000, 29999)
	upid, err := fake.Clone(ctx, proxmox.CloneRequest{Node: proxmox.FakeNode, Template: 9000, NewID: 20001, Hostname: "iglu-alpha"})
	if err == nil {
		err = fake.Wait(ctx, upid)
	}
	if err == nil {
		err = fake.Configure(ctx, proxmox.FakeNode, 20001, url.Values{"cores": {"2"}, "memory": {"4096"}})
	}
	var id string
	if err == nil {
		err = pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, node, vmid)
			SELECT id, 'alpha', 'saved', $1, 20001 FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`, proxmox.FakeNode).Scan(&id)
	}
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/igloos/" + id + "/graphs"

	for who, want := range map[*http.Cookie]int{alice: 200, erin: 200, dave: 404} {
		if rec := call(s, http.MethodGet, path+"?timeframe=day", who); rec.Code != want {
			t.Errorf("GET as %s = %d, want %d", who.Value[:4], rec.Code, want)
		}
	}
	if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, path+"?timeframe=month", alice); rec.Code != http.StatusBadRequest {
		t.Errorf("a month = %d, want 400", rec.Code)
	}

	g := decode[IglooGraphs](t, call(s, http.MethodGet, path, alice))
	if g.Timeframe != IglooGraphsTimeframeHour || !g.StorageOnly || len(g.Points) != 60 {
		t.Fatalf("default = %s, storage only %v, %d points", g.Timeframe, g.StorageOnly, len(g.Points))
	}
	if p := g.Points[59]; p.DiskMax == nil || p.Cpu != nil || p.Time.IsZero() {
		t.Errorf("a saved igloo's sample %+v", p)
	}

	// Proxmox gone: a readable 503, never Proxmox's own words.
	if _, err := pool.Exec(ctx, "UPDATE igloos SET vmid = 20099, status = 'running' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	rec := call(s, http.MethodGet, path+"?timeframe=week", alice)
	if rec.Code != http.StatusServiceUnavailable || decode[Error](t, rec).Error != "statistics_unavailable" {
		t.Errorf("unreadable = %d %s", rec.Code, rec.Body)
	}
}
