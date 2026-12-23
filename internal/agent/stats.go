package agent

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/netip"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// clockTicks is USER_HZ, the unit of /proc/PID/stat's times.
// shortcut: fixed at 100, which every Linux build Iglu's images run sets; read sysconf(_SC_CLK_TCK) if that changes.
const clockTicks = 100

// usage is the igloo's counters at one moment.
type usage struct {
	at                  time.Time
	cpuMicros           uint64
	netIn, netOut       uint64
	diskRead, diskWrite uint64
	memory, memoryMax   uint64
	cores               float64
}

// readUsage reads the container's cgroup (v2) and network counters. In a
// virtual machine that is the kernel's root cgroup, which counts everything but
// says nothing of memory (docs.kernel.org, cgroup-v2, memory.current).
func (s *Server) readUsage() usage {
	cg, proc := cmp.Or(s.CgroupRoot, "/sys/fs/cgroup"), cmp.Or(s.ProcRoot, "/proc")
	u := usage{at: s.Now(), cores: float64(runtime.NumCPU())}
	for line := range strings.Lines(readText(filepath.Join(cg, "cpu.stat"))) {
		if v, ok := strings.CutPrefix(line, "usage_usec "); ok {
			u.cpuMicros = parseUint(v)
		}
	}
	if f := strings.Fields(readText(filepath.Join(cg, "cpu.max"))); len(f) == 2 && f[0] != "max" {
		if quota, period := parseUint(f[0]), parseUint(f[1]); quota > 0 && period > 0 {
			u.cores = float64(quota) / float64(period)
		}
	}
	u.memory = parseUint(readText(filepath.Join(cg, "memory.current")))
	u.memoryMax = parseUint(readText(filepath.Join(cg, "memory.max"))) // "max" reads as 0
	if u.memory == 0 {
		var free uint64
		for line := range strings.Lines(readText(filepath.Join(proc, "meminfo"))) {
			switch f := strings.Fields(line); {
			case len(f) < 2:
			case f[0] == "MemTotal:":
				u.memoryMax = parseUint(f[1]) * 1024
			case f[0] == "MemAvailable:":
				free = parseUint(f[1]) * 1024
			}
		}
		u.memory = u.memoryMax - min(free, u.memoryMax)
	}
	for line := range strings.Lines(readText(filepath.Join(cg, "io.stat"))) {
		for _, kv := range strings.Fields(line) {
			if v, ok := strings.CutPrefix(kv, "rbytes="); ok {
				u.diskRead += parseUint(v)
			} else if v, ok := strings.CutPrefix(kv, "wbytes="); ok {
				u.diskWrite += parseUint(v)
			}
		}
	}
	for line := range strings.Lines(readText(filepath.Join(proc, "net/dev"))) {
		name, counters, ok := strings.Cut(line, ":")
		if f := strings.Fields(counters); ok && strings.TrimSpace(name) != "lo" && len(f) >= 9 {
			u.netIn += parseUint(f[0])
			u.netOut += parseUint(f[8])
		}
	}
	return u
}

// sample is the use between two readings.
func sample(a, b usage) agentapi.StatsSample {
	secs := b.at.Sub(a.at).Seconds()
	if secs <= 0 {
		secs = 1
	}
	rate := func(x, y uint64) float64 {
		if y < x { // a counter reset
			return 0
		}
		return float64(y-x) / secs
	}
	out := agentapi.StatsSample{TS: b.at.UTC(), Cores: b.cores, Memory: b.memory, MemoryMax: b.memoryMax,
		NetIn: rate(a.netIn, b.netIn), NetOut: rate(a.netOut, b.netOut), DiskRead: rate(a.diskRead, b.diskRead), DiskWrite: rate(a.diskWrite, b.diskWrite)}
	if b.cores > 0 {
		out.CPU = rate(a.cpuMicros, b.cpuMicros) / 1e6 / b.cores
	}
	return out
}

// statsStream is GET /stats/stream: a sample every StatsEvery, as JSON
// lines, until Iglu hangs up (spec §19.5).
func (s *Server) statsStream(w http.ResponseWriter, r *http.Request) {
	every := cmp.Or(s.StatsEvery, agentapi.StatsEvery)
	w.Header().Set("Content-Type", "application/x-ndjson")
	rc := http.NewResponseController(w)
	enc := json.NewEncoder(w)
	prev := s.readUsage()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
		next := s.readUsage()
		now := sample(prev, next)
		if g := s.readGPU(r.Context()); g.Cards > 0 {
			now.GPU = &g
		}
		if enc.Encode(now) != nil || rc.Flush() != nil {
			return
		}
		prev = next
	}
}

// procTimes is each process's CPU time in ticks, its resident memory and
// its owner's uid, from /proc/PID/stat and status.
type procTime struct {
	ticks  uint64
	memory uint64
	uid    string
}

func (s *Server) procTimes() map[int]procTime {
	proc := cmp.Or(s.ProcRoot, "/proc")
	entries, _ := os.ReadDir(proc)
	out := make(map[int]procTime, len(entries))
	page := uint64(os.Getpagesize()) //nolint:gosec // a page size is positive
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat := readText(filepath.Join(proc, e.Name(), "stat"))
		// The command name in brackets may hold spaces; fields follow the last ')'.
		i := strings.LastIndexByte(stat, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(stat[i+1:])
		if len(f) < 22 {
			continue
		}
		t := procTime{ticks: parseUint(f[11]) + parseUint(f[12]), memory: parseUint(f[21]) * page}
		for line := range strings.Lines(readText(filepath.Join(proc, e.Name(), "status"))) {
			if v, ok := strings.CutPrefix(line, "Uid:"); ok {
				if ids := strings.Fields(v); len(ids) > 0 {
					t.uid = ids[0]
				}
			}
		}
		out[pid] = t
	}
	return out
}

// commandLine is a process's arguments joined by spaces, redacted, then cut
// to MaxCommand characters; a kernel thread shows its name in brackets.
func commandLine(raw []byte, comm string, mask func(string) string) string {
	cmd := strings.TrimSpace(string(bytes.ReplaceAll(bytes.TrimRight(raw, "\x00"), []byte{0}, []byte{' '})))
	if cmd == "" {
		return "[" + comm + "]"
	}
	cmd = agentapi.MaskArguments(mask(cmd))
	if utf8.RuneCountInString(cmd) > agentapi.MaxCommand {
		cmd = string([]rune(cmd)[:agentapi.MaxCommand-1]) + "…"
	}
	if !utf8.ValidString(cmd) {
		cmd = strings.ToValidUTF8(cmd, "?")
	}
	return cmd
}

// top lists the busiest processes between two readings window apart.
func (s *Server) top(before, after map[int]procTime, window time.Duration) []agentapi.Process {
	proc := cmp.Or(s.ProcRoot, "/proc")
	mask := s.Commands.mask(s.secretValues())
	names := map[string]string{}
	out := make([]agentapi.Process, 0, len(after))
	for pid, t := range after {
		p := agentapi.Process{PID: pid, Memory: t.memory}
		if b, ok := before[pid]; ok && t.ticks >= b.ticks && window > 0 {
			p.CPU = float64(t.ticks-b.ticks) / clockTicks / window.Seconds()
		}
		if _, ok := names[t.uid]; !ok {
			names[t.uid] = t.uid
			if u, err := user.LookupId(t.uid); err == nil {
				names[t.uid] = u.Username
			}
		}
		p.User = names[t.uid]
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b agentapi.Process) int {
		return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(b.Memory, a.Memory), cmp.Compare(a.PID, b.PID))
	})
	out = out[:min(len(out), agentapi.TopProcesses)]
	for i := range out {
		dir := filepath.Join(proc, strconv.Itoa(out[i].PID))
		raw, _ := os.ReadFile(filepath.Join(dir, "cmdline")) //nolint:gosec // G304: a /proc path built from a pid
		out[i].Command = commandLine(raw, strings.TrimSpace(readText(filepath.Join(dir, "comm"))), mask)
	}
	return out
}

// listeners are the listening TCP sockets, with the process holding each.
func (s *Server) listeners() []agentapi.Listener {
	proc := cmp.Or(s.ProcRoot, "/proc")
	byInode := map[string]agentapi.Listener{}
	for _, file := range []string{"net/tcp", "net/tcp6"} {
		lines := strings.Split(readText(filepath.Join(proc, file)), "\n")
		for _, line := range lines[min(1, len(lines)):] {
			f := strings.Fields(line)
			if len(f) < 10 || f[3] != "0A" { // 0A is LISTEN
				continue
			}
			addr, port, ok := strings.Cut(f[1], ":")
			n, err := strconv.ParseUint(port, 16, 16)
			if !ok || err != nil {
				continue
			}
			byInode[f[9]] = agentapi.Listener{Port: int(n), Address: socketAddress(addr)}
		}
	}
	entries, _ := os.ReadDir(proc)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		fds, _ := os.ReadDir(filepath.Join(proc, e.Name(), "fd"))
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(proc, e.Name(), "fd", fd.Name()))
			inode, ok := strings.CutPrefix(target, "socket:[")
			if err != nil || !ok {
				continue
			}
			inode = strings.TrimSuffix(inode, "]")
			if l, found := byInode[inode]; found && l.PID == 0 {
				l.PID, l.Process = pid, strings.TrimSpace(readText(filepath.Join(proc, e.Name(), "comm")))
				byInode[inode] = l
			}
		}
	}
	out := make([]agentapi.Listener, 0, len(byInode))
	for _, l := range byInode {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b agentapi.Listener) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), strings.Compare(a.Address, b.Address))
	})
	return slices.CompactFunc(out, func(a, b agentapi.Listener) bool { return a == b })
}

// socketAddress reads /proc/net/tcp's address: hex, each 32-bit word in
// host (little-endian) order.
func socketAddress(h string) string {
	b, err := hex.DecodeString(h)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return h
	}
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	a, _ := netip.AddrFromSlice(b)
	return a.Unmap().String()
}

// ps is GET /ps: the busiest processes over one second, and the listening
// ports (spec §19.5).
func (s *Server) ps(w http.ResponseWriter, r *http.Request) {
	window := cmp.Or(s.PsWindow, time.Second)
	before := s.procTimes()
	select {
	case <-r.Context().Done():
		return
	case <-time.After(window):
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(agentapi.Processes{Processes: s.top(before, s.procTimes(), window), Ports: s.listeners()})
}

// readText reads a small /proc or cgroup file, or "" when it cannot.
func readText(path string) string {
	f, err := os.Open(path) //nolint:gosec // G304: fixed /proc and cgroup paths
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	var b strings.Builder
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		b.WriteString(sc.Text())
		b.WriteByte('\n')
	}
	return b.String()
}

func parseUint(s string) uint64 {
	n, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	return n
}
