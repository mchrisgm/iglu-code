//go:build !windows

package agent

import (
	"context"
	"path/filepath"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/hostd"
)

// DefaultDrives mounts what broker gives the sign-ins of, and remembers it in state.
func DefaultDrives(state string, broker func(context.Context, agentapi.DataCredentialRequest) (int, []byte, error)) *Drives {
	probes := &hostd.Probes{}
	return &Drives{ //nolint:gosec // G101: Creds is a folder
		File: filepath.Join(state, "drives.json"), Root: hostapi.DriveMount, Creds: "/run/iglu-drives", Broker: broker, Run: hostd.Exec,
		Mounts: func() ([]hostapi.Mount, error) {
			mounts, err := hostd.ReadMounts("/proc/self/mountinfo", hostapi.DriveMount)
			if err == nil {
				probes.Stale(hostd.Statfs, mounts, hostd.ProbeTimeout)
			}
			return mounts, err
		},
	}
}
