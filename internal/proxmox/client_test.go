package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// newTestClient points a client at handler, with no waits between retries.
func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL, TokenID: "iglu@pve!api", Secret: "s3cret", VerifyTLS: false}) //nolint:gosec // a test token
	if err != nil {
		t.Fatal(err)
	}
	c.backoff = 0
	c.poll = time.Millisecond
	return c
}

func TestEveryCallCarriesTheAPIToken(t *testing.T) {
	var got string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		if r.URL.Path != "/api2/json/cluster/resources" || r.URL.Query().Get("type") != "vm" {
			t.Errorf("asked for %s", r.URL)
		}
		_, _ = io.WriteString(w, `{"data":[{"id":"lxc/20001","type":"lxc","node":"pve1","vmid":20001,"name":"iglu-demo","status":"running","tags":"iglu;owner-1234abcd","pool":"iglu"}]}`)
	})
	got2, err := c.Resources(context.Background(), "vm")
	if err != nil {
		t.Fatal(err)
	}
	if got != "PVEAPIToken=iglu@pve!api=s3cret" {
		t.Errorf("Authorization = %q", got)
	}
	want := Resource{ID: "lxc/20001", Type: "lxc", Node: "pve1", VMID: 20001, Name: "iglu-demo", Status: "running", Tags: "iglu;owner-1234abcd", Pool: "iglu"}
	if len(got2) != 1 || got2[0] != want {
		t.Errorf("resources = %+v", got2)
	}
}

func TestTheTLSCertificateIsCheckedByDefault(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[]}`)
	}))
	defer srv.Close()
	c, err := New(Config{URL: srv.URL, TokenID: "iglu@pve!api", Secret: "x", VerifyTLS: true}) //nolint:gosec // a test token
	if err != nil {
		t.Fatal(err)
	}
	c.backoff = 0
	_, err = c.Resources(context.Background(), "vm")
	var pe *Error
	if !errors.As(err, &pe) || pe.Kind != Unavailable {
		t.Fatalf("an unknown certificate gave %v, want Unavailable", err)
	}
}

func TestAServerErrorIsRetriedThreeTimesForReads(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			http.Error(w, "busy", http.StatusInternalServerError)
			return
		}
		_, _ = io.WriteString(w, `{"data":[]}`)
	})
	if _, err := c.Resources(context.Background(), "vm"); err != nil {
		t.Fatalf("third try should succeed: %v", err)
	}
	if calls.Load() != 3 {
		t.Errorf("calls = %d", calls.Load())
	}
}

func TestAServerErrorOnAWriteIsNotRepeated(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"data":null,"message":"CT 20001 already exists on node 'pve1'\n"}`)
	})
	_, err := c.Clone(context.Background(), CloneRequest{Node: "pve1", Template: 9000, NewID: 20001, Hostname: "iglu-a", Pool: "iglu"})
	var pe *Error
	if !errors.As(err, &pe) || pe.Kind != Failed || pe.Status != 500 {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != 1 {
		t.Errorf("a clone was sent %d times", calls.Load())
	}
	if !strings.Contains(pe.Error(), "already exists") {
		t.Errorf("message lost: %q", pe.Error())
	}
}

func TestErrorsAreTyped(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		kind   Kind
	}{
		{401, `{"data":null}`, Denied},
		{403, `{"data":null}`, Denied},
		{404, `{"data":null}`, NotFound},
		{400, `{"data":null,"errors":{"memory":"value must be at least 16"}}`, Invalid},
	} {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		})
		err := c.Configure(context.Background(), "pve1", 20001, url.Values{"memory": {"1"}})
		var pe *Error
		if !errors.As(err, &pe) || pe.Kind != tc.kind {
			t.Errorf("%d gave %v, want kind %v", tc.status, err, tc.kind)
		}
		if tc.kind == Invalid && pe.Fields["memory"] == "" {
			t.Errorf("field errors lost: %+v", pe)
		}
	}
}

func TestWritesAreFormEncoded(t *testing.T) {
	var form url.Values
	var path, method string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		_ = r.ParseForm()
		form = r.PostForm
		_, _ = io.WriteString(w, `{"data":"UPID:pve1:0000ABCD:00000001:65000000:vzclone:9000:iglu@pve!api:"}`)
	})
	task, err := c.Clone(context.Background(), CloneRequest{Node: "pve1", Template: 9000, NewID: 20001, Hostname: "iglu-a", Pool: "iglu", Storage: "tank", Description: "Iglu igloo x"})
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPost || path != "/api2/json/nodes/pve1/lxc/9000/clone" {
		t.Errorf("%s %s", method, path)
	}
	for k, v := range map[string]string{"newid": "20001", "full": "1", "hostname": "iglu-a", "pool": "iglu", "storage": "tank", "description": "Iglu igloo x"} {
		if form.Get(k) != v {
			t.Errorf("%s = %q, want %q", k, form.Get(k), v)
		}
	}
	if task != "UPID:pve1:0000ABCD:00000001:65000000:vzclone:9000:iglu@pve!api:" {
		t.Errorf("task = %q", task)
	}
	if form.Has("snapname") {
		t.Errorf("a template is cloned from snapshot %q", form.Get("snapname"))
	}
	if _, err := c.Clone(context.Background(), CloneRequest{Node: "pve1", Template: 20001, NewID: 20002, Hostname: "iglu-b", Snapshot: "save-1"}); err != nil || form.Get("snapname") != "save-1" {
		t.Errorf("snapname = %q %v", form.Get("snapname"), err)
	}
}

func TestMigrateMovesAContainer(t *testing.T) {
	var form url.Values
	var path string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = r.ParseForm()
		form = r.PostForm
		_, _ = io.WriteString(w, `{"data":"UPID:pve1:0000ABCD:00000001:65000000:vzmigrate:20001:iglu@pve!api:"}`)
	})
	if _, err := c.Migrate(context.Background(), MigrateRequest{Node: "pve1", VMID: 20001, Target: "pve2"}); err != nil {
		t.Fatal(err)
	}
	if path != "/api2/json/nodes/pve1/lxc/20001/migrate" || form.Get("target") != "pve2" || form.Has("restart") {
		t.Errorf("%s %v", path, form)
	}
}

func TestFlagsReadZeroOneAndBooleans(t *testing.T) {
	var got []Resource
	if err := json.Unmarshal([]byte(`[{"shared":1,"template":0},{"shared":true},{"shared":false,"template":1}]`), &got); err != nil {
		t.Fatal(err)
	}
	if !got[0].Shared || got[0].Template || !got[1].Shared || got[2].Shared || !got[2].Template {
		t.Errorf("%+v", got)
	}
}

func TestStopOverrulesAShutdown(t *testing.T) {
	var form url.Values
	var path string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.Method + " " + r.URL.Path
		_ = r.ParseForm()
		form = r.PostForm
		_, _ = io.WriteString(w, `{"data":"UPID:pve1:0000ABCD:00000001:65000000:vzstop:20001:iglu@pve!api:"}`)
	})
	if _, err := c.Stop(context.Background(), "pve1", 20001); err != nil {
		t.Fatal(err)
	}
	if path != "POST /api2/json/nodes/pve1/lxc/20001/status/stop" || form.Get("overrule-shutdown") != "1" {
		t.Errorf("%s %v", path, form)
	}
}

func TestWaitFollowsATaskToItsEnd(t *testing.T) {
	var polls atomic.Int32
	upid := "UPID:pve1:0000ABCD:00000001:65000000:vzstart:20001:iglu@pve!api:"
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api2/json/nodes/pve1/tasks/"+url.PathEscape(upid)+"/status" {
			t.Errorf("polled %s", r.URL.EscapedPath())
		}
		if polls.Add(1) < 3 {
			_, _ = io.WriteString(w, `{"data":{"status":"running"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"OK"}}`)
	})
	if err := c.Wait(context.Background(), upid); err != nil {
		t.Fatal(err)
	}
	if polls.Load() != 3 {
		t.Errorf("polls = %d", polls.Load())
	}
}

// A web service that restarts, or a node that does, does not end the tasks:
// Wait looks past it, but not for ever.
func TestWaitLooksPastAShortOutage(t *testing.T) {
	var polls atomic.Int32
	var backAt atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if polls.Add(1) < backAt.Load() {
			http.Error(w, "restarting", http.StatusBadGateway)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/status/current") {
			_, _ = io.WriteString(w, `{"data":{"status":"running"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"OK"}}`)
	})
	backAt.Store(20)
	if err := c.Wait(context.Background(), "UPID:pve1:1:1:1:vzdump:20001:iglu@pve!api:"); err != nil {
		t.Errorf("a short outage: %v", err)
	}
	// The same while the HA manager works.
	polls.Store(0)
	if err := c.settle(context.Background(), "UPID:pve1:1:1:1:hastart:20001:iglu@pve!api:"); err != nil {
		t.Errorf("a short outage while the HA manager works: %v", err)
	}
	c.outage = 20 * time.Millisecond
	backAt.Store(1 << 30)
	var pe *Error
	if err := c.Wait(context.Background(), "UPID:pve1:1:1:1:vzdump:20001:iglu@pve!api:"); !errors.As(err, &pe) || pe.Kind != Unavailable || !strings.Contains(pe.Message, "Bad Gateway") {
		t.Errorf("an outage that lasts: %v, want what Proxmox answered", err)
	}
}

// Proxmox starts a container without nesting, and warns that systemd may need it.
func TestATaskWithWarningsIsDone(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"WARNINGS: 1"}}`)
	})
	if err := c.Wait(context.Background(), "UPID:pve1:1:1:1:vzstart:20001:iglu@pve!api:"); err != nil {
		t.Error(err)
	}
	for _, kind := range []string{"vzdestroy", "qmdestroy"} { // a disk may still be there
		if err := c.Wait(context.Background(), "UPID:pve1:1:1:1:"+kind+":20001:iglu@pve!api:"); err == nil {
			t.Errorf("%s with warnings is done", kind)
		}
	}
}

// An igloo that is deleted right after its stop is still listed as running.
func TestAContainerThatIsOffNeedsNoStop(t *testing.T) {
	says := `{"data":null,"message":"CT 20001 not running\n"}`
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, says)
	})
	stop := func() (string, error) { return c.Stop(context.Background(), "pve1", 20001) }
	shutdown := func() (string, error) { return c.Shutdown(context.Background(), "pve1", 20001, time.Minute) }
	for _, off := range []func() (string, error){stop, shutdown} {
		if upid, err := off(); upid != "" || err != nil {
			t.Errorf("a stop of a container that is off = %q, %v", upid, err)
		}
	}
	says = `{"data":null,"message":"CT is locked (backup)\n"}`
	if _, err := shutdown(); err == nil {
		t.Error("a refused shutdown counts as done")
	}
}

func TestAFailedTaskIsAnError(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":{"status":"stopped","exitstatus":"command 'lxc-start' failed: exit code 1"}}`)
	})
	err := c.Wait(context.Background(), "UPID:pve1:1:1:1:vzstart:20001:iglu@pve!api:")
	var pe *Error
	if !errors.As(err, &pe) || pe.Kind != TaskFailed || !strings.Contains(err.Error(), "lxc-start") {
		t.Fatalf("err = %v", err)
	}
}

func TestStorageMustHoldSavePoints(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[
			{"id":"storage/pve1/tank","type":"storage","node":"pve1","storage":"tank","plugintype":"zfspool"},
			{"id":"storage/pve1/local","type":"storage","node":"pve1","storage":"local","plugintype":"dir"}]}`)
	})
	if err := CheckStorage(context.Background(), c, "tank"); err != nil {
		t.Errorf("zfspool refused: %v", err)
	}
	err := CheckStorage(context.Background(), c, "local")
	if err == nil || !strings.Contains(err.Error(), "dir") || !strings.Contains(err.Error(), "ZFS") {
		t.Errorf("directory storage gave %v", err)
	}
	if err := CheckStorage(context.Background(), c, "missing"); err == nil {
		t.Error("an unknown storage was accepted")
	}
}

func TestNodeOfUPID(t *testing.T) {
	if n, err := nodeOf("UPID:pve-2:0000ABCD:1:2:vzstart:1:root@pam:"); err != nil || n != "pve-2" {
		t.Errorf("node = %q, %v", n, err)
	}
	if _, err := nodeOf("nonsense"); err == nil {
		t.Error("a malformed task id was accepted")
	}
}

func TestParseVMIDRange(t *testing.T) {
	if a, b, err := ParseVMIDRange("20000-29999"); err != nil || a != 20000 || b != 29999 {
		t.Errorf("got %d %d %v", a, b, err)
	}
	for _, bad := range []string{"", "20000", "29999-20000", "50-60", "a-b", "100-1000000000"} {
		if _, _, err := ParseVMIDRange(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestFirewallRulesRoundTrip(t *testing.T) {
	var posted url.Values
	var deleted string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"data":[{"pos":0,"type":"out","action":"ACCEPT","proto":"tcp","dest":"10.77.0.2","dport":"3128","comment":"iglu:x:proxy","enable":1}]}`)
		case http.MethodPost:
			_ = r.ParseForm()
			posted = r.PostForm
			_, _ = io.WriteString(w, `{"data":null}`)
		case http.MethodDelete:
			deleted = r.URL.Path
			_, _ = io.WriteString(w, `{"data":null}`)
		}
	})
	ctx := context.Background()
	rules, err := c.FirewallRules(ctx, "pve1", 20001)
	if err != nil || len(rules) != 1 || rules[0] != (Rule{Type: "out", Action: "ACCEPT", Proto: "tcp", Dest: "10.77.0.2", Dport: "3128", Comment: "iglu:x:proxy", Enable: 1}) {
		t.Fatalf("rules = %+v, %v", rules, err)
	}
	if err := c.AddFirewallRule(ctx, "pve1", 20001, Rule{Type: "in", Action: "ACCEPT", Proto: "tcp", Source: "10.77.0.2", Dport: "8080:8089", Comment: "iglu:x:apps", Enable: 1}); err != nil {
		t.Fatal(err)
	}
	if posted.Get("dport") != "8080:8089" || posted.Get("source") != "10.77.0.2" || posted.Get("enable") != "1" || posted.Has("pos") || posted.Has("dest") {
		t.Errorf("posted %v", posted)
	}
	if err := c.DeleteFirewallRule(ctx, "pve1", 20001, 3); err != nil || deleted != "/api2/json/nodes/pve1/lxc/20001/firewall/rules/3" {
		t.Errorf("deleted %q, %v", deleted, err)
	}
}

func TestIPSetEntriesRoundTrip(t *testing.T) {
	var posted url.Values
	var paths []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.EscapedPath())
		switch r.Method {
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"data":[{"cidr":"10.20.1.5","comment":"iglu:data","nomatch":0}]}`)
		case http.MethodPost:
			_ = r.ParseForm()
			posted = r.PostForm
			_, _ = io.WriteString(w, `{"data":null}`)
		default:
			_, _ = io.WriteString(w, `{"data":null}`)
		}
	})
	ctx := context.Background()
	got, err := c.IPSet(ctx, "iglu_services")
	if err != nil || len(got) != 1 || got[0] != (IPSetEntry{CIDR: "10.20.1.5", Comment: "iglu:data"}) {
		t.Fatalf("entries = %+v, %v", got, err)
	}
	if err := c.AddToIPSet(ctx, "iglu_services", IPSetEntry{CIDR: "10.20.1.6", Comment: "iglu:data"}); err != nil || posted.Get("cidr") != "10.20.1.6" || posted.Get("comment") != "iglu:data" {
		t.Errorf("posted %v, %v", posted, err)
	}
	if err := c.DeleteFromIPSet(ctx, "iglu_services", "10.20.1.5"); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateIPSet(ctx, "iglu_infra"); err != nil || posted.Get("name") != "iglu_infra" {
		t.Errorf("create posted %v, %v", posted, err)
	}
	want := []string{"GET /api2/json/cluster/firewall/ipset/iglu_services", "POST /api2/json/cluster/firewall/ipset/iglu_services",
		"DELETE /api2/json/cluster/firewall/ipset/iglu_services/10.20.1.5", "POST /api2/json/cluster/firewall/ipset"}
	if !slices.Equal(paths, want) {
		t.Errorf("paths %q", paths)
	}
}

func TestConfigReadsEveryValueAsText(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json/nodes/pve1/lxc/20001/config" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"data":{"unprivileged":1,"hostname":"iglu-demo","memory":4096}}`)
	})
	cfg, err := c.Config(context.Background(), "pve1", 20001)
	if err != nil || cfg["unprivileged"] != "1" || cfg["hostname"] != "iglu-demo" || cfg["memory"] != "4096" {
		t.Fatalf("config = %v, %v", cfg, err)
	}
}

func TestASnapshotHasItsOwnConfig(t *testing.T) {
	var query string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Path + "?" + r.URL.RawQuery
		_, _ = io.WriteString(w, `{"data":{"cores":2,"mp0":"/srv/iglu/drives/x,mp=/mnt/drives/x"}}`)
	})
	got, err := c.SnapshotConfig(context.Background(), "pve1", 101, "save-1")
	if err != nil || got["cores"] != "2" || got["mp0"] != "/srv/iglu/drives/x,mp=/mnt/drives/x" || query != "/api2/json/nodes/pve1/lxc/101/config?snapshot=save-1" {
		t.Errorf("%v %v from %s", got, err, query)
	}
}

func TestProxmoxSaysWhetherAVMsSnapshotCanBeCopied(t *testing.T) {
	var calls []string
	has := "1"
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+strings.TrimPrefix(r.URL.String(), "/api2/json")+" "+r.FormValue("snapname"))
		if strings.HasSuffix(r.URL.Path, "/feature") {
			_, _ = io.WriteString(w, `{"data":{"hasFeature":`+has+`,"nodes":["pve1"]}}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":"UPID:x"}`)
	})
	c.setVM(30001, true)
	ctx := context.Background()
	for _, want := range []bool{true, false} {
		if got, err := c.CopiesSnapshot(ctx, "pve1", 30001, "save-1"); err != nil || got != want {
			t.Errorf("%v %v, want %v", got, err, want)
		}
		has = "0"
	}
	if _, err := c.Clone(ctx, CloneRequest{Node: "pve1", Template: 30001, VM: true, Snapshot: "save-1", NewID: 30002, Hostname: "iglu-b"}); err != nil {
		t.Fatal(err)
	}
	asks := "GET /nodes/pve1/qemu/30001/feature?feature=copy&snapname=save-1 save-1"
	if want := []string{asks, asks, "POST /nodes/pve1/qemu/30001/clone save-1"}; !slices.Equal(calls, want) {
		t.Errorf("calls %q", calls)
	}
}

func TestSnapshotsFollowTheChainToCurrent(t *testing.T) {
	var deleted string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted = r.URL.Path
			_, _ = io.WriteString(w, `{"data":"UPID:pve1:1:1:1:vzdelsnapshot:20001:x:"}`)
			return
		}
		// Proxmox lists them in no useful order; two share a second.
		_, _ = io.WriteString(w, `{"data":[
			{"name":"current","description":"You are here!","parent":"save-2"},
			{"name":"save-2","description":"second","parent":"save-1","snaptime":1766000100},
			{"name":"base","description":"","snaptime":1766000000},
			{"name":"save-1","description":"first","parent":"base","snaptime":1766000100}]}`)
	})
	got, err := c.Snapshots(context.Background(), "pve1", 20001)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range got {
		names = append(names, s.Name)
	}
	if strings.Join(names, ",") != "base,save-1,save-2" || got[1].Description != "first" || got[1].Time.Unix() != 1766000100 {
		t.Errorf("snapshots %+v", got)
	}
	if _, err := c.DeleteSnapshot(context.Background(), "pve1", 20001, "save-1"); err != nil || deleted != "/api2/json/nodes/pve1/lxc/20001/snapshot/save-1" {
		t.Errorf("deleted %q, %v", deleted, err)
	}
}

func TestRRDDataKeepsGapsAsNil(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json/nodes/pve1/lxc/20001/rrddata" || r.URL.Query().Get("timeframe") != "day" || r.URL.Query().Get("cf") != "AVERAGE" {
			t.Errorf("asked for %s", r.URL)
		}
		// As Proxmox answers: a sample it did not record has only its time.
		_, _ = io.WriteString(w, `{"data":[{"time":1766000000},
			{"time":1766001800,"cpu":0.25,"maxcpu":2,"mem":1073741824,"maxmem":4294967296,"disk":5e9,"maxdisk":2e10,"netin":1200.5,"netout":300,"diskread":0,"diskwrite":4096}]}`)
	})
	got, err := c.RRDData(context.Background(), "pve1", 20001, "day")
	if err != nil || len(got) != 2 {
		t.Fatalf("rrddata = %v, %v", got, err)
	}
	if got[0].Time != 1766000000 || got[0].CPU != nil || got[0].Mem != nil {
		t.Errorf("the gap came back as %+v", got[0])
	}
	if p := got[1]; *p.CPU != 0.25 || *p.MaxMem != 4294967296 || *p.NetIn != 1200.5 || *p.DiskRead != 0 {
		t.Errorf("the sample came back as %+v", p)
	}
}

// The usage fields of /cluster/resources (pve-manager PVE/API2/Cluster.pm).
func TestResourcesCarryUsage(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"lxc/20001","type":"lxc","node":"pve1","vmid":20001,"status":"running",`+
			`"cpu":0.0423,"maxcpu":2,"mem":536870912,"maxmem":4294967296,"disk":1073741824,"maxdisk":21474836480,`+
			`"netin":1500,"netout":900,"diskread":4096,"diskwrite":8192,"uptime":3600}]}`)
	})
	got, err := c.Resources(context.Background(), "vm")
	if err != nil {
		t.Fatal(err)
	}
	want := Resource{ID: "lxc/20001", Type: "lxc", Node: "pve1", VMID: 20001, Status: "running",
		CPU: 0.0423, MaxCPU: 2, Mem: 536870912, MaxMem: 4294967296, Disk: 1073741824, MaxDisk: 21474836480,
		NetIn: 1500, NetOut: 900, DiskRead: 4096, DiskWrite: 8192, Uptime: 3600}
	if len(got) != 1 || got[0] != want {
		t.Errorf("resources = %+v", got)
	}
}

func TestMakeTemplateTakesATaskOrNone(t *testing.T) {
	const upid = "UPID:pve1:0000ABCD:00000001:65000000:vztemplate:20000:iglu@pve!api:"
	for answer, want := range map[string]string{`"` + upid + `"`: upid, "null": ""} {
		var method, path string
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			method, path = r.Method, r.URL.Path
			_, _ = io.WriteString(w, `{"data":`+answer+`}`)
		})
		if got, err := c.MakeTemplate(context.Background(), "pve1", 20000); err != nil || got != want {
			t.Errorf("answer %s gave %q, %v", answer, got, err)
		}
		if method != http.MethodPost || path != "/api2/json/nodes/pve1/lxc/20000/template" {
			t.Errorf("%s %s", method, path)
		}
	}
}

func TestMakeTemplateOfAVirtualMachine(t *testing.T) {
	var path string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = io.WriteString(w, `{"data":null}`)
	})
	c.setVM(30001, true)
	if _, err := c.MakeTemplate(context.Background(), "pve1", 30001); err != nil || path != "/api2/json/nodes/pve1/qemu/30001/template" {
		t.Errorf("%s, %v", path, err)
	}
}

func TestDeleteBackupNamesTheVolumeAndTakesATaskOrNone(t *testing.T) {
	const upid = "UPID:pve1:0000ABCD:00000001:65000000:imgdel:20000@pbs:iglu@pve!api:"
	for answer, want := range map[string]string{`"` + upid + `"`: upid, "null": ""} {
		var method, path, query string
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			method, path, query = r.Method, r.URL.EscapedPath(), r.URL.RawQuery
			_, _ = io.WriteString(w, `{"data":`+answer+`}`)
		})
		got, err := c.DeleteBackup(context.Background(), "pve1", "pbs", "pbs:backup/ct/20000/2026-12-17T02:14:00Z")
		if err != nil || got != want {
			t.Errorf("answer %s gave %q, %v", answer, got, err)
		}
		if method != http.MethodDelete || path != "/api2/json/nodes/pve1/storage/pbs/content/pbs:backup%2Fct%2F20000%2F2026-12-17T02:14:00Z" || query != "" {
			t.Errorf("%s %s ?%s", method, path, query)
		}
	}
}

func TestBackupsCarryWhatAVerifyJobFound(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"volid":"pbs:backup/ct/1/a","vmid":1,"ctime":2,"verification":{"state":"failed","upid":"UPID:elsa:00004F37:0039E469:00000000:5CA78B83:verificationjob:v-1:root@pam:"}},{"volid":"pbs:backup/ct/1/b","vmid":1,"ctime":1,"verification":{"state":"ok","upid":"UPID:x"}}]}`)
	})
	got, err := c.Backups(context.Background(), "pve1", "pbs", 1)
	if err != nil || len(got) != 2 || got[0].Verification != "failed" || got[0].VerifiedAt.Unix() != 0x5CA78B83 || got[1].Verification != "ok" || !got[1].VerifiedAt.IsZero() {
		t.Errorf("backups = %+v, %v", got, err)
	}
}

func TestBackupRunsVzdumpWithoutPruning(t *testing.T) {
	var form url.Values
	var path string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.Method + " " + r.URL.Path
		_ = r.ParseForm()
		form = r.PostForm
		_, _ = io.WriteString(w, `{"data":"UPID:pve1:0000ABCD:00000001:65000000:vzdump:20001:iglu@pve!api:"}`)
	})
	upid, err := c.Backup(context.Background(), BackupRequest{Node: "pve1", VMID: 20001, Storage: "pbs", Mode: "stop", Exclude: []string{"/a", "/b"}, Notes: "one line"})
	if err != nil || !strings.Contains(upid, ":vzdump:") {
		t.Fatalf("%q, %v", upid, err)
	}
	want := url.Values{"vmid": {"20001"}, "storage": {"pbs"}, "mode": {"stop"}, "compress": {"zstd"}, "remove": {"0"}, "exclude-path": {"/a", "/b"}, "notes-template": {"one line"}}
	if path != "POST /api2/json/nodes/pve1/vzdump" || form.Encode() != want.Encode() {
		t.Errorf("%s %v", path, form)
	}
}

// proxmoxAnswers is a Proxmox with one VM, 30001, that records the calls it
// gets and refuses the VM's configuration under lxc, as Proxmox does.
func proxmoxAnswers(t *testing.T, calls *[]string, answers map[string]string) *Client {
	t.Helper()
	return newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		path := strings.TrimPrefix(r.URL.Path, "/api2/json")
		*calls = append(*calls, strings.TrimSpace(r.Method+" "+path+" "+r.Form.Encode()))
		if answer, ok := answers[r.Method+" "+path]; ok {
			_, _ = io.WriteString(w, answer)
			return
		}
		switch {
		case path == "/cluster/resources":
			_, _ = io.WriteString(w, `{"data":[{"id":"qemu/30001","type":"qemu","node":"pve1","vmid":30001},{"id":"lxc/20001","type":"lxc","node":"pve1","vmid":20001}]}`)
		case strings.Contains(path, "/lxc/30001/"):
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"data":null,"message":"Configuration file 'nodes/pve1/lxc/30001.conf' does not exist\n"}`)
		default:
			_, _ = io.WriteString(w, `{"data":"UPID:pve1:00000001:00000000:00000000:qmstart:30001:iglu@pve!iglu:"}`)
		}
	})
}

func TestAVMIsFoundOnceAndThenCalledAsOne(t *testing.T) {
	var calls []string
	c := proxmoxAnswers(t, &calls, nil)
	ctx := context.Background()
	if _, err := c.Start(ctx, "pve1", 30001); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SnapshotRAM(ctx, "pve1", 30001, "save-1", "note"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Migrate(ctx, MigrateRequest{Node: "pve1", VMID: 30001, Target: "pve2", Online: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.AddHAResource(ctx, 30001, "started"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(ctx, "pve1", 20001); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /nodes/pve1/lxc/30001/status/start",
		"GET /cluster/resources type=vm",
		"POST /nodes/pve1/qemu/30001/status/start",
		"POST /nodes/pve1/qemu/30001/snapshot description=note&snapname=save-1&vmstate=1",
		"POST /nodes/pve1/qemu/30001/migrate online=1&target=pve2&with-local-disks=1",
		"POST /cluster/ha/resources comment=iglu&max_relocate=1&max_restart=1&sid=vm%3A30001&state=started",
		"POST /nodes/pve1/lxc/20001/status/start",
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestAGuestThatIsGoneIsNotTriedAsTheOtherKind(t *testing.T) {
	calls := 0
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/cluster/resources") {
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		calls++
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"message":"Configuration file 'nodes/pve1/lxc/20009.conf' does not exist"}`)
	})
	if _, err := c.Start(context.Background(), "pve1", 20009); !missing(err) || calls != 1 {
		t.Fatalf("err %v after %d calls", err, calls)
	}
}

func TestAVMIsClonedByNameAndRestoredFromItsArchive(t *testing.T) {
	var calls []string
	c := proxmoxAnswers(t, &calls, nil)
	ctx := context.Background()
	if _, err := c.Clone(ctx, CloneRequest{Node: "pve1", Template: 9100, VM: true, NewID: 30001, Hostname: "iglu-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(ctx, "pve1", 30001); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Restore(ctx, RestoreRequest{Node: "pve1", VMID: 30001, Volid: "pbs:backup/vm/30001/2026-12-17T02:14:00Z", Force: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Restore(ctx, RestoreRequest{Node: "pve1", VMID: 20001, Volid: "nfs:backup/vzdump-lxc-20001-2026_12_17-02_14_00.tar.zst"}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /nodes/pve1/qemu/9100/clone full=1&name=iglu-a&newid=30001",
		"POST /nodes/pve1/qemu/30001/status/start",
		"POST /nodes/pve1/qemu archive=pbs%3Abackup%2Fvm%2F30001%2F2026-12-17T02%3A14%3A00Z&force=1&vmid=30001",
		"POST /nodes/pve1/lxc ostemplate=nfs%3Abackup%2Fvzdump-lxc-20001-2026_12_17-02_14_00.tar.zst&restore=1&vmid=20001",
	}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestAVMMayUseItsOwnAddressAlone(t *testing.T) {
	const sets = "/nodes/pve1/qemu/30001/firewall/ipset"
	var calls []string
	c := proxmoxAnswers(t, &calls, map[string]string{
		"GET " + sets:                    `{"data":[{"name":"ipfilter-net0"}]}`,
		"GET " + sets + "/ipfilter-net0": `{"data":[{"cidr":"10.90.0.7"}]}`,
	})
	c.setVM(30001, true)
	ctx := context.Background()
	if err := c.AllowAddress(ctx, "pve1", 30001, "10.90.0.7"); err != nil || len(calls) != 2 {
		t.Fatalf("already allowed: %v, calls %q", err, calls)
	}
	calls = nil
	if err := c.AllowAddress(ctx, "pve1", 30001, "10.90.0.8"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"DELETE " + sets + "/ipfilter-net0/10.90.0.7", "POST " + sets + "/ipfilter-net0 cidr=10.90.0.8"}; !slices.Equal(calls[2:], want) {
		t.Fatalf("calls %q, want %q", calls[2:], want)
	}

	calls = nil
	c = proxmoxAnswers(t, &calls, map[string]string{"GET " + sets: `{"data":[]}`})
	c.setVM(30001, true)
	if err := c.AllowAddress(ctx, "pve1", 30001, "10.90.0.8"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST " + sets + " name=ipfilter-net0", "POST " + sets + "/ipfilter-net0 cidr=10.90.0.8"}; !slices.Equal(calls[1:], want) {
		t.Fatalf("calls %q, want %q", calls[1:], want)
	}
}

func TestAVMsAgentReportsItsAddresses(t *testing.T) {
	var calls []string
	c := proxmoxAnswers(t, &calls, map[string]string{"GET /nodes/pve1/qemu/30001/agent/network-get-interfaces": `{"data":{"result":[` +
		`{"name":"lo","ip-addresses":[{"ip-address":"127.0.0.1","ip-address-type":"ipv4","prefix":8}]},` +
		`{"name":"eth0","hardware-address":"bc:24:11:00:00:07","ip-addresses":[{"ip-address":"10.90.0.7","ip-address-type":"ipv4","prefix":24}]}]}}`})
	c.setVM(30001, true)
	if got, err := c.Addresses(context.Background(), "pve1", 30001); err != nil || !slices.Equal(got, []string{"127.0.0.1", "10.90.0.7"}) {
		t.Fatalf("addresses %q, %v", got, err)
	}
}
