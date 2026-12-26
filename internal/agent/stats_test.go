package agent

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// write puts files under root, making their folders.
func write(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// statLine is a /proc/PID/stat line with the given CPU ticks and RSS pages.
func statLine(pid, comm string, ticks, pages int) string {
	f := make([]string, 22)
	for i := range f {
		f[i] = "0"
	}
	f[11], f[21] = strconv.Itoa(ticks), strconv.Itoa(pages)
	return pid + " (" + comm + ") S " + strings.Join(f[1:], " ") + "\n"
}

func TestStatsAndProcessesComeFromProcAndTheCgroup(t *testing.T) {
	proc, cg := t.TempDir(), t.TempDir()
	write(t, cg, map[string]string{
		"cpu.stat":       "usage_usec 1000000\nuser_usec 1\n",
		"cpu.max":        "200000 100000\n",
		"memory.current": "1073741824\n",
		"memory.max":     "4294967296\n",
		"io.stat":        "8:0 rbytes=1000 wbytes=2000 rios=1\n",
	})
	write(t, proc, map[string]string{
		"net/dev": "Inter-|   Receive\n face |bytes\n    lo: 999 0 0 0 0 0 0 0 999 0 0 0 0 0 0 0\n  eth0: 5000 0 0 0 0 0 0 0 7000 0 0 0 0 0 0 0\n",
		"net/tcp": "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
			"   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 4242 1\n" +
			"   1: 0100007F:1F91 0200007F:0050 01 00000000:00000000 00:00000000 00000000  1000        0 4343 1\n",
		"net/tcp6":    "  sl  local_address\n   0: 00000000000000000000000000000000:0016 00000000000000000000000000000000:0000 0A 0 0 0 0 0 0 0 99 1\n",
		"100/stat":    statLine("100", "code server", 50, 1000),
		"100/status":  "Name: node\nUid:\t1000\t1000\t1000\t1000\n",
		"100/comm":    "node\n",
		"100/cmdline": "node\x00server.js\x00--password\x00hunter2\x00--port=8080\x00",
		"200/stat":    statLine("200", "kworker", 10, 0),
		"200/status":  "Uid:\t0\t0\t0\t0\n",
		"200/comm":    "kworker/0:1\n",
		"200/cmdline": "",
	})
	if err := os.MkdirAll(filepath.Join(proc, "100/fd"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[4242]", filepath.Join(proc, "100/fd/3")); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	s := &Server{ProcRoot: proc, CgroupRoot: cg, Now: func() time.Time { return now }}
	s.Files, _ = testFiles(t)

	// Two readings 5 seconds apart: half a second of CPU on 2 cores is 5%.
	a := s.readUsage()
	now = now.Add(5 * time.Second)
	write(t, cg, map[string]string{"cpu.stat": "usage_usec 1500000\n", "io.stat": "8:0 rbytes=6000 wbytes=2000\n"})
	write(t, proc, map[string]string{"net/dev": "  eth0: 10000 0 0 0 0 0 0 0 7500 0 0 0 0 0 0 0\n"})
	got := sample(a, s.readUsage())
	want := agentapi.StatsSample{TS: now, CPU: 0.05, Cores: 2, Memory: 1 << 30, MemoryMax: 4 << 30, NetIn: 1000, NetOut: 100, DiskRead: 1000}
	if got != want {
		t.Errorf("sample = %+v\nwant     %+v", got, want)
	}

	// The busiest first; ticks are hundredths of a second, over a 1 s window.
	before := s.procTimes()
	write(t, proc, map[string]string{"100/stat": statLine("100", "code server", 80, 1000)})
	top := s.top(before, s.procTimes(), time.Second)
	if len(top) != 2 || top[0].PID != 100 || top[0].CPU != 0.3 || top[0].Memory != uint64(1000*os.Getpagesize()) { //nolint:gosec // a page size is positive
		t.Fatalf("top = %+v", top)
	}
	if top[0].Command != "node server.js --password [masked] --port=8080" {
		t.Errorf("command = %q", top[0].Command)
	}
	if top[1].Command != "[kworker/0:1]" || top[1].User != "root" {
		t.Errorf("kernel thread = %+v", top[1])
	}

	ports := s.listeners()
	if len(ports) != 2 || ports[0] != (agentapi.Listener{Port: 22, Address: "::"}) || ports[1] != (agentapi.Listener{Port: 8080, Address: "127.0.0.1", PID: 100, Process: "node"}) {
		t.Errorf("ports = %+v", ports)
	}
}

func TestCommandLinesAreRedactedAndCut(t *testing.T) {
	mask := (*Commands)(nil).mask([]string{"s3cr3t-value"})
	for raw, want := range map[string]string{ //nolint:gosec // G101: made-up secrets the test masks
		"curl\x00-H\x00Authorization: s3cr3t-value\x00": "curl -H Authorization: [masked]",
		"psql\x00postgres://dev:pa55@db/x\x00":          "psql postgres://dev:[masked]@db/x",
		"app\x00token=abc\x00--api-key\x00xyz\x00":      "app token=[masked] --api-key [masked]",
		"x\x00" + strings.Repeat("a", 200):              "x " + strings.Repeat("a", 117) + "…",
	} {
		if got := commandLine([]byte(raw), "x", mask); got != want {
			t.Errorf("%q = %q, want %q", raw, got, want)
		}
	}
}

func TestTheAgentServesPsAndStatsOverItsAPI(t *testing.T) {
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	proc, cg := t.TempDir(), t.TempDir()
	write(t, cg, map[string]string{"cpu.stat": "usage_usec 0\n", "memory.current": "100\n", "memory.max": "max\n"})
	write(t, proc, map[string]string{"1/stat": statLine("1", "init", 1, 1), "1/cmdline": "/sbin/init\x00"})
	s := &Server{Iglu: mustLoopback(), ControlHash: agentapi.Hash(control), Now: time.Now,
		ProcRoot: proc, CgroupRoot: cg, StatsEvery: 10 * time.Millisecond, PsWindow: time.Millisecond,
		SMI: func(context.Context) ([]byte, error) { return os.ReadFile("../nvidia/testdata/node.xml") }}
	s.Files, _ = testFiles(t)
	ts := httptest.NewUnstartedServer(s.Handler())
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	defer ts.Close()
	c := agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)

	ps, err := c.Processes(context.Background())
	if err != nil || len(ps.Processes) != 1 || ps.Processes[0].Command != "/sbin/init" || ps.Ports == nil {
		t.Fatalf("ps = %+v, %v", ps, err)
	}
	var samples []agentapi.StatsSample
	stop := errors.New("enough")
	err = c.StatsStream(context.Background(), func(s agentapi.StatsSample) error {
		samples = append(samples, s)
		if len(samples) == 2 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || samples[1].Memory != 100 || samples[1].MemoryMax != 0 {
		t.Fatalf("samples = %+v, %v", samples, err)
	}
	if g, err := c.GPU(t.Context()); err != nil || g.Cards != 3 || samples[1].GPU == nil || *samples[1].GPU.Use != *g.Use {
		t.Errorf("gpu = %+v, %v; in a sample %+v", g, err, samples[1].GPU)
	}
}

// Whoever is root in an igloo can answer for its agent.
func TestAnEndlessSampleEndsTheStatsStream(t *testing.T) {
	cert, err := Certificate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var sent atomic.Int64
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"cpu":0.5}` + "\n" + `{"x":"`))
		for r.Context().Err() == nil && sent.Load() < 64<<20 {
			n, err := w.Write(bytes.Repeat([]byte("a"), 32<<10))
			if err != nil {
				return
			}
			sent.Add(int64(n))
		}
	}))
	ts.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	ts.StartTLS()
	defer ts.Close()
	c := agentapi.NewClient(netip.MustParseAddrPort(ts.Listener.Addr().String()), agentapi.Fingerprint(cert.Certificate[0]), control)
	var samples []agentapi.StatsSample
	err = c.StatsStream(t.Context(), func(s agentapi.StatsSample) error { samples = append(samples, s); return nil })
	if !errors.Is(err, bufio.ErrTooLong) || len(samples) != 1 || samples[0].CPU != 0.5 || sent.Load() >= 64<<20 {
		t.Errorf("read %d samples, %v, after %d bytes", len(samples), err, sent.Load())
	}
}

// The root cgroup, all a virtual machine has, does not count memory.
func TestAVirtualMachinesMemoryComesFromProc(t *testing.T) {
	proc, cg := t.TempDir(), t.TempDir()
	write(t, cg, map[string]string{"cpu.stat": "usage_usec 1000000\n"})
	write(t, proc, map[string]string{"meminfo": "MemTotal:        8388608 kB\nMemFree:          524288 kB\nMemAvailable:    6291456 kB\n"})
	s := &Server{ProcRoot: proc, CgroupRoot: cg, Now: time.Now}
	if u := s.readUsage(); u.memory != 2<<30 || u.memoryMax != 8<<30 || u.cpuMicros != 1e6 {
		t.Errorf("usage = %+v", u)
	}
}
