package igloos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/aiproviders"
	"github.com/mchrisgm/iglu-code/internal/egress"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/packages"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Agent is what Iglu asks of an igloo's agent (spec §12.4).
type Agent interface {
	Status(ctx context.Context) (agentapi.Status, error)
	ApplyConfig(ctx context.Context, cfg agentapi.Config) (agentapi.Applied, error)
	// Sync flushes the igloo's disks, before a stop or a snapshot.
	Sync(ctx context.Context) error
	Clone(ctx context.Context, req agentapi.CloneRequest) (agentapi.Cloned, error)
	CloneProgress(ctx context.Context, dir string) (int, error)
	// UpdatePR brings a pull request's clone to its newest commit (spec §11.2).
	UpdatePR(ctx context.Context, req agentapi.PRUpdate) (agentapi.Cloned, error)
	InitRepo(ctx context.Context, req agentapi.InitRepoRequest) error
	ApplySecrets(ctx context.Context, s agentapi.Secrets) error
	// ApplyData writes the attached data sources' connection files (spec §8.6).
	ApplyData(ctx context.Context, d agentapi.Data) error
	TestData(ctx context.Context, slug string) (agentapi.DataTest, error)
	DiskUsage(ctx context.Context) (agentapi.DiskUsage, error)
	LogStream(ctx context.Context, unit string, since time.Time, follow bool, fn func(agentapi.LogLine) error) error
	// Patch runs the security upgrade (spec §12.7).
	Patch(ctx context.Context) (agentapi.Patched, error)
	// WorkArchive and RestoreWork carry the work folder for "Move to new
	// template" (spec §12.7).
	WorkArchive(ctx context.Context, without ...string) (io.ReadCloser, int64, error)
	RestoreWork(ctx context.Context, tar io.Reader) (agentapi.Restored, error)
	// ApplyRuntimes installs language versions from the runtime store
	// (spec §12.22).
	ApplyRuntimes(ctx context.Context, req agentapi.RuntimesRequest) (agentapi.RuntimesApplied, error)
	// ApplyApps runs the igloo's workspace apps (spec §12.15).
	ApplyApps(ctx context.Context, req agentapi.AppsRequest) (agentapi.AppsApplied, error)
	// SetEditor tells the editor extensions about the igloo (spec §12.20).
	SetEditor(ctx context.Context, info agentapi.EditorInfo) error
	// SetCollab says who works in the igloo beside its owner (spec §12.19, §20).
	SetCollab(ctx context.Context, req agentapi.Collab) error
	// ApplyHooks writes the firm's code-quality checks (spec §12.21).
	ApplyHooks(ctx context.Context, req agentapi.HooksRequest) error
	// Pins reads every repository's pins again (spec §12.22).
	Pins(ctx context.Context) (agentapi.Pins, error)
	StatsStream(ctx context.Context, fn func(agentapi.StatsSample) error) error
	Processes(ctx context.Context) (agentapi.Processes, error)
	// GPU says how busy the igloo's graphics cards are (spec §12.17).
	GPU(ctx context.Context) (agentapi.GPU, error)
	// Update has the agent become a newer one of itself (spec §15.4).
	Update(ctx context.Context, u agentapi.Update) error
	// Rotate gives the agent a new agent token and control token (§12.3).
	Rotate(ctx context.Context, creds agentapi.Credentials) error
	// Files and File read the dev user's home for the viewer (§15.2).
	Files(ctx context.Context, path string) (agentapi.Listing, error)
	WorkFiles(ctx context.Context, path string) (agentapi.Listing, error)
	StageFiles(ctx context.Context, req agentapi.StageRequest) (io.ReadCloser, error)
	File(ctx context.Context, path string) (agentapi.FileContent, error)
	// SharedFiles, SharedFile and SharedLog read the work folder for people
	// it is shared with and for support staff (spec §12.14, §20).
	SharedFiles(ctx context.Context, path string) (agentapi.Listing, error)
	SharedFile(ctx context.Context, path string) (agentapi.FileContent, error)
	SharedLog(ctx context.Context, dir string) (agentapi.Log, error)
	// ListeningPorts and ApplySites serve hosted sites (spec §24.1, §24.2).
	ListeningPorts(ctx context.Context) (agentapi.Ports, error)
	ApplySites(ctx context.Context, req agentapi.SitesRequest) (agentapi.SitesApplied, error)
	SnapshotFolder(ctx context.Context, req agentapi.SnapshotRequest) (io.ReadCloser, error)
	// Tunnel connects to a port on the igloo's loopback (spec §24.7).
	Tunnel(ctx context.Context, port int) (agentapi.Stream, error)
	PersonConn(ctx context.Context, person, app string) (agentapi.Stream, error)
	// SSHSession lets one key sign in to the igloo's SSH server (spec §26.3).
	SSHSession(ctx context.Context, req agentapi.SSHSession) (agentapi.SSHReady, error)
	// ExportSettings, ImportSettings and InstallExtension carry the person's
	// editor settings (spec §26.1), ApplyDotfiles their dotfiles (§26.2).
	ExportSettings(ctx context.Context) (agentapi.EditorSettings, error)
	ImportSettings(ctx context.Context, files map[string]string) error
	InstallExtension(ctx context.Context, id string) (agentapi.ExtensionInstalled, error)
	ApplyDotfiles(ctx context.Context, req agentapi.DotfilesRequest) (agentapi.DotfilesResult, error)
	// StartJob, CancelJob, FreezeJobs and JobLog run jobs (spec §23.3).
	StartJob(ctx context.Context, j agentapi.JobStart) error
	CancelJob(ctx context.Context, run string) error
	FreezeJobs(ctx context.Context) error
	JobLog(ctx context.Context, run string) ([]byte, error)
	// StartCommand, CommandState, StopCommand and ChangeFile are for an
	// assistant that works as the igloo's owner (extension spec §53).
	StartCommand(ctx context.Context, j agentapi.JobStart) error
	CommandState(ctx context.Context, id string, from int64) (agentapi.CommandState, error)
	StopCommand(ctx context.Context, id string) error
	ChangeFile(ctx context.Context, c agentapi.FileChange) (agentapi.FileChanged, error)
	// Sanitise takes what is personal out of a copy of an igloo, to make a
	// team template of it (spec §12.16).
	Sanitise(ctx context.Context, req agentapi.SanitiseRequest) (agentapi.SanitiseReport, error)
	// SetDesktop gives the user of a Windows igloo a new password (spec §12.18).
	SetDesktop(ctx context.Context, d agentapi.Desktop) (agentapi.DesktopReady, error)
	// RunSetup starts a setup step of a cloned repository (spec §11.1).
	RunSetup(ctx context.Context, s agentapi.SetupStep) error
}

// Dialer reaches the agent at addr, trusting the certificate with the
// fingerprint pin and presenting the control token.
type Dialer func(addr netip.AddrPort, pin, control string) Agent

// DialAgent reaches a real agent over pinned TLS.
func DialAgent(addr netip.AddrPort, pin, control string) Agent {
	return agentapi.NewClient(addr, pin, control).Wrap(metrics.Count(metrics.Agent))
}

// configure is an enrolled igloo's first configure (spec §12.2 step 7): it
// checks the agent answers through its pinned certificate, records the
// agent's version, takes the base snapshot and marks the igloo running.
// The chosen repositories are cloned after the snapshot, in status cloning.
// Registries, secrets, data and sites reach the igloo from the reconcile loop,
// the owner's extensions and dotfiles from TendPersonal, and the repository's
// setup steps run once the igloo does (TendSetup).
func (b *build) configure(ctx context.Context, row store.ClaimEnrolledIglooRow) error {
	svc, pve := b.p.svc, b.p.svc.pve
	if !row.Vmid.Valid || row.Node == "" {
		return errors.New("the igloo's record is missing its container")
	}
	var agent Agent
	err := b.do(ctx, "agent", "Checking the agent", func() error {
		ig, a, err := svc.awaitAgent(ctx, row.ID)
		agent = a
		return svc.stopExposed(ctx, ig, err)
	})
	if err != nil {
		return err
	}

	if row.WorkspaceKind == KindWindowsVM {
		err = b.do(ctx, "desktop", "Preparing the desktop", func() error {
			return svc.setDesktop(ctx, row.ID, agent)
		})
		if err != nil {
			return err
		}
	}
	// Before the editor starts with the igloo's settings (spec §26.1).
	if err := svc.bringSettings(ctx, row, agent); err != nil {
		return err
	}
	err = b.do(ctx, "settings", "Applying the igloo's settings", func() error {
		return svc.applyConfig(ctx, row.ID, row.OwnerID, row.WorkspaceKind, agent, row.SettingsJson)
	})
	if err != nil {
		return err
	}
	err = b.do(ctx, "apps", "Starting the workspace apps", func() error {
		return svc.applyApps(ctx, row.ID, agent, row.SettingsJson, true, agentapi.Status{})
	})
	if err != nil {
		return err
	}
	err = b.do(ctx, "secrets", "Delivering secrets", func() error {
		return svc.applySecrets(ctx, row.ID, row.OwnerID, agent, row.SettingsJson)
	})
	if err != nil {
		return err
	}

	// Before the base snapshot, so Reset keeps the languages.
	var chosen map[string]runtimes.Choice
	if err := json.Unmarshal(row.RuntimesJson, &chosen); err != nil {
		return fmt.Errorf("the igloo's language versions cannot be read: %w", err)
	}
	if len(chosen) > 0 {
		err = b.do(ctx, "runtimes", "Installing languages", func() error {
			return svc.applyRuntimes(ctx, row.ID, row.WorkspaceKind, agent, chosen)
		})
		if err != nil {
			return err
		}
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
	var refs []RepoRef
	if err := json.Unmarshal(row.RepoRefsJson, &refs); err != nil {
		return fmt.Errorf("the igloo's repositories cannot be read: %w", err)
	}
	switch {
	case row.RestoreFrom.Valid || row.DuplicateFrom != nil:
		// A restored backup or a copied disk already holds the work folder and
		// its repositories.
	case row.MovedFrom.Valid:
		// The repositories come with the work folder, so none is cloned.
		err = b.do(ctx, "move", "Copying your work folder", func() error {
			return svc.moveWork(ctx, row.ID, row.OwnerID, row.Name, row.MovedFrom, agent, func(detail string) error {
				return store.New(svc.pool).SetIglooDetail(ctx, store.SetIglooDetailParams{ID: row.ID, Status: b.status, Detail: detail})
			})
		})
		if err != nil {
			return err
		}
	case len(refs) > 0:
		if err := b.move(ctx, "cloning"); err != nil {
			return err
		}
		err = b.do(ctx, "clone", "Cloning the repositories", func() error {
			for _, ref := range refs {
				// Each repository restarts the stuck timer.
				if err := store.New(svc.pool).SetIglooDetail(ctx, store.SetIglooDetailParams{ID: row.ID, Status: b.status, Detail: "Cloning the repositories"}); err != nil {
					return err
				}
				if err := svc.cloneInto(ctx, row.ID, row.OwnerID, agent, ref); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if err := svc.noteWork(ctx, row.ID, WorkUnknown); err != nil {
		return err
	}
	if err := b.move(ctx, "running"); err != nil {
		return err
	}
	svc.wakeSetup()
	// After running, so the credential broker serves the push (spec §10.1).
	return svc.initStarter(ctx, row.ID, row.OwnerID, agent)
}

var errNoLanguages = errors.New("the igloo's template is too old for language versions; an admin must build the Windows template again")

// installLanguages has the agent install language versions. A Windows template from
// before the catalogue has no mise, and its agent no such route.
func installLanguages(ctx context.Context, agent Agent, req agentapi.RuntimesRequest) (agentapi.RuntimesApplied, error) {
	got, err := agent.ApplyRuntimes(ctx, req)
	if tooOld(err) {
		err = errNoLanguages
	}
	return got, err
}

// applyRuntimes installs the chosen versions, each the default of its
// language, and records them (spec §12.22). A version blocked or withdrawn
// since it was chosen is left out, and logged.
func (s *Service) applyRuntimes(ctx context.Context, id pgtype.UUID, kind string, agent Agent, chosen map[string]runtimes.Choice) error {
	q := store.New(s.pool)
	all, err := q.InstallableRuntimes(ctx, kind == KindWindowsVM)
	if err != nil {
		return err
	}
	req := agentapi.RuntimesRequest{Runtimes: []agentapi.Runtime{}, Defaults: map[string]string{}}
	for lang, c := range chosen {
		i := slices.IndexFunc(all, func(r store.InstallableRuntimesRow) bool { return r.Lang == lang && r.Version == c.Version })
		if i < 0 {
			slog.WarnContext(ctx, "a chosen language version is no longer offered", "event", "runtime.skipped", "igloo_id", id.String(), "lang", lang, "version", c.Version)
			continue
		}
		req.Runtimes = append(req.Runtimes, agentapi.Runtime{Lang: lang, Version: c.Version, SHA256: all[i].Sha256})
		req.Defaults[lang] = c.Version
	}
	if len(req.Runtimes) == 0 {
		return nil
	}
	got, err := installLanguages(ctx, agent, req)
	if err != nil {
		return err
	}
	if len(got.NoKernel) > 0 {
		slog.WarnContext(ctx, "some language versions have no Jupyter kernel", "event", "runtime.no_kernel", "igloo_id", id.String(), "runtimes", got.NoKernel)
	}
	for _, r := range req.Runtimes {
		err := q.RecordIglooRuntime(ctx, store.RecordIglooRuntimeParams{IglooID: id, Lang: r.Lang, Version: r.Version, Source: chosen[r.Lang].Source})
		if err != nil {
			return err
		}
	}
	return nil
}

// applyConfig pushes the configuration the igloo's settings call for to its
// agent and records its hash, which the reconcile loop compares.
func (s *Service) applyConfig(ctx context.Context, id, owner pgtype.UUID, kind string, agent Agent, settings []byte) error {
	cfg, err := s.agentConfig(ctx, id, owner, kind, settings)
	if err != nil {
		return err
	}
	if _, err := agent.ApplyConfig(ctx, cfg); err != nil {
		return err
	}
	return store.New(s.pool).SetIglooSettingsHash(ctx, store.SetIglooSettingsHashParams{ID: id, SettingsHash: ConfigHash(cfg)})
}

// agentConfig is what the igloo's settings ask of its agent (spec §12.4).
// Downloads stay off in code-server unless they are fully on: with approval
// the only way out is Iglu's Downloads panel (§16). Every igloo goes out
// through the egress proxy on Iglu's igloo-facing address (§7.5). Whether
// package settings are locked and public registries allowed are the
// owner's entitlements, not igloo settings.
func (s *Service) agentConfig(ctx context.Context, id, owner pgtype.UUID, kind string, settings []byte) (agentapi.Config, error) {
	var v struct {
		Download string   `json:"features.file_download"`
		Upload   string   `json:"features.file_upload"`
		Sudo     bool     `json:"features.sudo"`
		Profiles []string `json:"packages.package_profiles"`
		// Which editor extensions may be installed (§12.11).
		Extensions string   `json:"features.extensions"`
		Allowlist  []string `json:"features.extension_allowlist"`
		AI         []string `json:"ai.ai_providers"`
	}
	if err := json.Unmarshal(settings, &v); err != nil {
		return agentapi.Config{}, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	ssh, err := LocalEditor(settings)
	if err != nil {
		return agentapi.Config{}, err
	}
	var locked, public bool
	var entitledAI []string
	audited, err := s.CommandAudit(ctx, store.Igloo{OwnerID: owner, WorkspaceKind: kind, SettingsJson: settings})
	if err != nil {
		return agentapi.Config{}, err
	}
	if s.Entitlements != nil {
		ents, err := s.Entitlements.For(ctx, owner.String())
		if err != nil {
			return agentapi.Config{}, err
		}
		for key, into := range map[string]any{"packages.package_config_locked": &locked, "packages.allow_public_registries": &public, "ai.ai_providers": &entitledAI} {
			if f, ok := ents[key]; ok {
				if err := json.Unmarshal(f.Value, into); err != nil {
					return agentapi.Config{}, fmt.Errorf("%s: %w", key, err)
				}
			}
		}
	}
	// code-server's own download goes over its WebSocket, where Iglu cannot hold
	// a file to the size, type and scan rules that apply even when downloads are
	// on (spec §16.1). So FileDownloads stays off and the Downloads panel serves
	// every level.
	cfg := agentapi.Config{FileUploads: v.Upload == "on", Sudo: v.Sudo, Packages: []agentapi.PackageFile{}, PackagesLocked: locked, SSH: ssh, CommandAudit: audited}
	if s.Settings != nil {
		if err := s.Settings.Decode("audit.command_redaction", &cfg.CommandRedaction); err != nil {
			return cfg, fmt.Errorf("audit.command_redaction: %w", err)
		}
		if slices.Equal(cfg.CommandRedaction, agentapi.DefaultRedaction) {
			cfg.CommandRedaction = nil // the agent has these
		}
	}
	setup, err := s.SetupOf(ctx, id)
	if err != nil {
		return cfg, err
	}
	if setup != nil {
		cfg.Env = setup.Config.Env
	}
	if cfg.ExtensionsAllowed, err = s.extensionsAllowed(ctx, v.Extensions, v.Allowlist, v.AI, entitledAI); err != nil {
		return cfg, err
	}
	if len(v.Profiles) > 0 {
		files, err := s.packageFiles(ctx, v.Profiles)
		if err != nil {
			return cfg, err
		}
		for _, f := range files {
			cfg.Packages = append(cfg.Packages, agentapi.PackageFile{Path: f.Path, Content: f.Content, Link: f.Link})
			cfg.AptDefaultsOff = cfg.AptDefaultsOff || (f.Path == "/etc/apt/sources.list.d/iglu.sources" && !public)
		}
	}
	if s.Data != nil {
		if err := s.addDataCAs(ctx, id.String(), &cfg); err != nil {
			return cfg, err
		}
	}
	if s.Internal.IsValid() {
		cfg.Proxy = "http://" + netip.AddrPortFrom(s.Internal, 3128).String()
		direct := []string{"localhost", "127.0.0.1", "::1", s.Internal.String()}
		if s.Data != nil {
			hosts, err := s.Data.Checker.Direct(ctx, id.String())
			if err != nil {
				return cfg, err
			}
			direct = append(direct, hosts...)
		}
		cfg.NoProxy = strings.Join(direct, ",")
	}
	return cfg, nil
}

// CommandAudit says whether the commands typed in ig's terminals are recorded
// (spec §12.13).
func (s *Service) CommandAudit(ctx context.Context, ig store.Igloo) (bool, error) {
	if ig.WorkspaceKind == KindWindowsVM {
		return s.SessionRecording(ctx, ig)
	}
	return s.audited(ctx, ig, "audit.command_audit", "commands")
}

// SessionRecording says whether the desktop sessions of ig are recorded (spec
// §12.18). Commands can be typed on a desktop too, and a terminal opens what a
// desktop does, so asking for either record of a Windows igloo is asking for both.
func (s *Service) SessionRecording(ctx context.Context, ig store.Igloo) (bool, error) {
	on, err := s.audited(ctx, ig, "audit.session_recording", "on")
	if on || err != nil {
		return on, err
	}
	return s.audited(ctx, ig, "audit.command_audit", "commands")
}

// audited says whether ig's own setting has an audit field at value, or its
// owner's policies require that now.
func (s *Service) audited(ctx context.Context, ig store.Igloo, field, value string) (bool, error) {
	var own map[string]json.RawMessage
	if err := json.Unmarshal(ig.SettingsJson, &own); err != nil {
		return false, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	held := []json.RawMessage{own[field]}
	if s.Entitlements != nil {
		ents, err := s.Entitlements.For(ctx, ig.OwnerID.String())
		if err != nil {
			return false, err
		}
		held = append(held, ents[field].Value)
	}
	for _, raw := range held {
		var v string
		if len(raw) == 0 {
			continue
		}
		if err := json.Unmarshal(raw, &v); err != nil {
			return false, fmt.Errorf("%s: %w", field, err)
		}
		if v == value {
			return true, nil
		}
	}
	return false, nil
}

// extensionsAllowed is the igloo's extensions.allowed (spec §12.11): mode is
// features.extensions, allowlist the policy's ids. The AI providers the igloo
// reaches add their extensions to the allowlist; every other provider's stay
// out, even where any extension may be installed. nil means no limit.
func (s *Service) extensionsAllowed(ctx context.Context, mode string, allowlist, chosen, entitled []string) (map[string]bool, error) {
	out := map[string]bool{}
	if mode != "allowlist" && mode != "marketplace" {
		return out, nil // none: only what the template came with
	}
	all, err := aiproviders.New(s.pool).List(ctx)
	if err != nil {
		return nil, err
	}
	only := false
	if s.Settings != nil {
		if only, err = egress.GatewayOnly(s.Settings); err != nil {
			return nil, err
		}
	}
	if mode == "allowlist" {
		for _, id := range allowlist {
			out[strings.ToLower(strings.TrimSpace(id))] = true
		}
	}
	for _, id := range aiproviders.Extensions(all) {
		out[id] = false
	}
	for _, id := range aiproviders.Extensions(aiproviders.Reachable(all, chosen, entitled, only)) {
		out[id] = true
	}
	if mode == "marketplace" {
		if len(out) == 0 {
			return nil, nil
		}
		out["*"] = true
	}
	return out, nil
}

// MayInstall says which editor extensions an igloo with these settings may
// install, for what a repository asks for.
func (s *Service) MayInstall(ctx context.Context, mode string, allowlist, chosen, entitled []string) (func(id string) bool, error) {
	rule, err := s.extensionsAllowed(ctx, mode, allowlist, chosen, entitled)
	return func(id string) bool { return extensionAllowed(rule, id) }, err
}

// addDataCAs adds the CA certificates of the attached data sources that no
// package profile already brings.
func (s *Service) addDataCAs(ctx context.Context, iglooID string, cfg *agentapi.Config) error {
	ids, err := s.Data.Checker.CABundles(ctx, iglooID)
	if err != nil || len(ids) == 0 {
		return err
	}
	bundles, err := packages.NewCABundles(s.pool).List(ctx)
	if err != nil {
		return err
	}
	for _, f := range packages.CertificateFiles(ids, bundles) {
		if !slices.ContainsFunc(cfg.Packages, func(p agentapi.PackageFile) bool { return p.Path == f.Path }) {
			cfg.Packages = append(cfg.Packages, agentapi.PackageFile{Path: f.Path, Content: f.Content})
		}
	}
	return nil
}

// packageFiles are the files the named profiles write (spec §9.3).
func (s *Service) packageFiles(ctx context.Context, ids []string) ([]packages.File, error) {
	profiles, regs, err := s.packageSources(ctx, ids)
	if err != nil {
		return nil, err
	}
	bundles, err := packages.NewCABundles(s.pool).List(ctx)
	if err != nil {
		return nil, err
	}
	return packages.Generate(profiles, regs, bundles), nil
}

// packageSources are the named profiles, a profile that is gone left out,
// and the registries they may name.
// shortcut: read per igloo on each reconcile pass; cache the catalogue
// once per pass if the number of igloos makes this show.
func (s *Service) packageSources(ctx context.Context, ids []string) ([]packages.Profile, []packages.Registry, error) {
	var profiles []packages.Profile
	for _, id := range ids {
		p, err := packages.NewProfiles(s.pool).Get(ctx, id)
		var problem *packages.Problem
		if errors.As(err, &problem) && problem.Code == "not_found" {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		profiles = append(profiles, p)
	}
	if len(profiles) == 0 {
		return nil, nil, nil
	}
	regs, err := packages.NewRegistries(s.pool).List(ctx)
	return profiles, regs, err
}

// ConfigHash identifies an agent configuration, so drift shows as a
// different hash.
func ConfigHash(cfg agentapi.Config) string {
	raw, _ := json.Marshal(cfg) // bools, strings and a list of them always marshal
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// agent reaches an enrolled igloo's agent with its pinned certificate and
// its control token.
func (s *Service) agent(id pgtype.UUID, ip *netip.Addr, pin string, sealed []byte) (Agent, error) {
	if ip == nil || sealed == nil {
		return nil, errors.New("the igloo has no address or no agent credentials")
	}
	control, err := s.keys.Open(sealed, controlContext(id))
	if err != nil {
		return nil, fmt.Errorf("the agent's control token cannot be opened with IGLU_ENC_KEYS: %w", err)
	}
	return s.Dial(netip.AddrPortFrom(*ip, agentapi.Port), pin, string(control)), nil
}

// AgentOf reaches an enrolled igloo's agent, for the features that live in
// packages of their own.
func (s *Service) AgentOf(ig Igloo) (Agent, error) {
	return s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
}

// errExposed is an igloo whose firewall rules have no effect.
var errExposed = errors.New("the firewall of this igloo has no effect on Proxmox, so it was stopped: an administrator must turn on the firewall of the whole Proxmox cluster (Datacenter, Firewall, Options)")

// stopExposed stops an igloo that awaitAgent found exposed, and passes its
// error on.
func (s *Service) stopExposed(ctx context.Context, ig Igloo, err error) error {
	if errors.Is(err, errExposed) {
		return errors.Join(err, s.shutDown(ctx, ig))
	}
	return err
}

// Exposed says whether an igloo answers on a port that its firewall drops. The
// firewall says nothing back, so a refusal comes from the igloo itself.
// shortcut: a guest that hides its closed ports, as Windows does, looks guarded;
// ask Proxmox for the cluster's options once Iglu's token may read them.
func Exposed(ctx context.Context, igloo netip.Addr) bool {
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", netip.AddrPortFrom(igloo, 9).String())
	if err == nil {
		_ = conn.Close()
	}
	return err == nil || errors.Is(err, syscall.ECONNREFUSED)
}

// guarded waits until an igloo's firewall works. One that still lets through
// what it must not after firewallWait is errExposed.
func (s *Service) guarded(ctx context.Context, igloo netip.Addr) error {
	for deadline := time.Now().Add(s.firewallWait); s.Exposed != nil && s.Exposed(ctx, igloo); {
		if time.Now().After(deadline) {
			return errExposed
		}
		if err := s.pause(ctx); err != nil {
			return err
		}
	}
	return nil
}

// statusOf asks an agent for its status until it answers, for up to agentWait.
func (s *Service) statusOf(ctx context.Context, agent Agent) (st agentapi.Status, err error) {
	for deadline := time.Now().Add(s.agentWait); ; {
		if st, err = agent.Status(ctx); err == nil || time.Now().After(deadline) {
			return st, err
		}
		if err := s.pause(ctx); err != nil {
			return st, err
		}
	}
}

// awaitAgent asks the igloo's agent for its status until it answers, for up to
// startWait (it starts serving a moment after the igloo starts), and records
// its version. The agent of an igloo that went back to a save point enrols
// again meanwhile, so every try reads the igloo's credentials again. An igloo
// whose firewall has no effect is errExposed, for the caller to stop.
func (s *Service) awaitAgent(ctx context.Context, id pgtype.UUID) (Igloo, Agent, error) {
	var ig Igloo
	var agent Agent
	var st agentapi.Status
	for began := time.Now(); ; {
		var err error
		if ig, err = s.Get(ctx, id.String()); err != nil {
			return ig, nil, err
		}
		if agent, err = s.AgentOf(ig); err != nil {
			return ig, nil, err
		}
		if st, err = agent.Status(ctx); err == nil {
			break
		}
		if time.Since(began) > s.startWait(ig.WorkspaceKind) {
			return ig, nil, fmt.Errorf("the agent did not answer after the start: %w", err)
		}
		if err := s.pause(ctx); err != nil {
			return ig, nil, err
		}
	}
	if err := s.guarded(ctx, *ig.Ip); err != nil {
		return ig, nil, err
	}
	return ig, agent, store.New(s.pool).SetIglooAgentVersion(ctx, agentVersion(id, st))
}
