package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// served says whether the agent serves a site in this state: not one its
// owner paused, an admin suspended or that has ended, and never a snapshot,
// which the edge serves itself.
func served(s store.Site) bool {
	return s.Type != "static_snapshot" && !slices.Contains([]string{"paused", "suspended", "expired", "revoked"}, s.State)
}

// sitesRequest is what the igloo's sites ask of its agent.
func sitesRequest(sites []store.Site) agentapi.SitesRequest {
	req := agentapi.SitesRequest{Sites: []agentapi.SiteSpec{}}
	for _, s := range sites {
		if !served(s) {
			continue
		}
		spec := agentapi.SiteSpec{ID: s.ID.String(), Type: s.Type, Port: int(s.Port.Int32), Relay: int(s.RelayPort.Int32),
			Static: int(s.StaticPort.Int32), Folder: s.Folder.String}
		if s.Type == "static_live" {
			spec.NoFallback = !s.SpaFallback
			if s.IndexFile != "index.html" { // the agent's own default; an older agent knows no other
				spec.Index = s.IndexFile
			}
		}
		if len(s.ProcessJson) > 0 && string(s.ProcessJson) != "null" {
			spec.Process = &agentapi.SiteProcess{}
			_ = json.Unmarshal(s.ProcessJson, spec.Process) // written by the hosting package
		}
		req.Sites = append(req.Sites, spec)
	}
	return req
}

// applySites has the agent serve the igloo's sites (spec §24.1, §24.2).
// Whether each answers is the edge's health check's to say (§24.6). A list the
// agent refuses keeps neither the igloo from starting nor the rest of its
// settings from being applied; the reconciler sends it again.
func (s *Service) applySites(ctx context.Context, id pgtype.UUID, agent Agent) error {
	sites, err := store.New(s.pool).SitesOfIgloo(ctx, id)
	if err != nil {
		return err
	}
	// An older agent for Windows serves no sites.
	if _, err := agent.ApplySites(ctx, sitesRequest(sites)); err != nil && (len(sites) > 0 || !tooOld(err)) {
		slog.WarnContext(ctx, "the hosted sites were not applied", "event", "igloo.sites_failed", "igloo_id", id.String(), "error", err.Error())
	}
	return nil
}

// ListeningPorts asks a running igloo's agent which ports something listens
// on, for the Hosting tab's detected servers (spec §24.2).
func (s *Service) ListeningPorts(ctx context.Context, ig Igloo) (agentapi.Ports, error) {
	if ig.Status != "running" {
		return agentapi.Ports{}, ErrNotRunning
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return agentapi.Ports{}, err
	}
	return agent.ListeningPorts(ctx)
}

// firewall is the igloo's firewall: the baseline, an IN rule from Iglu to
// each relay and static port of a site its agent serves (spec §24.1), and one
// to its SSH server when a local editor may connect (spec §26.3). A Windows
// igloo has its remote desktop too.
func (s *Service) firewall(ctx context.Context, cfg network.Config, id pgtype.UUID, kind string, settings []byte) ([]proxmox.Rule, error) {
	sites, err := store.New(s.pool).SitesOfIgloo(ctx, id)
	if err != nil {
		return nil, err
	}
	var ports []int
	for _, site := range sites {
		if served(site) {
			ports = append(ports, int(site.RelayPort.Int32+site.StaticPort.Int32))
		}
	}
	rules := append(network.Baseline(cfg, id), network.Sites(cfg, id, ports)...)
	if kind == KindWindowsVM {
		rules = append(rules, network.Desktop(cfg, id))
		kms, err := s.activationServer()
		if err == nil && kms != "" {
			var to netip.Addr
			if to, err = netip.ParseAddr(kms); err == nil {
				rules = append(rules, network.Activation(id, to))
			}
		}
		if err != nil {
			return nil, err
		}
	}
	ssh, err := LocalEditor(settings)
	if err != nil {
		return nil, err
	}
	if ssh {
		rules = append(rules, network.SSH(cfg, id))
	}
	return rules, nil
}

// LocalEditor says whether an igloo's settings let its owner connect an
// editor on their own computer (spec §26.3).
func LocalEditor(settings []byte) (bool, error) {
	var v struct {
		LocalIDE string `json:"sync.local_ide"`
	}
	if err := json.Unmarshal(settings, &v); err != nil {
		return false, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	return v.LocalIDE == "ssh_gateway", nil
}

// SnapshotFolder asks a running igloo's agent for a copy of a folder to
// publish (spec §24.2). The caller closes the stream.
func (s *Service) SnapshotFolder(ctx context.Context, ig Igloo, req agentapi.SnapshotRequest) (io.ReadCloser, error) {
	if ig.Status != "running" {
		return nil, ErrNotRunning
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return nil, err
	}
	return agent.SnapshotFolder(ctx, req)
}

// WorkFiles lists a folder of a running igloo's work folder for the
// Downloads panel (spec §16.2).
func (s *Service) WorkFiles(ctx context.Context, ig Igloo, path string) (agentapi.Listing, error) {
	if ig.Status != "running" {
		return agentapi.Listing{}, ErrNotRunning
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return agentapi.Listing{}, err
	}
	return agent.WorkFiles(ctx, path)
}

// StageFiles streams files of a running igloo's work folder as a tar, for a
// download request (spec §16.2). The caller closes it.
func (s *Service) StageFiles(ctx context.Context, ig Igloo, paths []string, maxBytes int64) (io.ReadCloser, error) {
	if ig.Status != "running" {
		return nil, ErrNotRunning
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return nil, err
	}
	return agent.StageFiles(ctx, agentapi.StageRequest{Paths: paths, MaxBytes: maxBytes})
}

// WorkArchive streams a running igloo's whole work folder as a tar, without
// the folders of these names, for an export (spec §25.3). size is that of
// its files. The caller closes the stream.
func (s *Service) WorkArchive(ctx context.Context, ig Igloo, without ...string) (stream io.ReadCloser, size int64, err error) {
	if ig.Status != "running" {
		return nil, 0, ErrNotRunning
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return nil, 0, err
	}
	return agent.WorkArchive(ctx, without...)
}
