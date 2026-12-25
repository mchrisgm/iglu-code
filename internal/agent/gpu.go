package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os/exec"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/nvidia"
)

const (
	// smiTimeout keeps a card that hangs nvidia-smi from holding up a sample.
	smiTimeout = 3 * time.Second
	// gpuFresh is how long one answer serves: the live console, the igloo's
	// graph and the usage records may all ask in the same five seconds.
	gpuFresh = 4 * time.Second
)

// gpuState is the last answer of nvidia-smi.
type gpuState struct {
	mu  sync.Mutex
	at  time.Time
	got agentapi.GPU
}

// gpu is GET /gpu.
func (s *Server) gpu(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(s.readGPU(r.Context()))
}

// readGPU asks nvidia-smi how busy the igloo's cards are. An igloo without a
// GPU, or whose card does not answer, has none.
func (s *Server) readGPU(ctx context.Context) agentapi.GPU {
	s.gpus.mu.Lock()
	defer s.gpus.mu.Unlock()
	if !s.gpus.at.IsZero() && s.Now().Sub(s.gpus.at) < gpuFresh {
		return s.gpus.got
	}
	ask := s.SMI
	if ask == nil {
		ask = smi
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), smiTimeout) // the answer serves the next caller too
	defer cancel()
	out, err := ask(ctx)
	var log nvidia.Log
	if err == nil && len(out) > 0 {
		log, err = nvidia.Parse(out)
	}
	if err != nil {
		slog.Warn("nvidia-smi does not answer", "event", "gpu.unreadable", "err", err)
	}
	s.gpus.at, s.gpus.got = s.Now(), gpuUse(log)
	return s.gpus.got
}

// smi is `nvidia-smi -q -x`, or nothing in an igloo without NVIDIA's software.
func smi(ctx context.Context) ([]byte, error) {
	path, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return nil, nil //nolint:nilerr // no GPU software is no GPU
	}
	return exec.CommandContext(ctx, path, "-q", "-x").Output() //nolint:gosec // found on root's own path
}

// emptySlice is less memory than any program takes that opens a slice. NVIDIA's
// MIG user guide shows 11 to 44 MiB in use on empty ones, and 153 and more for
// its smallest example.
const emptySlice = 100

// gpuUse adds up the cards. Of a split card an igloo has only its slices,
// which have memory but no use of their own: only that no program has one open
// can be told, from its memory.
// shortcut: a program that keeps a slice open and does nothing is not found;
// ask NVIDIA's DCGM on the node when that matters (issue #409).
func gpuUse(log nvidia.Log) agentapi.GPU {
	var g agentapi.GPU
	const mib = 1 << 20
	add := func(m nvidia.Memory) (empty bool) {
		used, ok := nvidia.Number(m.Used)
		total, _ := nvidia.Number(m.Total)
		g.Cards++
		g.Memory += uint64(used) * mib     //nolint:gosec // Number is never negative
		g.MemoryMax += uint64(total) * mib //nolint:gosec // as above
		return ok && used < emptySlice
	}
	busy, known, empty, opened := 0.0, 0, false, false
	for _, c := range log.GPUs {
		if c.MIG == "Enabled" {
			for _, p := range c.Slices {
				if add(p.Memory) {
					empty = true
				} else {
					opened = true
				}
			}
			continue
		}
		add(c.Memory)
		if use, ok := nvidia.Number(c.Use); ok {
			busy += float64(use) / 100
			known++
		}
	}
	if known > 0 || empty && !opened {
		busy /= float64(max(known, 1))
		g.Use = &busy
	}
	return g
}
