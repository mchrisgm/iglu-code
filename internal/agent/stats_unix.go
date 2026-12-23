//go:build !windows

package agent

import (
	"bufio"
	"cmp"
	"encoding/hex"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// clockTicks is USER_HZ, the unit of /proc/PID/stat's times.
// shortcut: fixed at 100, which every Linux build Iglu's images run sets; read sysconf(_SC_CLK_TCK) if that changes.
const clockTicks = 100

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

// procTimes reads /proc/PID/stat and status.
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
		t := procTime{cpu: time.Duration(parseUint(f[11])+parseUint(f[12])) * time.Second / clockTicks, memory: parseUint(f[21]) * page} //nolint:gosec // far below 292 years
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

// commandOf is a process's arguments, separated by zero bytes, and its name.
func (s *Server) commandOf(pid int) (raw []byte, name string) {
	dir := filepath.Join(cmp.Or(s.ProcRoot, "/proc"), strconv.Itoa(pid))
	raw, _ = os.ReadFile(filepath.Join(dir, "cmdline")) //nolint:gosec // G304: a /proc path built from a pid
	return raw, strings.TrimSpace(readText(filepath.Join(dir, "comm")))
}

func (s *Server) listening() []agentapi.Listener {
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
	return out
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
