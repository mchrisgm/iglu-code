package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/api"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/keyring"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/pki"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The templates the mock Proxmox starts with, beside mockGPUTemplate: a
// container, and a Linux and a Windows virtual machine.
const (
	mockTemplate        = 9000
	mockVMTemplate      = 9100
	mockWindowsTemplate = 9300
)

// The mock template's build and enrolment key, which the mock agent enrols
// with (spec §30). Mock mode only, so not a secret.
const (
	mockBuildID  = "base-2026.12.1-mock"
	mockEnrolKey = "mock-template-enrolment-key-not-a-secret"
	// mockAgentPin stands in for the fingerprint of the mock agent's
	// certificate, which no TLS connection ever checks.
	mockAgentPin = "0000000000000000000000000000000000000000000000000000000000000000"
)

// registerMockTemplate makes the mock Proxmox's templates the "base", the
// "linux-vm" and the "gpu" template, so mock igloos can be built (spec §30).
func registerMockTemplate(ctx context.Context, pool *pgxpool.Pool) error {
	q := store.New(pool)
	if err := q.UpsertTemplate(ctx, store.UpsertTemplateParams{
		ID: "base", Version: "2026.12.1", Name: "Base", Description: "Debian with code-server, JupyterLab, RStudio Server, a browser terminal and the Iglu agent.",
		Flavour: "base", Status: "current", Vmid: mockTemplate,
		Apps: []string{"vscode", "jupyterlab", "rstudio", "terminal"}, // every Linux app, so mock mode shows them all (§30)
	}); err != nil {
		return err
	}
	if err := q.SetTemplateEnrolKey(ctx, store.SetTemplateEnrolKeyParams{
		ID: "base", Version: "2026.12.1", BuildID: mockBuildID, EnrolKeyHash: agentapi.Hash(mockEnrolKey),
	}); err != nil {
		return err
	}
	if err := setMockPackages(ctx, pool, "base"); err != nil {
		return err
	}
	// Last month's build, deprecated by its scan, so the Templates page
	// shows a version history and findings (spec §12.7).
	if err := q.UpsertTemplate(ctx, store.UpsertTemplateParams{
		ID: "base", Version: "2026.11.1", Name: "Base", Description: "Debian with code-server and the Iglu agent.",
		Flavour: "base", Status: "deprecated", Vmid: mockTemplate - 1,
		BuiltAt: pgtype.Timestamptz{Time: time.Now().AddDate(0, -1, 0), Valid: true},
	}); err != nil {
		return err
	}
	if err := q.UpsertTemplate(ctx, store.UpsertTemplateParams{
		ID: "linux-vm", Version: "2026.12.1", Name: "Linux virtual machine", Description: "Debian on a computer of its own, with Python and data tools.",
		Flavour: "linux-vm", Kind: pgtype.Text{String: igloos.KindLinuxVM, Valid: true}, Status: "current", Vmid: mockVMTemplate,
		Apps: []string{"vscode", "jupyterlab", "terminal"},
	}); err != nil {
		return err
	}
	if err := q.SetTemplateEnrolKey(ctx, store.SetTemplateEnrolKeyParams{
		ID: "linux-vm", Version: "2026.12.1", BuildID: "linux-vm-2026.12.1-mock", EnrolKeyHash: agentapi.Hash(mockEnrolKey),
	}); err != nil {
		return err
	}
	if err := q.UpsertTemplate(ctx, store.UpsertTemplateParams{
		ID: "windows-11", Version: "2026.12.1", Name: "Windows 11", Description: "Windows 11 Enterprise with VS Code, Git, Python, R and database drivers, on its desktop in the browser.",
		Flavour: "windows", Kind: pgtype.Text{String: igloos.KindWindowsVM, Valid: true}, Status: "current", Vmid: mockWindowsTemplate,
		Apps: []string{"desktop", "terminal"}, NodeLabels: []string{"windows"},
	}); err != nil {
		return err
	}
	if err := q.SetTemplateEnrolKey(ctx, store.SetTemplateEnrolKeyParams{
		ID: "windows-11", Version: "2026.12.1", BuildID: "windows-11-2026.12.1-mock", EnrolKeyHash: agentapi.Hash(mockEnrolKey),
	}); err != nil {
		return err
	}
	if err := q.UpsertTemplate(ctx, store.UpsertTemplateParams{
		ID: "gpu", Version: "2026.12.1", Name: "GPU", Description: "Debian with NVIDIA's CUDA libraries, PyTorch and JupyterLab.",
		Flavour: "gpu", Status: "current", Vmid: mockGPUTemplate, GpuDriver: mockGPUDriver,
		Apps: []string{"jupyterlab", "vscode", "terminal"},
	}); err != nil {
		return err
	}
	if err := q.SetTemplateEnrolKey(ctx, store.SetTemplateEnrolKeyParams{
		ID: "gpu", Version: "2026.12.1", BuildID: "gpu-2026.12.1-mock", EnrolKeyHash: agentapi.Hash(mockEnrolKey),
	}); err != nil {
		return err
	}
	for version, sum := range mockScans {
		raw, err := json.Marshal(sum)
		if err != nil {
			return err
		}
		if _, err := q.StoreTemplateScan(ctx, store.StoreTemplateScanParams{ID: "base", Version: version, Summary: raw}); err != nil {
			return err
		}
	}
	return nil
}

// mockScans are made-up vulnerability summaries of the mock base template.
var mockScans = map[string]igloos.ScanSummary{
	"2026.12.1": {Scanner: "trivy", Counts: map[string]int{"high": 1, "medium": 3, "low": 12}, Fixable: map[string]int{"medium": 1, "low": 2},
		Top: []igloos.CVE{
			{ID: "CVE-2026-41001", Package: "libexample1", Installed: "1.2.3-1", Severity: "high"},
			{ID: "CVE-2026-41002", Package: "libsample2", Installed: "0.9.1-4", Fixed: "0.9.1-5", Severity: "medium"},
		}},
	"2026.11.1": {Scanner: "trivy", Counts: map[string]int{"critical": 2, "high": 5, "medium": 9, "low": 20}, Fixable: map[string]int{"critical": 2, "high": 3, "medium": 4},
		Top: []igloos.CVE{
			{ID: "CVE-2026-40001", Package: "libssl-mock", Installed: "3.0.11-1", Fixed: "3.0.15-1", Severity: "critical"},
			{ID: "CVE-2026-40002", Package: "zlib-mock", Installed: "1.2.13-1", Fixed: "1.2.13-2", Severity: "critical"},
			{ID: "CVE-2026-40003", Package: "libexample1", Installed: "1.2.2-1", Fixed: "1.2.3-1", Severity: "high"},
		}},
}

// mockPackages are the made-up packages of the mock templates, and mockAdded
// what a team template has beside them.
var (
	mockPackages = igloos.Manifest{
		Dpkg: []igloos.Package{{Name: "bash", Version: "5.2.37-2+b5", Arch: "amd64"}, {Name: "git", Version: "1:2.47.3-0+deb13u1", Arch: "amd64"}, {Name: "openssl", Version: "3.5.1-1", Arch: "amd64"}},
		Pip:  []igloos.Package{{Name: "jupyterlab", Version: "4.4.5"}, {Name: "numpy", Version: "2.3.2"}, {Name: "pandas", Version: "2.3.1"}},
	}
	mockAdded = igloos.Manifest{
		Dpkg: []igloos.Package{{Name: "graphviz", Version: "2.42.4-3", Arch: "amd64"}},
		Pip:  []igloos.Package{{Name: "duckdb", Version: "1.3.2"}, {Name: "polars", Version: "1.32.0"}},
	}
)

// setMockPackages gives the current version of a mock template its packages, so
// a team template made of it has something to be compared with.
func setMockPackages(ctx context.Context, pool *pgxpool.Pool, template string) error {
	_, err := pool.Exec(ctx, `UPDATE templates SET package_manifest_json = $2 WHERE id = $1 AND status = 'current'`, template, mockPackages)
	return err
}

// mockTemplateScan is a made-up scan of a team template, with nothing in it
// that keeps one from being published straight away.
func mockTemplateScan(int) (hostapi.TemplateScan, error) {
	packages := func(lists ...[]igloos.Package) (out []hostapi.TemplatePackage) {
		for _, p := range slices.Concat(lists...) {
			out = append(out, hostapi.TemplatePackage{Name: p.Name, Version: p.Version, Arch: p.Arch})
		}
		return out
	}
	return hostapi.TemplateScan{Scanner: "trivy", Report: json.RawMessage(`{"SchemaVersion": 2, "Results": [{"Vulnerabilities": [
		{"VulnerabilityID": "CVE-2026-41001", "PkgName": "libexample1", "InstalledVersion": "1.2.3-1", "Severity": "HIGH"},
		{"VulnerabilityID": "CVE-2026-41002", "PkgName": "libsample2", "InstalledVersion": "0.9.1-4", "FixedVersion": "0.9.1-5", "Severity": "MEDIUM"},
		{"VulnerabilityID": "CVE-2026-41003", "PkgName": "graphviz", "InstalledVersion": "2.42.4-3", "Severity": "LOW"}]}]}`),
		SBOM: json.RawMessage(`{"bomFormat": "CycloneDX", "specVersion": "1.6", "components": []}`),
		Dpkg: packages(mockPackages.Dpkg, mockAdded.Dpkg), Pip: packages(mockPackages.Pip, mockAdded.Pip)}, nil
}

// mockDial reaches the mock agent, whatever the igloo. Every mock igloo
// holds one repository with changes that are not pushed, so the unsaved
// work warnings can be seen (spec §12.8).
func mockDial(netip.AddrPort, string, string) igloos.Agent {
	return agentapi.Fake{Version: "mock", Repos: []agentapi.RepoStatus{{Dir: "notes", Branch: "main", Changed: 2, Upstream: true, Files: []string{"draft.md", "ideas.md"}}}}
}

// bootMockAgents enrols every started mock igloo, as the agent in a real one
// does on first boot (spec §12.3), through the same checks.
func bootMockAgents(ctx context.Context, pool *pgxpool.Pool, svc *igloos.Service) error {
	waiting, err := store.New(pool).UnenrolledIgloos(ctx)
	if err != nil {
		return err
	}
	for _, w := range waiting {
		// A real agent knows its own build; this one reads it from its igloo, which
		// may be deleted while a drill tries its backup.
		_, err := svc.Enrol(ctx, igloos.Enrolment{
			Source: *w.Ip, MAC: w.Mac.String(), Key: mockEnrolKey, BuildID: cmp.Or(w.BuildID, mockBuildID), CertSHA256: mockAgentPin,
		})
		if err != nil && !errors.Is(err, igloos.ErrEnrolRefused) {
			return err
		}
	}
	return nil
}

// runMockAgents boots mock agents every second until ctx ends.
func runMockAgents(ctx context.Context, pool *pgxpool.Pool, svc *igloos.Service) {
	for {
		if err := bootMockAgents(ctx, pool, svc); err != nil && ctx.Err() == nil {
			slog.Error("the mock agents cannot enrol", "event", "agent.mock_enrol_failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// internalPort is the internal listener's port (spec §2, "Listeners and ports").
const internalPort = 8788

// ownAddress checks that this host is one of the servers sharing the address
// for igloos (spec §15.3): the igloos' firewalls would drop what another
// host sends them.
func ownAddress(servers []netip.Addr) error {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return err
	}
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok {
			if own, ok := netip.AddrFromSlice(ip.IP); ok && slices.Contains(servers, own.Unmap()) {
				return nil
			}
		}
	}
	return errors.New("network.iglu_server_ips holds none of this host's addresses, so igloos would refuse this server; add its address on the igloo subnet to the list first")
}

// listenInternal opens the internal listener: HTTPS with a certificate from
// Iglu's internal CA, bound to Iglu's address on the igloo subnet only, or to
// the loopback address in mock mode.
func listenInternal(ctx context.Context, pool *pgxpool.Pool, keys *keyring.Keyring, mock bool, ip netip.Addr) (net.Listener, error) {
	ca, err := pki.Load(ctx, pool, keys)
	if err != nil {
		return nil, err
	}
	if mock {
		ip = netip.MustParseAddr("127.0.0.1")
	}
	addr := netip.AddrPortFrom(ip, internalPort).String()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("the internal listener cannot open %s (network.iglu_internal_ip must be an address of this host; for one shared by several servers, set net.ipv4.ip_nonlocal_bind=1): %w", addr, err)
	}
	slog.Info("internal listener", "event", "server.internal_listening", "addr", addr)
	return tls.NewListener(ln, ca.ServerTLS(ip)), nil
}

// egressPort is the egress proxy's port (spec §7.5).
const egressPort = 3128

// listenEgress opens the egress proxy's listener on Iglu's address on the
// igloo subnet only, or on the loopback address in mock mode. It is plain
// HTTP: CONNECT carries the igloo's own TLS, which the proxy never reads.
func listenEgress(mock bool, ip netip.Addr) (net.Listener, error) {
	if mock {
		ip = netip.MustParseAddr("127.0.0.1")
	}
	addr := netip.AddrPortFrom(ip, egressPort).String()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("the egress proxy cannot open %s (network.iglu_internal_ip must be an address of this host; for one shared by several servers, set net.ipv4.ip_nonlocal_bind=1): %w", addr, err)
	}
	slog.Info("egress proxy", "event", "egress.listening", "addr", addr)
	return ln, nil
}

// connectProxmox returns the Proxmox API igloos run on, or nil while
// cluster.pve_url is empty (spec §12.1). It refuses settings that cannot work,
// including a storage that cannot hold save points; Proxmox being
// unreachable is not fatal, and shows on /readyz instead.
func connectProxmox(ctx context.Context, mock bool, secret, ca string, read func(key string, into any) error) (proxmox.API, error) {
	var (
		cfg              proxmox.Config
		storage, vmidSet string
	)
	for key, into := range map[string]any{
		"cluster.pve_url": &cfg.URL, "cluster.pve_token_id": &cfg.TokenID, "cluster.pve_verify_tls": &cfg.VerifyTLS,
		"cluster.pve_ca_file": &cfg.CAFile, "cluster.pve_storage": &storage, "cluster.pve_vmid_range": &vmidSet,
	} {
		if err := read(key, into); err != nil {
			return nil, err
		}
	}
	if _, _, err := proxmox.ParseVMIDRange(vmidSet); err != nil {
		return nil, fmt.Errorf("cluster.pve_vmid_range: %w", err)
	}
	if mock {
		fake := proxmox.NewFake(mockTemplate)
		fake.AddVMTemplate(mockVMTemplate)
		fake.AddVMTemplate(mockWindowsTemplate)
		fake.AddTemplate(mockGPUTemplate)
		fake.Delay = 300 * time.Millisecond
		fake.ShareStorage()                // as Ceph would be, so placement can use either node
		fake.AddNode("pve-mock-2", 16, 64) // a cluster for Admin → Cluster (spec §15.3)
		fake.AddBackupStorage("pbs-mock", true)
		fake.AddBackupStorage("pbs-archive", true)
		fake.AddBackupStorage("exports-mock", true)
		// A file from another site, for Admin → Exports (spec §25.3).
		fake.BackUp(mockTemplate, "exports-mock", time.Now().Add(-26*time.Hour))
		return fake, nil
	}
	if cfg.URL == "" {
		slog.Warn("Proxmox is not connected (cluster.pve_url is empty), so no igloo can be created yet.", "event", "proxmox.not_connected")
		return nil, nil
	}
	cfg.Secret, cfg.CA = secret, ca
	if cfg.Secret == "" {
		return nil, errors.New("cluster.pve_url is set but IGLU_PVE_TOKEN_SECRET is not (the secret of the Proxmox API token)")
	}
	if storage == "" {
		return nil, errors.New("cluster.pve_url is set but cluster.pve_storage is not (the storage igloo disks go on)")
	}
	client, err := proxmox.New(cfg)
	if err != nil {
		return nil, err
	}
	if err := proxmox.CheckStorage(ctx, client, storage); err != nil {
		var pe *proxmox.Error
		if errors.As(err, &pe) {
			slog.Error("cannot check the igloo storage now; Iglu will report Proxmox as not ready", "event", "proxmox.storage_check_failed", "error", err.Error())
			return client, nil
		}
		return nil, fmt.Errorf("cluster.pve_storage: %w", err)
	}
	return client, nil
}

// proxmoxReady checks that Proxmox answers, at most once every 30 seconds
// (spec §19.1).
func proxmoxReady(pve proxmox.API) api.Check {
	return cached(30*time.Second, func(ctx context.Context) error {
		_, err := pve.Resources(ctx, "node")
		return err
	})
}

// cached runs check at most once per ttl and repeats its answer in between.
func cached(ttl time.Duration, check api.Check) api.Check {
	var (
		mu   sync.Mutex
		at   time.Time
		last error
	)
	return func(ctx context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		if !at.IsZero() && time.Since(at) < ttl {
			return last
		}
		last, at = check(ctx), time.Now()
		return last
	}
}

// recoverIgloos runs the startup recovery pass (spec §12.1). Proxmox being
// down only delays it: it is tried again every minute until it succeeds.
func recoverIgloos(ctx context.Context, svc *igloos.Service) {
	for {
		r, err := svc.Recover(ctx)
		if err == nil {
			slog.Info("igloo recovery done", "event", "recovery.done", "orphans", len(r.Orphans), "missing", len(r.Missing), "stuck", len(r.Stuck))
			return
		}
		slog.Error("igloo recovery failed; trying again in a minute", "event", "recovery.failed", "error", err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// loadNetwork reads the igloo network settings and checks they fit together
// (spec §7.1). Iglu refuses to start with Proxmox connected and a network
// that cannot isolate igloos.
func loadNetwork(read func(key string, into any) error) (network.Config, error) {
	var cfg network.Config
	var subnet, gateway, internal, dns string
	for key, into := range map[string]*string{
		"network.igloo_subnet": &subnet, "network.igloo_bridge": &cfg.Bridge, "network.igloo_gateway": &gateway,
		"network.iglu_internal_ip": &internal, "network.igloo_dns": &dns,
	} {
		if err := read(key, into); err != nil {
			return cfg, err
		}
	}
	var errs []error
	parse := func(key, text string, into *netip.Addr) {
		a, err := netip.ParseAddr(text)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", key, err))
		}
		*into = a
	}
	p, err := netip.ParsePrefix(subnet)
	if err != nil {
		errs = append(errs, fmt.Errorf("network.igloo_subnet: %w", err))
	}
	cfg.Subnet = p
	if err := read("network.iglu_server_ips", &cfg.Servers); err != nil {
		return cfg, err
	}
	parse("network.igloo_gateway", gateway, &cfg.Gateway)
	parse("network.iglu_internal_ip", internal, &cfg.Internal)
	parse("network.igloo_dns", dns, &cfg.DNS)
	if len(errs) == 0 {
		errs = append(errs, cfg.Validate())
	}
	return cfg, errors.Join(errs...)
}
