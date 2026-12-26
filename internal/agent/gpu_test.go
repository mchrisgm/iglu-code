package agent

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/nvidia"
)

func TestTheAgentSaysHowBusyItsGPUsAre(t *testing.T) {
	// A Tesla T4 at 65%, and an A100 split in two, whose driver gives no use.
	out, err := os.ReadFile("../nvidia/testdata/node.xml")
	if err != nil {
		t.Fatal(err)
	}
	now, asked := time.Unix(1000, 0), 0
	var fails error
	s := &Server{Now: func() time.Time { return now }, SMI: func(context.Context) ([]byte, error) { asked++; return out, fails }}
	const mib = 1 << 20
	g := s.readGPU(t.Context())
	if g.Cards != 3 || g.Use == nil || *g.Use != 0.65 || g.MemoryMax != (15360+2*19968)*mib || g.Memory < 1032*mib {
		t.Errorf("gpu = %+v", g)
	}
	now = now.Add(gpuFresh - time.Second)
	s.readGPU(t.Context())
	if asked != 1 {
		t.Errorf("asked %d times within %s", asked, gpuFresh)
	}
	// A card that stops answering has no figures, rather than its last ones.
	now, fails = now.Add(gpuFresh), errors.New("timed out")
	if g := s.readGPU(t.Context()); g.Cards != 0 || asked != 2 {
		t.Errorf("after a failure = %+v, asked %d", g, asked)
	}
	// Without NVIDIA's software there is no GPU, and nothing to warn of.
	now, fails, out = now.Add(gpuFresh), nil, nil
	if g := s.readGPU(t.Context()); g != (agentapi.GPU{}) {
		t.Errorf("without a GPU = %+v", g)
	}

	slices := gpuUse(nvidia.Log{GPUs: []nvidia.GPU{{MIG: "Enabled", Use: "N/A", Memory: nvidia.Memory{Total: "40960 MiB", Used: "600 MiB"},
		Slices: []nvidia.Slice{{Memory: nvidia.Memory{Total: "19968 MiB", Used: "300 MiB"}}}}}})
	if slices.Cards != 1 || slices.Use != nil || slices.MemoryMax != 19968*mib {
		t.Errorf("one slice = %+v", slices)
	}
	of := func(used ...string) *float64 {
		log := nvidia.Log{GPUs: []nvidia.GPU{{MIG: "Enabled"}}}
		for _, u := range used {
			log.GPUs[0].Slices = append(log.GPUs[0].Slices, nvidia.Slice{Memory: nvidia.Memory{Total: "19968 MiB", Used: u}})
		}
		return gpuUse(log).Use
	}
	if use := of("11 MiB", "44 MiB"); use == nil || *use != 0 {
		t.Errorf("slices that no program has open: %v, want 0", use)
	}
	if of("11 MiB", "153 MiB") != nil || of("N/A") != nil {
		t.Error("a slice in use, or one that does not say, has a figure")
	}
}
