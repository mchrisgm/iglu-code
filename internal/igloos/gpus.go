package igloos

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The uses of a graphics card (spec §12.17), as in gpu.mode and gpus.mode.
const (
	GPUNone      = "none"
	GPUShared    = "shared"    // several containers at once
	GPUDedicated = "dedicated" // one virtual machine
	GPUSlices    = "mig"       // each slice one container
)

// gpuAsk is what an igloo's settings ask for: count cards, or slices, of one
// model on one node. The zero gpuAsk is none.
type gpuAsk struct {
	mode, model string
	count       int
}

// lane is the queue of requests that wait for the same GPUs.
func (g gpuAsk) lane() string { return strings.TrimSpace(g.mode + " " + g.model) }

// priced is the model as the rates name it: a shared card has a price of its
// own (spec §14.1).
func (g gpuAsk) priced() string {
	if g.mode == GPUShared {
		return g.model + " (shared)"
	}
	return g.model
}

// PricedGPU is the GPU model that settings ask for, as the rates name it, and
// how many.
func PricedGPU(settings map[string]json.RawMessage) (string, int) {
	raw, err := json.Marshal(settings)
	if err != nil {
		return "", 0
	}
	ask := gpuAskOf(raw)
	return ask.priced(), ask.count
}

// gpuAskOf reads an igloo's settings. One whose model or count its owner's
// policy has since taken away asks for none.
func gpuAskOf(settings []byte) gpuAsk {
	var s struct {
		Mode   string   `json:"gpu.mode"`
		Models []string `json:"gpu.models"`
		Count  int      `json:"gpu.max_per_igloo"`
	}
	if json.Unmarshal(settings, &s) != nil || s.Mode == "" || s.Mode == GPUNone || len(s.Models) != 1 || s.Count < 1 {
		return gpuAsk{}
	}
	return gpuAsk{s.Mode, s.Models[0], s.Count}
}

// gpuAllowed is what an igloo's settings ask for, held to what its owner's
// policy allows now: a stopped or waiting igloo's were last checked when it ran
// or was made. Not inside a transaction, as it takes connections of its own.
func (s *Service) gpuAllowed(ctx context.Context, owner pgtype.UUID, settings []byte) (gpuAsk, error) {
	ask := gpuAskOf(settings)
	if ask.count == 0 || s.Entitlements == nil {
		return ask, nil
	}
	ents, err := s.Entitlements.For(ctx, owner.String())
	if err != nil {
		return gpuAsk{}, err
	}
	return ask.within(ents)
}

// within is what a policy leaves of g.
func (g gpuAsk) within(ents map[string]entitlements.Field) (gpuAsk, error) {
	asked := map[string]json.RawMessage{}
	for key, v := range map[string]any{"gpu.mode": g.mode, "gpu.models": []string{g.model}, "gpu.max_per_igloo": g.count} {
		raw, err := json.Marshal(v)
		if err != nil {
			return gpuAsk{}, err
		}
		asked[key] = raw
	}
	allowed, _, err := entitlements.ValidateSettings(registry.All(), ents, asked)
	if err != nil {
		return gpuAsk{}, err
	}
	raw, err := json.Marshal(allowed)
	return gpuAskOf(raw), err
}

// gpuUnit is what an igloo can be given: a card, or a slice of one, which is a
// model of its own, such as "A100-PCIE-40GB 3g.20gb".
type gpuUnit struct {
	store.Gpu
	slice, model string
	memoryMB     int
	places, held int // how many igloos may have it at once, and how many do
}

func (u gpuUnit) free() bool { return u.State == "ready" && u.held < u.places }

// gpuUnits lists every card and slice in use for igloos, held by others than
// self.
func (s *Service) gpuUnits(ctx context.Context, q *store.Queries, self pgtype.UUID) ([]gpuUnit, error) {
	cards, err := q.GPUs(ctx)
	if err != nil || len(cards) == 0 {
		return nil, err
	}
	holders, err := q.GPUHolders(ctx)
	if err != nil {
		return nil, err
	}
	var units []gpuUnit
	for _, c := range cards {
		switch c.Mode {
		case GPUShared:
			units = append(units, gpuUnit{Gpu: c, model: c.Model, memoryMB: int(c.MemoryGb) * 1024, places: s.gpuShare()})
		case GPUDedicated:
			units = append(units, gpuUnit{Gpu: c, model: c.Model, memoryMB: int(c.MemoryGb) * 1024, places: 1})
		case GPUSlices:
			var parts []hostapi.GPUSlice
			if err := json.Unmarshal(c.SlicesJson, &parts); err != nil {
				return nil, err
			}
			for _, p := range parts {
				units = append(units, gpuUnit{Gpu: c, slice: p.ID, model: c.Model + " " + p.Profile, memoryMB: p.MemoryMB, places: 1})
			}
		}
	}
	for i, u := range units {
		for _, h := range holders {
			if h.GpuID == u.ID && h.Slice == u.slice && h.IglooID != self {
				units[i].held++
			}
		}
	}
	return units, nil
}

// gpuShare is how many igloos share one card (gpu.shared_per_card).
func (s *Service) gpuShare() int {
	places := 4
	if s.Settings != nil {
		_ = s.Settings.Decode("gpu.shared_per_card", &places) // the registry's default on a miss
	}
	return places
}

// withGPUs gives each node the cards n can have there, or why it can have
// none. A container needs the driver version its template was built with, as
// NVIDIA's libraries refuse any other.
func (s *Service) withGPUs(ctx context.Context, q *store.Queries, loads []nodeLoad, n need, self pgtype.UUID) error {
	if n.gpu.count == 0 {
		return nil
	}
	units, err := s.gpuUnits(ctx, q, self)
	if err != nil {
		return err
	}
	for i := range loads {
		var fit []gpuUnit
		loads[i].noGPU = "no " + n.gpu.model
		for _, u := range units {
			switch {
			case u.Node != loads[i].Node || u.Mode != n.gpu.mode || u.model != n.gpu.model:
			case n.gpu.mode != GPUDedicated && u.State == "ready" && u.Driver != n.driver:
				loads[i].noGPU = fmt.Sprintf("GPU driver %s, not %s", u.Driver, cmp.Or(n.driver, "in the template"))
			default:
				loads[i].noGPU = "no free " + n.gpu.model
				if u.free() {
					fit = append(fit, u)
				}
			}
		}
		if len(fit) >= n.gpu.count {
			slices.SortStableFunc(fit, func(a, b gpuUnit) int { return cmp.Compare(a.held, b.held) })
			loads[i].noGPU, loads[i].gpus = "", fit[:n.gpu.count]
		}
	}
	return nil
}

// allocate gives igloo id the cards of a placement and takes back any others.
// The cards may have gone since the placement was made, unless the caller has
// held the node rows since.
func (s *Service) allocate(ctx context.Context, q *store.Queries, id pgtype.UUID, p placement) error {
	if err := q.ReleaseGPUs(ctx, id); err != nil || len(p.gpus) == 0 {
		return err
	}
	if _, err := q.LockCapacityNodes(ctx); err != nil {
		return err
	}
	now, err := s.gpuUnits(ctx, q, id)
	if err != nil {
		return err
	}
	for _, want := range p.gpus {
		if !slices.ContainsFunc(now, func(u gpuUnit) bool { return u.ID == want.ID && u.slice == want.slice && u.free() }) {
			return &Refusal{"no_node", "Another igloo has just taken the GPU on " + p.node + "."}
		}
		if err := q.AllocateGPU(ctx, store.AllocateGPUParams{GpuID: want.ID, IglooID: id, Slice: want.slice, AllocatedAt: s.stamp()}); err != nil {
			return err
		}
	}
	one := p.gpus[0]
	raw, err := json.Marshal(map[string]any{"mode": one.Mode, "model": gpuAsk{mode: one.Mode, model: one.model}.priced(), "count": len(p.gpus)})
	if err != nil {
		return err
	}
	return q.SetIglooGPU(ctx, store.SetIglooGPUParams{ID: id, GpuJson: raw})
}

// release takes an igloo's cards back when its start failed, so that a card
// does not wait for someone to look at the error.
func (s *Service) release(ctx context.Context, id pgtype.UUID, failed error) error {
	if failed == nil {
		return nil
	}
	return errors.Join(failed, store.New(s.pool).ReleaseGPUs(context.WithoutCancel(ctx), id))
}

// heldGPU is what an igloo was given at its last start and has not given back.
func heldGPU(gpuJSON []byte) gpuAsk {
	var g struct {
		Mode, Model string
		Count       int
	}
	if json.Unmarshal(gpuJSON, &g) != nil || g.Count < 1 {
		return gpuAsk{}
	}
	return gpuAsk{g.Mode, strings.TrimSuffix(g.Model, " (shared)"), g.Count}
}

// hasGPU says whether an igloo has a card.
func hasGPU(ig Igloo) bool { return heldGPU(ig.GpuJson).count > 0 }

// passed is a device of the node in a container's or VM's configuration, as
// iglu-hostd sets it for a GPU.
var passed = regexp.MustCompile(`^(hostpci|dev)\d+$`)

// setGPUs gives a stopped container or VM the cards igloo id was allocated,
// none for a zero id, and takes away any others: those of an earlier start, or
// that a copy or a backup brought along, which may be another igloo's by now.
// have is its configuration.
func (s *Service) setGPUs(ctx context.Context, node string, vmid int, id pgtype.UUID, have map[string]string) error {
	want := hostapi.GuestGPUs{VMID: vmid, GPUs: []hostapi.GPURef{}}
	if id.Valid {
		held, err := store.New(s.pool).GPUsOfIgloo(ctx, id)
		if err != nil {
			return err
		}
		for _, h := range held {
			if h.Node != node {
				return fmt.Errorf("its GPU is on %s, and it is on %s", h.Node, node)
			}
			want.GPUs = append(want.GPUs, hostapi.GPURef{PCI: h.PciAddress, Slice: h.Slice})
		}
	}
	if len(want.GPUs) == 0 && !passesGPU(have) {
		return nil
	}
	if s.Drives == nil {
		return hostapi.ErrNoHelper
	}
	host, err := s.Drives.Hosts.For(node)
	if err == nil {
		err = host.SetGPUs(ctx, want)
	}
	if err != nil {
		return fmt.Errorf("the igloo's GPU could not be set: %w", err)
	}
	return nil
}

// passesGPU says whether a container or VM has a device of the node.
func passesGPU(have map[string]string) bool {
	for k, v := range have {
		if passed.MatchString(k) && (strings.HasPrefix(k, "hostpci") || strings.Contains(v, "/dev/nvidia")) {
			return true
		}
	}
	return false
}

// checkGPU refuses settings that ask for a GPU this template cannot use, or
// that no node has. One that is only in use is fine: the igloo waits for it.
func (s *Service) checkGPU(ctx context.Context, template, version string, settings map[string]json.RawMessage) error {
	var mode string
	if json.Unmarshal(settings["gpu.mode"], &mode) != nil || mode == "" || mode == GPUNone {
		return nil
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	ask := gpuAskOf(raw)
	if ask.count == 0 {
		return &Refusal{Code: "gpu_choice", Message: "Choose one GPU model, and how many the igloo needs."}
	}
	q := store.New(s.pool)
	t, err := q.TemplatePlacement(ctx, store.TemplatePlacementParams{ID: template, Version: version})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	switch {
	case ask.mode == GPUDedicated && t.Kind != KindLinuxVM:
		return &Refusal{Code: "gpu_kind", Message: "Only a Linux virtual machine igloo can have a whole GPU. Choose its template, or a shared GPU or a slice for a container."}
	case ask.mode != GPUDedicated && t.Kind != KindContainer:
		return &Refusal{Code: "gpu_kind", Message: "A virtual machine igloo takes a whole GPU. Shared ones and slices are for containers."}
	case ask.mode != GPUDedicated && t.GpuDriver == "":
		return &Refusal{Code: "gpu_template", Message: "This template has no GPU software. Choose a GPU template."}
	}
	units, err := s.gpuUnits(ctx, q, pgtype.UUID{})
	if err != nil {
		return err
	}
	most, on := 0, map[string]int{}
	for _, u := range units {
		if u.Mode == ask.mode && u.model == ask.model && u.State != "missing" {
			on[u.Node]++
			most = max(most, on[u.Node])
		}
	}
	if most < ask.count {
		return &Refusal{Code: "gpu_none", Message: fmt.Sprintf("No server has %d of the GPU %s for this. The most is %d.", ask.count, ask.model, most)}
	}
	return nil
}
