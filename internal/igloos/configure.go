package igloos

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Agent is what Iglu asks of an igloo's agent (spec §12.4).
type Agent interface {
	Status(ctx context.Context) (agentapi.Status, error)
}

// Dialer reaches the agent at addr, trusting the certificate with the
// fingerprint pin and presenting the control token.
type Dialer func(addr netip.AddrPort, pin, control string) Agent

// DialAgent reaches a real agent over pinned TLS.
func DialAgent(addr netip.AddrPort, pin, control string) Agent {
	return agentapi.NewClient(addr, pin, control)
}

// configure is an enrolled igloo's first configure (spec §12.2 step 7): it
// checks the agent answers through its pinned certificate, records the
// agent's version, takes the base snapshot and marks the igloo running.
// shortcut: nothing is pushed to the agent yet; settings (apply-config) come
// in row 14e2, and registries, secrets, data, sites, settings sync and repos
// with their own features (§9, §12.10, §8.6, §24, §26, §11.1), each adding a
// step here before the snapshot. With no repos there is no cloning status.
func (b *build) configure(ctx context.Context, row store.ClaimEnrolledIglooRow) error {
	svc, pve := b.p.svc, b.p.svc.pve
	q := store.New(svc.pool)
	if row.Ip == nil || !row.Vmid.Valid || row.Node == "" || row.AgentControlSealed == nil {
		return errors.New("the igloo's record is missing its address, container or agent credentials")
	}
	control, err := svc.keys.Open(row.AgentControlSealed, controlContext(row.ID))
	if err != nil {
		return fmt.Errorf("the agent's control token cannot be opened with IGLU_ENC_KEYS: %w", err)
	}
	agent := b.p.Dial(netip.AddrPortFrom(*row.Ip, agentapi.Port), row.AgentCertFingerprint, string(control))

	err = b.do(ctx, "agent", "Checking the agent", func() error {
		var st agentapi.Status
		var err error
		for deadline := time.Now().Add(b.p.agentWait); ; {
			if st, err = agent.Status(ctx); err == nil {
				break
			}
			if time.Now().After(deadline) {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(b.p.retry):
			}
		}
		return q.SetIglooAgentVersion(ctx, store.SetIglooAgentVersionParams{ID: row.ID, AgentVersion: st.Version})
	})
	if err != nil {
		return err
	}

	vmid := int(row.Vmid.Int32)
	err = b.do(ctx, "snapshot", "Taking the base snapshot", func() error {
		upid, err := pve.Snapshot(ctx, row.Node, vmid, "base", "Iglu: the igloo as first configured, for Reset")
		if err != nil {
			return err
		}
		return pve.Wait(ctx, upid)
	})
	if err != nil {
		return err
	}
	return b.move(ctx, "running")
}
