package igloos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/release"
)

// fleet are igloos whose agents can be updated. bad says what a new agent does
// in an igloo: "" starts, "dead" nothing, "back" the old one, "busy" and
// "refuse" what the old one answers.
type fleet struct {
	agentapi.Fake
	mu      sync.Mutex
	version map[netip.Addr]string
	bad     map[netip.Addr]string
	updates map[netip.Addr]int
	clients []release.File // that came with the last update
	file    map[netip.Addr]string
}

type fleetAgent struct {
	agentapi.Fake
	f  *fleet
	at netip.Addr
}

func (a fleetAgent) Status(context.Context) (agentapi.Status, error) {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	if a.f.version[a.at] == "" {
		return agentapi.Status{}, errors.New("no answer")
	}
	return agentapi.Status{Version: a.f.version[a.at], Protocol: agentapi.Protocol}, nil
}

func (a fleetAgent) Update(_ context.Context, r agentapi.Update) error {
	a.f.mu.Lock()
	defer a.f.mu.Unlock()
	switch a.f.bad[a.at] {
	case "busy":
		return &agentapi.Refused{Status: http.StatusConflict, Message: "busy"}
	case "refuse":
		return &agentapi.Refused{Status: http.StatusUnprocessableEntity, Message: "the signature is not from the release key"}
	case "dead":
		a.f.version[a.at] = ""
	case "":
		a.f.version[a.at] = r.Version
	}
	a.f.updates[a.at]++
	a.f.file[a.at] = r.Platform
	a.f.clients = r.Clients
	return nil
}

func (f *fixture) fleet(t *testing.T, n int) (*fleet, []pgtype.UUID) {
	t.Helper()
	fl := &fleet{version: map[netip.Addr]string{}, bad: map[netip.Addr]string{}, updates: map[netip.Addr]int{}, file: map[netip.Addr]string{}}
	f.Dial = func(addr netip.AddrPort, _, _ string) Agent { return fleetAgent{f: fl, at: addr.Addr()} }
	f.Updates = Updates{Programs: release.Programs{"agent": {Program: release.Agent, Version: "v1.5.0", Platform: release.Platform},
		"vsix": {Program: "iglu.vsix", Version: "v1.5.0", Platform: release.AnyPlatform}, "old": {Program: "iglu.vsix", Version: "v1.4.0", Platform: release.AnyPlatform}}}
	var ids []pgtype.UUID
	for i := range n {
		id := f.igloo(t, fmt.Sprintf("ig-%d", i), "running", 20500+i, time.Hour)
		at := netip.AddrFrom4([4]byte{10, 77, 1, byte(i)})
		sealed, err := f.keys.Seal([]byte("control"), controlContext(id))
		if err != nil {
			t.Fatal(err)
		}
		f.exec(t, `UPDATE igloos SET ip = $2, agent_control_sealed = $3, agent_version = 'v1.4.0', agent_protocol = 1 WHERE id = $1`, id, at, sealed)
		fl.version[at] = "v1.4.0"
		ids = append(ids, id)
	}
	return fl, ids
}

// on counts the igloos that run a version.
func (fl *fleet) on(version string) (n int) {
	for _, v := range fl.version {
		if v == version {
			n++
		}
	}
	return n
}

func (f *fixture) roll(t *testing.T, passes int) AgentRollout {
	t.Helper()
	for range passes {
		if err := f.TendUpdates(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	st, err := f.AgentStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st.Rollouts[0]
}

func TestAnAgentRolloutReachesAFewThenAQuarterThenEverybody(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20500, 20599)
	fl, ids := f.fleet(t, 30)
	f.exec(t, `UPDATE igloos SET status = 'stopped' WHERE id = $1`, ids[0])
	f.exec(t, `UPDATE igloos SET agent_protocol = 0 WHERE id = $1`, ids[1]) // from before agents could

	var owner pgtype.UUID
	if err := owner.Scan(f.owner); err != nil {
		t.Fatal(err)
	}
	if _, err := f.StartAgentRollout(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if ro := f.roll(t, 3); ro.Stage != 5 || ro.Updated != 2 || ro.Failed+ro.Waiting != 0 || fl.on("v1.5.0") != 2 || ro.StartedBy != "Olga Owner" {
		t.Fatalf("the first stage: %+v, %d updated", ro, fl.on("v1.5.0"))
	}
	if len(fl.clients) != 1 || fl.clients[0].Version != "v1.5.0" {
		t.Errorf("with the agent came %+v, want the extension of its release", fl.clients)
	}
	// The next stage waits upgrades.rollout_stage_hours.
	f.Now = func() time.Time { return time.Now().Add(23 * time.Hour) }
	if ro := f.roll(t, 2); ro.Stage != 5 {
		t.Fatalf("it went on after 23 hours: %+v", ro)
	}
	f.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if ro := f.roll(t, 1); ro.Stage != 25 {
		t.Fatalf("it did not go on after 25 hours: %+v", ro)
	}
	f.Now = time.Now
	if ro := f.roll(t, 3); ro.Updated != 7 || fl.on("v1.5.0") != 7 {
		t.Fatalf("the second stage: %+v", ro)
	}
	f.Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	if ro := f.roll(t, 1); ro.Stage != 100 {
		t.Fatalf("the last stage: %+v", ro)
	}
	f.Now = time.Now
	f.roll(t, 1)
	if n := fl.on("v1.5.0"); n != 17 { // ten at once, so that a bad one is noticed
		t.Errorf("%d igloos after one pass of the last stage, want 17", n)
	}
	if ro := f.roll(t, 4); ro.Updated != 28 || ro.CompletedAt.Valid || ro.PausedReason != "" {
		t.Errorf("all that run: %+v", ro)
	}
	// One that was stopped gets it once it runs.
	f.exec(t, `UPDATE igloos SET status = 'running' WHERE id = $1`, ids[0])
	if ro := f.roll(t, 2); ro.Updated != 29 {
		t.Errorf("the igloo that was stopped: %+v", ro)
	}
	for at, n := range fl.updates {
		if n != 1 {
			t.Errorf("%s was updated %d times", at, n)
		}
	}
	// One that went back to a save point from before has the old agent again.
	at := netip.AddrFrom4([4]byte{10, 77, 1, 0})
	fl.version[at] = "v1.4.0"
	f.exec(t, `UPDATE igloos SET agent_version = 'v1.4.0' WHERE id = $1`, ids[0])
	if ro := f.roll(t, 2); ro.Updated != 29 || ro.Waiting != 0 || fl.updates[at] != 2 || fl.version[at] != "v1.5.0" {
		t.Errorf("the igloo that went back: %+v, updated %d times", ro, fl.updates[at])
	}
	st, _ := f.AgentStatus(ctx)
	if len(st.Agents) != 2 || st.Agents[1].AgentVersion != "v1.5.0" || st.Agents[1].Igloos != 29 || st.Agents[1].AgentProtocol != agentapi.Protocol {
		t.Errorf("versions %+v", st.Agents)
	}
	if f.audits(t, "igloo.agent.update", "success") != 30 || f.audits(t, "agent.rollout.advance", "success") != 2 {
		t.Error("the audit log does not have every step")
	}
	// The same agent again, or an older one, has nothing to roll out.
	if _, err := f.StartAgentRollout(ctx, pgtype.UUID{}); !errors.Is(err, ErrRolloutStarted) {
		t.Errorf("started twice: %v", err)
	}
}

func TestAWindowsIglooGetsTheAgentForWindows(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20500, 20599)
	fl, ids := f.fleet(t, 2)
	f.exec(t, `UPDATE igloos SET workspace_kind = 'vm_windows' WHERE id = $1`, ids[0])
	windows, other := netip.MustParseAddr("10.77.1.0"), netip.MustParseAddr("10.77.1.1")
	var owner pgtype.UUID
	if err := owner.Scan(f.owner); err != nil {
		t.Fatal(err)
	}
	if _, err := f.StartAgentRollout(ctx, owner); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE agent_rollouts SET stage = 100`)
	f.roll(t, 2)
	if fl.file[other] != release.Platform || fl.updates[windows] != 0 {
		t.Fatalf("without an agent for Windows they got %v", fl.file)
	}
	f.Updates.Programs["agent.exe"] = release.File{Program: release.Agent, Version: "v1.5.0", Platform: release.WindowsPlatform}
	f.roll(t, 2)
	if fl.file[windows] != release.WindowsPlatform || len(fl.clients) != 0 || fl.updates[other] != 1 {
		t.Fatalf("they got %v, with %v", fl.file, fl.clients)
	}
}

func TestAnAgentRolloutPausesWhenNewAgentsDoNotWork(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ bad, want string }{
		{"dead", "No agent answers since the update: no answer"},
		{"back", "The new agent did not start, and the one before is back."},
		{"refuse", "the signature is not from the release key"},
	} {
		t.Run(c.bad, func(t *testing.T) {
			f := newFixture(t, 20500, 20599)
			fl, _ := f.fleet(t, 40)
			for at := range fl.version {
				fl.bad[at] = c.bad
			}
			if _, err := f.StartAgentRollout(ctx, pgtype.UUID{}); err != nil {
				t.Fatal(err)
			}
			if ro := f.roll(t, 2); c.bad != "refuse" && (ro.Waiting != 2 || ro.PausedReason != "") {
				t.Fatalf("a new agent has a few minutes to start: %+v", ro)
			}
			f.Now = func() time.Time { return time.Now().Add(updateWait + time.Second) }
			ro := f.roll(t, 2)
			if ro.PausedReason != "2 of the 2 igloos it reached have no working new agent." || !ro.PausedAt.Valid || ro.Failed != 2 {
				t.Fatalf("not paused: %+v", ro)
			}
			st, _ := f.AgentStatus(ctx)
			if len(st.Failures) != 2 || st.Failures[0].Error != c.want {
				t.Errorf("failures %+v, want %q", st.Failures, c.want)
			}
			if f.audits(t, "igloo.agent.update", "failure") != 2 || f.audits(t, "agent.rollout.pause", "success") != 1 {
				t.Error("the audit log does not have it")
			}
			f.roll(t, 2)
			if got := len(fl.updates); got > 2 {
				t.Errorf("%d igloos were reached after the pause", got)
			}
			// An admin resumes it: the failed ones are tried again.
			for at := range fl.version {
				fl.bad[at], fl.version[at] = "", "v1.4.0"
			}
			f.Now = time.Now
			if _, err := f.ResumeAgentRollout(ctx, "v1.5.0"); err != nil {
				t.Fatal(err)
			}
			if ro := f.roll(t, 3); ro.Updated != 2 || ro.Failed != 0 || ro.PausedReason != "" {
				t.Errorf("after it was resumed: %+v", ro)
			}
		})
	}
}

func TestANewAgentCountsOnceItsCheckIsOver(t *testing.T) {
	f := newFixture(t, 20500, 20599)
	fl, _ := f.fleet(t, 1)
	f.Updates.Settled = UpdateSettled
	if _, err := f.StartAgentRollout(context.Background(), pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	if ro := f.roll(t, 3); ro.Waiting != 1 || fl.on("v1.5.0") != 1 {
		t.Fatalf("one that answers may still end again and again: %+v", ro)
	}
	f.Now = func() time.Time { return time.Now().Add(UpdateSettled + time.Second) }
	if ro := f.roll(t, 1); ro.Waiting != 0 || ro.Updated != 1 {
		t.Errorf("after the check: %+v", ro)
	}
}

func TestAnAgentRolloutWaitsForWhatARestartWouldSpoil(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20500, 20599)
	fl, _ := f.fleet(t, 3)
	at := slices.SortedFunc(maps.Keys(fl.version), netip.Addr.Compare)
	fl.bad[at[0]], fl.bad[at[1]], fl.version[at[2]] = "busy", "busy", ""
	if _, err := f.StartAgentRollout(ctx, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	if ro := f.roll(t, 2); ro.Updated+ro.Failed+ro.Waiting != 0 {
		t.Fatalf("busy and unreachable igloos count: %+v", ro)
	}
	fl.bad[at[1]] = ""
	// Two servers of different versions: only one of them has the new agent.
	hold := "Iglu servers run different versions."
	f.Updates.Hold = func() string { return hold }
	if ro := f.roll(t, 2); ro.Updated+ro.Waiting != 0 {
		t.Fatalf("it did not wait for the servers: %+v", ro)
	}
	hold = ""
	if ro := f.roll(t, 2); ro.Updated != 1 || ro.Failed != 0 {
		t.Errorf("the one that is free: %+v", ro)
	}
	// One that stops before its new agent answered is due again.
	f.exec(t, `UPDATE agent_rollout_igloos SET ok = NULL`)
	f.exec(t, `UPDATE igloos SET status = 'stopped'`)
	if ro := f.roll(t, 1); ro.Updated+ro.Failed+ro.Waiting != 0 {
		t.Errorf("after it stopped: %+v", ro)
	}
}

func TestRolloutsArePausedAndEndedOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20500, 20599)
	if _, err := f.StartAgentRollout(ctx, pgtype.UUID{}); !errors.Is(err, ErrNoAgent) {
		t.Errorf("without a signed agent: %v", err)
	}
	fl, _ := f.fleet(t, 3)
	if _, err := f.PauseAgentRollout(ctx, "v1.5.0", "x"); !errors.Is(err, ErrRolloutNotFound) {
		t.Errorf("one that is not there: %v", err)
	}
	if _, err := f.StartAgentRollout(ctx, pgtype.UUID{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ResumeAgentRollout(ctx, "v1.5.0"); !errors.Is(err, ErrRolloutResumed) {
		t.Errorf("one that runs: %v", err)
	}
	if ro, err := f.PauseAgentRollout(ctx, "v1.5.0", "Month end"); err != nil || ro.PausedReason != "Month end" || ro.PausedAt.Valid {
		t.Errorf("%+v, %v", ro, err)
	}
	if _, err := f.PauseAgentRollout(ctx, "v1.5.0", "x"); !errors.Is(err, ErrRolloutPaused) {
		t.Errorf("paused twice: %v", err)
	}
	if f.roll(t, 2); len(fl.updates) != 0 {
		t.Error("a paused rollout reached igloos")
	}
	f.Updates.Programs = release.Programs{"agent": {Program: release.Agent, Version: "v1.6.0", Platform: release.Platform}}
	if ro, err := f.StartAgentRollout(ctx, pgtype.UUID{}); err != nil || ro.Version != "v1.6.0" {
		t.Fatalf("%+v, %v", ro, err)
	}
	if st, _ := f.AgentStatus(ctx); len(st.Rollouts) != 2 || !st.Rollouts[1].CompletedAt.Valid {
		t.Errorf("the one before goes on: %+v", st.Rollouts)
	}
}

// hosts is one node's iglu-hostd.
type hosts struct {
	hostapi.Host
	version string
	refuse  error
	broken  bool // it takes the update, and the one before comes back
	got     string
}

func (h *hosts) For(string) (hostapi.Host, error)        { return h, nil }
func (h *hosts) Version(context.Context) (string, error) { return h.version, nil }
func (h *hosts) Update(_ context.Context, f release.File, program io.Reader) error {
	raw, _ := io.ReadAll(program)
	h.got = string(raw)
	if h.refuse == nil && !h.broken {
		h.version = f.Version
	}
	return h.refuse
}

func TestHostdIsUpdatedWhileItsNodeIsInMaintenance(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, 20500, 20599)
	program := t.TempDir() + "/iglu-hostd"
	if err := os.WriteFile(program, []byte("new hostd"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.Updates = Updates{Programs: release.Programs{program: {Program: release.Hostd, Version: "v1.5.0", Platform: release.Platform}}}
	h := &hosts{version: "v1.4.0"}
	f.Drives = &datasources.Drives{Hosts: hostapi.Hosts(h.For)}
	f.exec(t, `INSERT INTO capacity_nodes (node, online, cores, memory_mb, storage_gb, storage_used_gb, sampled_at) VALUES ('pve1', true, 8, 1, 1, 1, now())`)
	read := func() (version, problem string) {
		t.Helper()
		if err := f.TendUpdates(ctx); err != nil {
			t.Fatal(err)
		}
		if err := f.pool.QueryRow(ctx, `SELECT hostd_version, hostd_error FROM capacity_nodes`).Scan(&version, &problem); err != nil {
			t.Fatal(err)
		}
		return version, problem
	}
	if v, _ := read(); v != "v1.4.0" || h.got != "" {
		t.Fatalf("igloos run there: %s, sent %q", v, h.got)
	}
	f.exec(t, `UPDATE capacity_nodes SET state = 'maintenance'`)
	h.refuse = errors.New("the signature is not from the release key ")
	if v, problem := read(); v != "v1.4.0" || problem != "the signature is not from the release key" {
		t.Errorf("%s, %q", v, problem)
	}
	h.got = ""
	if read(); h.got != "" {
		t.Error("it is tried again and again")
	}
	again := func() {
		t.Helper()
		f.exec(t, `UPDATE capacity_nodes SET state = 'active'`)
		if _, problem := read(); problem != "" {
			t.Errorf("the problem stays: %q", problem)
		}
	}
	again()
	h.refuse, h.broken = nil, true
	f.exec(t, `UPDATE capacity_nodes SET state = 'maintenance'`)
	read()
	h.got = ""
	if v, problem := read(); v != "v1.4.0" || !strings.Contains(problem, "the one before is back") || h.got != "" {
		t.Errorf("one that did not start: %s, %q, sent again %q", v, problem, h.got)
	}
	again()
	h.broken = false
	f.exec(t, `UPDATE capacity_nodes SET state = 'maintenance'`)
	read()
	if v, problem := read(); v != "v1.5.0" || problem != "" || h.got != "new hostd" {
		t.Errorf("%s, %q, sent %q", v, problem, h.got)
	}
	if f.audits(t, "cluster.node.hostd_update", "success") != 2 || f.audits(t, "cluster.node.hostd_update", "failure") != 1 {
		t.Error("the audit log does not have both")
	}
}
