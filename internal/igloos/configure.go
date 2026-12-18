package igloos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	ApplyConfig(ctx context.Context, cfg agentapi.Config) (agentapi.Applied, error)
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
// shortcut: only the agent configuration is pushed; registries, secrets,
// data, sites, settings sync and repos come with their own features (§9,
// §12.10, §8.6, §24, §26, §11.1), each adding a step here before the
// snapshot. With no repos there is no cloning status.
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

	err = b.do(ctx, "settings", "Applying the igloo's settings", func() error {
		cfg, err := agentConfig(row.SettingsJson)
		if err != nil {
			return err
		}
		if _, err := agent.ApplyConfig(ctx, cfg); err != nil {
			return err
		}
		return q.SetIglooSettingsHash(ctx, store.SetIglooSettingsHashParams{ID: row.ID, SettingsHash: ConfigHash(cfg)})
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

// agentConfig is what the igloo's settings ask of its agent (spec §12.4).
// Downloads stay off in code-server unless they are fully on: with approval
// the only way out is Iglu's Downloads panel (§16).
func agentConfig(settings []byte) (agentapi.Config, error) {
	var v struct {
		Download string `json:"features.file_download"`
		Upload   string `json:"features.file_upload"`
		Sudo     bool   `json:"features.sudo"`
	}
	if err := json.Unmarshal(settings, &v); err != nil {
		return agentapi.Config{}, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	return agentapi.Config{FileDownloads: v.Download == "on", FileUploads: v.Upload == "on", Sudo: v.Sudo}, nil
}

// ConfigHash identifies an agent configuration, so drift shows as a
// different hash.
func ConfigHash(cfg agentapi.Config) string {
	raw, _ := json.Marshal(cfg) // a struct of bools always marshals
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
