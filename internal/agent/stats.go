package agent

import (
	"bytes"
	"cmp"
	"encoding/json"
	"net/http"
	"os/user"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// usage is the igloo's counters at one moment.
type usage struct {
	at                  time.Time
	cpuMicros           uint64
	netIn, netOut       uint64
	diskRead, diskWrite uint64
	memory, memoryMax   uint64
	cores               float64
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

// procTime is a process's CPU time, its resident memory and its owner's uid,
// or SID on Windows.
type procTime struct {
	cpu    time.Duration
	memory uint64
	uid    string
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
	mask := s.Commands.mask(s.secretValues())
	names := map[string]string{}
	out := make([]agentapi.Process, 0, len(after))
	for pid, t := range after {
		p := agentapi.Process{PID: pid, Memory: t.memory}
		if b, ok := before[pid]; ok && t.cpu >= b.cpu && window > 0 {
			p.CPU = (t.cpu - b.cpu).Seconds() / window.Seconds()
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
		raw, name := s.commandOf(out[i].PID)
		out[i].Command = commandLine(raw, name, mask)
	}
	return out
}

// listeners are the listening TCP sockets, with the process holding each.
func (s *Server) listeners() []agentapi.Listener {
	out := s.listening()
	slices.SortFunc(out, func(a, b agentapi.Listener) int {
		return cmp.Or(cmp.Compare(a.Port, b.Port), strings.Compare(a.Address, b.Address))
	})
	return slices.CompactFunc(out, func(a, b agentapi.Listener) bool { return a == b })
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
