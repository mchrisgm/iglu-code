package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// oneSample is the mock agent with a stats stream that ends after one sample.
type oneSample struct{ agentapi.Fake }

func (oneSample) StatsStream(_ context.Context, fn func(agentapi.StatsSample) error) error {
	return fn(agentapi.StatsSample{CPU: 0.25, Cores: 2, Memory: 1 << 30})
}

// endless is the mock agent with streams that end only with their reader.
type endless struct {
	agentapi.Fake
	open chan struct{}
}

func (e endless) StatsStream(ctx context.Context, fn func(agentapi.StatsSample) error) error {
	return e.until(ctx, fn(agentapi.StatsSample{Cores: 2}))
}

func (e endless) LogStream(ctx context.Context, unit string, _ time.Time, _ bool, fn func(agentapi.LogLine) error) error {
	return e.until(ctx, fn(agentapi.LogLine{Unit: unit, Msg: "listening"}))
}

func (e endless) until(ctx context.Context, err error) error {
	if err == nil {
		e.open <- struct{}{}
		<-ctx.Done()
	}
	return ctx.Err()
}

// Spec §4.1, §5.2: who loses their session or the right to look at an igloo
// sees no more of it, also in what they had opened.
func TestAStreamFromAnIglooEndsWithTheRightToIt(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	signIn(t, s, "microsoft", "bob")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	agent := endless{open: make(chan struct{}, 1)}
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return agent }
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, ip)
		SELECT id, 'bobs', 'running', '10.77.0.9' FROM users WHERE display_name = 'Bob Brown' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	sealed, err := keys.Seal([]byte("control"), []byte("igloos.agent_control_sealed:"+id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET agent_control_sealed = $2 WHERE id = $1", id, sealed); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, person, method, path, body, lose string }{
		{"signed out, statistics", "jane", http.MethodGet, "/stats", "",
			"DELETE FROM sessions WHERE user_id = (SELECT id FROM users WHERE display_name LIKE 'Jane %')"},
		// Last, as nobody has a role after it.
		{"lost the role, logs", "harry", http.MethodPost, "/workspace-logs", `{"unit":"code-server","reason":"Owner reports the editor crashing"}`,
			"DELETE FROM role_assignments"},
	} {
		t.Run(c.name, func(t *testing.T) {
			bell := make(chan struct{}, 1)
			s.accessChanged = func() <-chan struct{} { return bell }
			who := signIn(t, s, "microsoft", c.person)
			done := make(chan int, 1)
			go func() { done <- send(s, c.method, "/api/admin/igloos/"+id+c.path, c.body, who).Code }()
			select {
			case <-agent.open:
			case code := <-done:
				t.Fatalf("the stream did not open: %d", code)
			}
			if _, err := pool.Exec(ctx, c.lose); err != nil {
				t.Fatal(err)
			}
			bell <- struct{}{}
			select {
			case code := <-done:
				if code != http.StatusOK {
					t.Errorf("the stream answered %d", code)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the stream goes on")
			}
		})
	}
}

func TestTheDrawerReadsStatsAndProcessesFromTheAgent(t *testing.T) {
	s, pool := authServer(t)
	ctx := t.Context()
	harry := signIn(t, s, "microsoft", "harry") // security: ops.logs.read_workspace
	jane := signIn(t, s, "microsoft", "jane")   // helpdesk: ops.live.view only
	dave := signIn(t, s, "microsoft", "dave")   // no role
	signIn(t, s, "microsoft", "bob")
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, keys, 20000, 29999)
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return oneSample{} }
	var id string
	if err := pool.QueryRow(ctx, `INSERT INTO igloos (owner_id, name, status, ip)
		SELECT id, 'bobs', 'stopped', '10.77.0.9' FROM users WHERE display_name = 'Bob Brown' RETURNING id::text`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	sealed, err := keys.Seal([]byte("control"), []byte("igloos.agent_control_sealed:"+id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET agent_control_sealed = $2 WHERE id = $1", id, sealed); err != nil {
		t.Fatal(err)
	}
	stats, ps := "/api/admin/igloos/"+id+"/stats", "/api/admin/igloos/"+id+"/processes"
	for _, c := range []struct {
		name, path string
		who        *http.Cookie
		want       int
	}{
		{"stats, no role", stats, dave, http.StatusForbidden},
		{"stats, stopped", stats, jane, http.StatusConflict},
		{"processes, helpdesk", ps, jane, http.StatusForbidden},
		{"processes, stopped", ps, harry, http.StatusConflict},
	} {
		if rec := call(s, http.MethodGet, c.path, c.who); rec.Code != c.want {
			t.Errorf("%s = %d %s, want %d", c.name, rec.Code, rec.Body, c.want)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE igloos SET status = 'running' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}

	rec := call(s, http.MethodGet, stats, jane)
	var sample IglooStatsSample
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("stats = %d %s", rec.Code, rec.Body)
	}
	if err := dec.Decode(&sample); err != nil || sample.Cpu != 0.25 || sample.Memory != 1<<30 {
		t.Fatalf("sample = %+v, %v", sample, err)
	}

	rec = call(s, http.MethodGet, ps, harry)
	var got IglooProcesses
	dec = json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if rec.Code != http.StatusOK {
		t.Fatalf("processes = %d %s", rec.Code, rec.Body)
	}
	if err := dec.Decode(&got); err != nil || len(got.Processes) == 0 || len(got.Ports) == 0 || got.Processes[0].Command == "" {
		t.Fatalf("processes = %+v, %v", got, err)
	}
	// Whoever may open the drawer sees the ports, and nothing else of the processes.
	for who, c := range map[string]struct {
		cookie *http.Cookie
		want   int
	}{"no role": {dave, http.StatusForbidden}, "helpdesk": {jane, http.StatusOK}} {
		rec := call(s, http.MethodGet, "/api/admin/igloos/"+id+"/ports", c.cookie)
		if rec.Code != c.want {
			t.Fatalf("ports, %s = %d %s, want %d", who, rec.Code, rec.Body, c.want)
		}
		if body := rec.Body.String(); rec.Code == http.StatusOK && (!strings.Contains(body, fmt.Sprintf(`"port":%d`, got.Ports[0].Port)) || strings.Contains(body, "pid") || strings.Contains(body, "command")) {
			t.Errorf("ports = %s", body)
		}
	}
}
