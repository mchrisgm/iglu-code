package main

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// mockBinds writes the mock helper's drive binds into the mock Proxmox
// container configuration as mpN entries, the way iglu-hostd's pct set
// does, so the reconcile loop sees which drives an igloo has (spec §30).
func mockBinds(pve *proxmox.Fake) func(vmid int, binds []hostapi.Bind) {
	return func(vmid int, binds []hostapi.Bind) {
		ctx := context.Background()
		vms, err := pve.Resources(ctx, "vm")
		if err != nil {
			return
		}
		for _, vm := range vms {
			if vm.VMID != vmid {
				continue
			}
			have, err := pve.Config(ctx, vm.Node, vmid)
			if err != nil {
				return
			}
			v := url.Values{}
			for i, b := range binds {
				path, _ := b.Path()
				ro := map[string]string{"ro": "1", "rw": "0"}[b.Mode]
				v.Set("mp"+strconv.Itoa(i), path+",mp="+hostapi.DriveMount+"/"+b.Name+",ro="+ro+",backup=0,replicate=0")
			}
			for key, value := range have {
				if strings.HasPrefix(key, "mp") && strings.Contains(value, ",mp="+hostapi.DriveMount+"/") && !v.Has(key) {
					v.Add("delete", key)
				}
			}
			if err := pve.Configure(ctx, vm.Node, vmid, v); err != nil {
				slog.Warn("the mock drive binds could not be recorded", "event", "mock.drive_binds_failed", "error", err.Error())
			}
			return
		}
	}
}
