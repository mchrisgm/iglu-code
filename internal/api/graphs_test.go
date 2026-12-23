package api

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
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

	// How busy its GPU was comes from the samples of every minute. A slice of a
	// card says only what memory it uses.
	at := g.Points[57].Time
	if _, err := pool.Exec(ctx, `UPDATE igloos SET status = 'running', gpu_json = '{"mode": "shared", "model": "Tesla T4 (shared)", "count": 1}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := fake.Start(ctx, proxmox.FakeNode, 20001); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO usage_samples (igloo_id, minute, user_id, cost_centre, igloo_name, template_id, status, running, cores, memory_mb, disk_gb, gpus, gpu_used, gpu_memory_used)
		SELECT i.id, s.minute, i.owner_id, '', i.name, '', 'running', true, 2, 4096, 20, 1, s.used, s.memory
		FROM igloos i, (VALUES ($2::timestamptz, 50::real, 25::real), ($3, NULL, 75)) s (minute, used, memory) WHERE i.id = $1`, id, at, at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	p := decode[IglooGraphs](t, call(s, http.MethodGet, path, alice)).Points
	if len(p) != 60 || p[57].Gpu == nil || *p[57].Gpu != 0.5 || *p[57].GpuMemory != 0.25 || p[58].Gpu != nil || *p[58].GpuMemory != 0.75 || p[56].Gpu != nil {
		t.Errorf("GPU points = %+v", p[56:])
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

func TestIglooTimelinePagesAndIsForWhoeverMaySeeTheIgloo(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave") // no role
	erin := signIn(t, s, "microsoft", "erin") // auditor: igloos.read_all
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status)
		SELECT id, 'alpha', 'running' FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO igloo_events (igloo_id, kind, data_json)
		SELECT $1, 'action.stop', jsonb_build_object('by', owner_id::text) FROM igloos WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO igloo_events (igloo_id, kind, data_json) VALUES ($1, 'action.done', '{"action":"stop"}')`, id); err != nil {
		t.Fatal(err)
	}
	path := "/api/igloos/" + id + "/timeline"
	for who, want := range map[*http.Cookie]int{alice: 200, erin: 200, dave: 404} {
		if rec := call(s, http.MethodGet, path, who); rec.Code != want {
			t.Errorf("GET as %s = %d, want %d", who.Value[:4], rec.Code, want)
		}
	}
	if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}

	first := decode[IglooTimeline](t, call(s, http.MethodGet, path+"?limit=1", alice))
	if len(first.Events) != 1 || first.Events[0].Kind != ActionDone || *first.Events[0].Action != "stop" || first.NextBefore == nil {
		t.Fatalf("first page = %+v", first)
	}
	rest := decode[IglooTimeline](t, call(s, http.MethodGet, path+"?before="+strconv.FormatInt(*first.NextBefore, 10), alice))
	if len(rest.Events) != 2 || rest.Events[0].Kind != ActionStop || *rest.Events[0].By != "Alice Adams" ||
		rest.Events[1].Kind != Created || rest.Events[1].Id != nil || rest.NextBefore != nil {
		t.Errorf("the rest = %+v", rest)
	}
	// A last page filled by the "created" entry, which has no ID, is the end.
	full := decode[IglooTimeline](t, call(s, http.MethodGet, path+"?limit=3", alice))
	if len(full.Events) != 3 || full.NextBefore != nil {
		t.Errorf("a full last page = %d events, next %v", len(full.Events), full.NextBefore)
	}
}

// Every kind the timeline shows is one the API describes.
func TestTimelineKindsAreInTheAPI(t *testing.T) {
	for _, k := range append([]string{"created"}, igloos.TimelineKinds...) {
		if !TimelineEventKind(k).Valid() {
			t.Errorf("%s is shown but not in api/openapi.yaml", k)
		}
	}
}

func TestIglooDiskUsageIsForWhoeverMaySeeTheIgloo(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	alice := signIn(t, s, "microsoft", "alice")
	dave := signIn(t, s, "microsoft", "dave") // no role
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return agentapi.Fake{} }
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, ip)
		SELECT id, 'alpha', 'stopped', '10.77.0.9' FROM users WHERE display_name = 'Alice Adams' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	// The agent's control token, sealed as enrolment seals it.
	sealed, err := keys.Seal([]byte("control"), []byte("igloos.agent_control_sealed:"+id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET agent_control_sealed = $2 WHERE id = $1", id, sealed); err != nil {
		t.Fatal(err)
	}
	path := "/api/igloos/" + id + "/disk-usage"
	if rec := call(s, http.MethodGet, path, dave); rec.Code != http.StatusNotFound {
		t.Errorf("someone else = %d", rec.Code)
	}
	if rec := call(s, http.MethodGet, path); rec.Code != http.StatusUnauthorized {
		t.Errorf("signed out = %d", rec.Code)
	}
	stopped := decode[DiskUsage](t, call(s, http.MethodGet, path, alice))
	if stopped.Checked || stopped.MeasuredAt != nil || stopped.Folders == nil {
		t.Errorf("stopped = %+v", stopped)
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET status = 'running' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	got := decode[DiskUsage](t, call(s, http.MethodGet, path, alice))
	if !got.Checked || !got.Complete || got.MeasuredAt == nil || got.Path != "/home/dev/work" || len(got.Folders) != 3 || got.Folders[0].Name != "notes" || got.RestBytes == 0 {
		t.Errorf("running = %+v", got)
	}
}
