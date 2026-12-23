package main

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

const (
	mockGPUTemplate = 9200
	mockGPUNode     = "pve-mock-2"
	// mockGPUDriver is on the mock node and in the mock GPU template.
	mockGPUDriver = "580.105.08"
	mockSplitCard = "A100 80GB PCIe"
	mockSlice     = "3g.40gb"
)

// mockGPUs gives the mock cluster's second node its graphics cards (spec §30),
// one for each way to use them and two that wait for an admin's choice.
func mockGPUs(host *hostapi.Fake, pve *proxmox.Fake) {
	host.Cards = map[string]hostapi.GPUs{mockGPUNode: {Driver: mockGPUDriver, Cards: []hostapi.GPU{
		{PCI: "0000:3b:00.0", Model: "Tesla T4", MemoryMB: 15360, Bound: "nvidia"},
		{PCI: "0000:5e:00.0", Model: mockSplitCard, MemoryMB: 81920, Bound: "nvidia", MIG: "on", Profiles: []string{"1g.10gb", "2g.20gb", mockSlice},
			Slices: []hostapi.GPUSlice{{ID: "1", Profile: mockSlice, MemoryMB: 40192}, {ID: "2", Profile: mockSlice, MemoryMB: 40192}}},
		{PCI: "0000:86:00.0", Model: "L4", MemoryMB: 23034, Bound: "nvidia"},
		{PCI: "0000:af:00.0", Model: "L4", MemoryMB: 23034, Bound: "nvidia"},
		{PCI: "0000:d8:00.0", Model: "Tesla V100 PCIe 32GB", Bound: "vfio-pci"},
	}}}
	host.OnGPUs = func(_ string, g hostapi.GuestGPUs) error {
		names := make([]string, len(g.GPUs))
		for i, r := range g.GPUs {
			names[i] = r.PCI + r.Slice
		}
		return pve.PassGPUs(g.VMID, names)
	}
}

// seedMockGPUs makes the choices an admin would for three of the cards, once.
// The first look at the node fills in the rest.
func seedMockGPUs(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, `INSERT INTO gpus (node, pci_address, mode, mig_profile) VALUES
		($1, '0000:3b:00.0', 'shared', ''), ($1, '0000:5e:00.0', 'mig', $2), ($1, '0000:d8:00.0', 'dedicated', '') ON CONFLICT DO NOTHING`, mockGPUNode, mockSlice)
	return err
}
