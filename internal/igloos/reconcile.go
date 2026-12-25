package igloos

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/learning"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// reconcileKey names the advisory lock that lets one Iglu instance run a
// reconcile pass at a time: "iglrecon" in ASCII.
const reconcileKey int64 = 0x69676c7265636f6e

// Entitlements is what the reconcile loop needs from the entitlements
// service.
type Entitlements interface {
	For(ctx context.Context, userID string) (map[string]entitlements.Field, error)
}

// Reconciler keeps running igloos as their settings and their owners'
// entitlements say (spec §12.5).
// shortcut: VM igloos (§12.18) and pull request clean-up (§11.2) join the
// loop with their own features in P2.
type Reconciler struct {
	svc     *Service
	network network.Config
	ents    Entitlements
	// rollouts is the active patch rollouts, read once per pass. due is the
	// igloos that a pass left in order and that a patch has not reached;
	// patches installs in them.
	rollouts rolloutPlan
	due      struct {
		mu  sync.Mutex
		ids []pgtype.UUID
	}
	patches beside
	// notes says what is new about template versions, read once per pass.
	notes   func(template, version string) TemplateNote
	notices *notify.Service
	// Workers is how many igloos are reconciled at once (spec: 8).
	Workers int
	wake    chan struct{}
	// Data re-checks attached data sources and says what they may reach
	// (spec §8.6); igloos get only the baseline firewall when it is nil.
	Data *datasources.Delivery
	// Flush ends the established flows a removed data rule no longer
	// allows, through iglu-hostd on the igloo's node (§8.6). Nil when no
	// node helper is configured: open flows then last until they close.
	Flush func(ctx context.Context, node string, f hostapi.Flows) error
	// services is the data addresses igloos reach this pass.
	services services
	// Hosts reaches each node's iglu-hostd for drive health (§8.5); nil
	// when none is configured.
	Hosts hostapi.Hosts
	// drives is the nodes' drive mounts read this pass; staleSince and
	// unusedSince are, by node and path, since when a mount has not answered
	// or not been bound by a running igloo.
	drives                  *nodeDrives
	staleSince, unusedSince map[string]time.Time
	// Learning gives the owner's required tutorials to the editors (§12.20);
	// nil sends none.
	Learning *learning.Progress
	// Inside is who works in an igloo beside its owner (§12.19, §20); nil
	// lets nobody in.
	Inside func(ctx context.Context, igloo pgtype.UUID) (agentapi.Collab, error)
	// Activity records data traffic (§8.7); nil leaves it uncounted.
	Activity *datasources.Activity
	// flowsPrimed says this server has read the gateways' data counters
	// once. dataTargets is, by igloo, the attached source each direct
	// address and port belongs to, as this pass delivered them.
	flowsPrimed bool
	dataTargets sync.Map
}

// ServicesIPSet is the cluster IPSet of data source addresses the igloo
// gateway forwards to (spec §7.2, §8.6).
const ServicesIPSet = "iglu_services"

// servicesComment marks the entries Iglu keeps; others are left alone.
const servicesComment = "iglu:data"

// services gathers the addresses attached data reaches, across a pass.
type services struct {
	mu         sync.Mutex
	at         map[netip.Addr]bool
	incomplete bool // an igloo failed, so its addresses may be missing
}

func (s *services) add(to []netip.AddrPort) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range to {
		s.at[a.Addr()] = true
	}
}

func (s *services) failed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.incomplete = true
}

// syncServices makes Iglu's entries in iglu_services the addresses attached
// data reaches now. After a pass where an igloo failed it only adds, so a
// failure elsewhere never cuts an igloo off.
func (r *Reconciler) syncServices(ctx context.Context) error {
	if err := r.ensureIPSets(ctx); err != nil {
		var pe *proxmox.Error
		if len(r.services.at) == 0 && errors.As(err, &pe) && pe.Kind == proxmox.Denied {
			return nil // no igloo reaches data directly, and a token without the rights never added any
		}
		return err
	}
	have, err := r.svc.pve.IPSet(ctx, ServicesIPSet)
	if err != nil {
		return err
	}
	listed := map[string]bool{}
	for _, e := range have {
		listed[e.CIDR] = true
		a, err := netip.ParseAddr(e.CIDR)
		if e.Comment != servicesComment || r.services.incomplete || (err == nil && r.services.at[a]) {
			continue
		}
		if err := r.svc.pve.DeleteFromIPSet(ctx, ServicesIPSet, e.CIDR); err != nil {
			return err
		}
	}
	for a := range r.services.at {
		if listed[a.String()] {
			continue
		}
		if err := r.svc.pve.AddToIPSet(ctx, ServicesIPSet, proxmox.IPSetEntry{CIDR: a.String(), Comment: servicesComment}); err != nil {
			return err
		}
	}
	return r.gatewayServices(ctx)
}

// infraIPSet is the cluster IPSet of the Iglu host (spec §7.3).
const infraIPSet = "iglu_infra"

// ensureIPSets makes the cluster IPSets that are missing.
func (r *Reconciler) ensureIPSets(ctx context.Context) error {
	names, err := r.svc.pve.IPSets(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(names, infraIPSet) {
		if err := r.svc.pve.CreateIPSet(ctx, infraIPSet); err != nil {
			return err
		}
		if r.network.Internal.IsValid() {
			if err := r.svc.pve.AddToIPSet(ctx, infraIPSet, proxmox.IPSetEntry{CIDR: r.network.Internal.String(), Comment: "iglu:internal"}); err != nil {
				return err
			}
		}
	}
	if !slices.Contains(names, ServicesIPSet) {
		return r.svc.pve.CreateIPSet(ctx, ServicesIPSet)
	}
	return nil
}

// gatewayServices gives each node's gateway the set iglu_services holds in
// the cluster, hand-kept entries and all (spec §7.2). A gateway that is not a
// Proxmox node with iglu-hostd is kept by hand.
func (r *Reconciler) gatewayServices(ctx context.Context) error {
	if r.Hosts == nil {
		return nil
	}
	entries, err := r.svc.pve.IPSet(ctx, ServicesIPSet)
	if err != nil {
		return err
	}
	nodes, err := r.svc.pve.Resources(ctx, "node")
	if err != nil {
		return err
	}
	send := hostapi.Services{Elements: gatewayElements(ctx, entries)}
	var errs []error
	for _, n := range nodes {
		if n.Status == "offline" { // told once it is back
			continue
		}
		host, err := r.Hosts.For(n.Node)
		if errors.Is(err, hostapi.ErrNoHelper) {
			continue
		}
		if err == nil {
			_, err = host.SetServices(ctx, send)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("gateway on %s: %w", n.Node, err))
		}
	}
	return errors.Join(errs...)
}

// gatewayElements are the IPSet's entries the gateway's IPv4 set can hold.
// An entry an exclusion (nomatch) touches is left out whole, as the set has
// no exclusions; so are aliases and IPv6.
func gatewayElements(ctx context.Context, entries []proxmox.IPSetEntry) []string {
	prefix := func(s string) (netip.Prefix, bool) {
		if a, err := netip.ParseAddr(s); err == nil {
			return netip.PrefixFrom(a, a.BitLen()), true
		}
		p, err := netip.ParsePrefix(s)
		return p, err == nil
	}
	var excluded []netip.Prefix
	for _, e := range entries {
		if p, ok := prefix(e.CIDR); ok && e.NoMatch != 0 {
			excluded = append(excluded, p)
		}
	}
	out := []string{}
	for _, e := range entries {
		p, ok := prefix(e.CIDR)
		switch {
		case e.NoMatch != 0:
		case !ok || !p.Addr().Is4() || slices.ContainsFunc(excluded, p.Overlaps):
			slog.WarnContext(ctx, "an iglu_services entry cannot be given to the gateway", "event", "reconcile.gateway_entry_skipped", "entry", e.CIDR)
		default:
			out = append(out, e.CIDR)
		}
	}
	return out
}

// NewReconciler returns a Reconciler with eight workers.
func NewReconciler(svc *Service, net network.Config, ents Entitlements, notices *notify.Service) *Reconciler {
	return &Reconciler{svc: svc, network: net, ents: ents, notices: notices, Workers: 8, wake: make(chan struct{}, 1)}
}

// Woken receives when a pass is wanted now.
func (r *Reconciler) Woken() <-chan struct{} { return r.wake }

// Wake runs a pass now, for a change to groups, policies, overrides, grants,
// templates, catalogues, registries, settings or an igloo's own choices.
func (r *Reconciler) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Pass reconciles every running igloo once, Workers at a time. Only one Iglu
// instance runs a pass at a time; the others skip theirs. One igloo's
// failure is logged and does not stop the others.
func (r *Reconciler) Pass(ctx context.Context) error {
	return pgx.BeginFunc(ctx, r.svc.pool, func(tx pgx.Tx) error {
		var mine bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", reconcileKey).Scan(&mine); err != nil || !mine {
			return err
		}
		defer func(start time.Time) { metrics.ReconcileDuration.Observe(time.Since(start).Seconds()) }(time.Now())
		// A server that keeps running recovers stuck igloos too (spec §12.1).
		if _, err := r.svc.failStuck(ctx); err != nil {
			slog.ErrorContext(ctx, "stuck igloos could not be checked", "event", "reconcile.stuck_failed", "error", err.Error())
		}
		r.deleteLongSuspended(ctx)
		r.deleteExpiredPractice(ctx)
		if err := r.svc.EndOffers(ctx); err != nil {
			slog.ErrorContext(ctx, "old transfer offers could not be ended", "event", "reconcile.offers_failed", "error", err.Error())
		}
		if err := r.svc.EndLostExports(ctx); err != nil {
			slog.ErrorContext(ctx, "lost exports could not be ended", "event", "reconcile.exports_failed", "error", err.Error())
		}
		targets, err := store.New(r.svc.pool).ReconcileTargets(ctx, pgtype.UUID{})
		if err != nil {
			return err
		}
		if r.rollouts, err = r.svc.rolloutPlan(ctx); err != nil {
			return err
		}
		if r.notes, err = r.svc.TemplateNotes(ctx); err != nil {
			return err
		}
		r.services = services{at: map[netip.Addr]bool{}}
		r.due.ids = nil
		r.readMounts(ctx, targets)
		work := make(chan store.ReconcileTargetsRow)
		var wg sync.WaitGroup
		for range max(r.Workers, 1) {
			wg.Go(func() {
				for t := range work {
					if err := r.one(ctx, t); err != nil {
						slog.Error("an igloo could not be reconciled", "event", "reconcile.failed", "igloo_id", t.ID.String(), "error", err.Error())
					}
				}
			})
		}
		for _, t := range targets {
			work <- t
		}
		close(work)
		wg.Wait()
		if due := r.due.ids; len(due) > 0 {
			_ = r.patches.run(ctx, func(ctx context.Context) error { r.patchAll(ctx, due); return nil })
		}
		r.driveUpkeep(ctx, r.svc.Now())
		r.countFlows(ctx, targets, r.svc.Now())
		if r.Data != nil {
			if err := r.syncServices(ctx); err != nil {
				slog.ErrorContext(ctx, "the iglu_services IPSet could not be updated", "event", "reconcile.ipset_failed", "error", err.Error())
			}
		}
		r.updateNotices(ctx)
		if err := store.New(r.svc.pool).PruneSecretScanEvents(ctx); err != nil {
			return err
		}
		if err := r.svc.advanceRollouts(ctx); err != nil {
			slog.ErrorContext(ctx, "patch rollouts could not be advanced", "event", "runtime.rollout_advance_failed", "error", err.Error())
		}
		if err := r.svc.blockedRuntimeNotices(ctx, r.notices); err != nil {
			slog.ErrorContext(ctx, "notices of blocked language versions could not be sent", "event", "igloo.runtime_blocked_notice_failed", "error", err.Error())
		}
		return nil
	})
}

// updateNotices tells each owner, once per version, that a newer current
// version of their igloo's template exists (spec §12.7, §22). Failures are
// logged; the next pass tries again.
func (r *Reconciler) updateNotices(ctx context.Context) {
	rows, err := store.New(r.svc.pool).IgloosWithUpdate(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "igloos with a template update could not be listed", "event", "igloo.update_list_failed", "error", err.Error())
		return
	}
	for _, u := range rows {
		_, err := r.notices.SendOnce(ctx, "igloo:"+u.ID.String()+"/update:"+u.UpdateVersion, []string{u.OwnerID.String()}, notify.Notice{
			Kind: notify.IglooUpdateAvailable, Severity: "info", Link: "/?igloo=" + u.ID.String(),
			Title: "A newer template for " + u.Name,
			Body:  "Version " + u.UpdateVersion + " of its template is out, with the latest fixes. Make a new igloo from it when it suits you.",
		})
		if err != nil {
			slog.ErrorContext(ctx, "an update notice could not be sent", "event", "igloo.update_notice_failed", "igloo_id", u.ID.String(), "error", err.Error())
		}
	}
}

// deleteLongSuspended deletes the igloos of people suspended longer than
// identity.suspended_delete_days, except those on legal hold (spec §4).
// Each failure is logged; the next pass tries again.
func (r *Reconciler) deleteLongSuspended(ctx context.Context) {
	before := r.svc.Now().AddDate(0, 0, -r.svc.days("identity.suspended_delete_days"))
	ids, err := store.New(r.svc.pool).IgloosOfLongSuspended(ctx, pgtype.Timestamptz{Time: before, Valid: true})
	if err != nil {
		slog.Error("igloos of suspended people could not be listed", "event", "reconcile.suspended_list_failed", "error", err.Error())
		return
	}
	for _, id := range ids {
		if _, err := r.svc.Delete(ctx, id.String(), audit.Event{Details: map[string]any{"reason": "the owner has been suspended too long"}}); err != nil {
			slog.Error("a suspended person's igloo could not be deleted", "event", "reconcile.suspended_delete_failed", "igloo_id", id.String(), "error", err.Error())
		}
	}
	// Their personal secrets go with their igloos (spec §12.10).
	gone, err := store.New(r.svc.pool).DeletePersonalSecretsOfLongSuspended(ctx, pgtype.Timestamptz{Time: before, Valid: true})
	if err != nil {
		slog.Error("personal secrets of suspended people could not be deleted", "event", "igloo.personal_secrets_delete_failed", "error", err.Error())
		return
	}
	for _, g := range gone {
		if err := r.svc.audit.Write(ctx, audit.Event{Action: "personal_secret.delete", TargetType: "user", TargetID: g.UserID.String(), Outcome: audit.Success,
			Details: map[string]any{"secret": g.Name, "reason": "the owner has been suspended too long"}}); err != nil {
			slog.Error("a personal secret's deletion was not audited", "event", "igloo.personal_secret_audit_failed", "user_id", g.UserID.String(), "error", err.Error())
		}
	}
}

// one brings one igloo back in line: settings within the owner's current
// entitlements, the agent configured as they say, the baseline firewall in
// place. Each fix is audited with what it changed. The agent runs in the
// igloo, where its owner can make it fail, so the steps that need only
// Proxmox and the database run all the same.
func (r *Reconciler) one(ctx context.Context, t store.ReconcileTargetsRow) (err error) {
	gathered := false
	defer func() {
		if err != nil && !gathered {
			r.services.failed()
		}
	}()
	// As it is now: the list is minutes old when there are many.
	now, err := store.New(r.svc.pool).ReconcileTargets(ctx, t.ID)
	if err != nil {
		return err
	}
	if len(now) == 0 { // it no longer runs
		gathered = true
		return nil
	}
	t = now[0]
	if parked, err := r.rules(ctx, t); err != nil || parked {
		return err
	}
	if due, err := autosaveDue(t.SettingsJson, t.StatusAt.Time, r.svc.Now()); err != nil || due {
		if err == nil {
			_, err = r.svc.Autosave(ctx, t.ID.String())
		}
		r.services.failed() // its data addresses are not gathered this pass
		return err          // the rest waits for the next pass, once it is running again
	}
	ents, err := r.entsOf(ctx, t)
	if err != nil {
		return err
	}
	if parked, err := r.gpuHours(ctx, t, ents); err != nil || parked {
		return err
	}
	if err := r.policies(ctx, t, ents); err != nil {
		return err
	}
	settings, err := r.reclamp(ctx, t, ents)
	if err != nil {
		return err
	}
	agent, problems, agentErr := r.agentSteps(ctx, t, ents, settings)
	defer func() { err = errors.Join(agentErr, err) }()
	have, err := r.svc.pve.Config(ctx, t.Node, int(t.Vmid.Int32))
	if err != nil {
		return err
	}
	if err := r.resolver(ctx, t, have); err != nil {
		return err
	}
	drives := r.driveStates(t, have, problems)
	files, err := r.firewall(ctx, t, settings, drives)
	if err != nil {
		return err
	}
	if err := r.holdDrives(ctx, t, drives); err != nil {
		return err
	}
	gathered = true // its data addresses and drive mounts are known
	if agentErr == nil {
		if err := r.dataFiles(ctx, t, agent, files); err != nil {
			return err
		}
	}
	if err := r.restartNeeded(ctx, t, settings, have); err != nil {
		return err
	}
	if r.rollouts.reaches(t.ID) {
		r.due.mu.Lock()
		r.due.ids = append(r.due.ids, t.ID)
		r.due.mu.Unlock()
	}
	return nil
}

// entsOf is what an igloo's owner may do, as it holds for that igloo.
func (r *Reconciler) entsOf(ctx context.Context, t store.ReconcileTargetsRow) (map[string]entitlements.Field, error) {
	ents, err := r.ents.For(ctx, t.OwnerID.String())
	if err != nil {
		return nil, err
	}
	ents = entitlements.ForKind(ents, t.WorkspaceKind)
	if t.Practice {
		ents = PracticeEntitlements(ents)
	}
	return ents, nil
}

// resolver points the container at the igloo resolver (spec §7.4). Proxmox
// keeps the change pending until the next start. A cut igloo is left as it is.
func (r *Reconciler) resolver(ctx context.Context, t store.ReconcileTargetsRow, have map[string]string) error {
	dns := r.network.DNS
	if t.NetworkCut || !dns.IsValid() || have["nameserver"] == dns.String() {
		return nil
	}
	if err := r.svc.pve.Configure(ctx, t.Node, int(t.Vmid.Int32), url.Values{"nameserver": {dns.String()}}); err != nil {
		return fmt.Errorf("resolver: %w", err)
	}
	return r.fixed(ctx, t, "nameserver", map[string]any{"before": have["nameserver"], "after": dns.String()})
}

// agentSteps configures the igloo's agent and records what it reports. It
// stops at the first failure. A Windows igloo has no sites and no Git checks.
// What went wrong with the drives of a virtual machine comes with its agent.
func (r *Reconciler) agentSteps(ctx context.Context, t store.ReconcileTargetsRow, ents map[string]entitlements.Field, settings []byte) (Agent, map[string]string, error) {
	cfg, err := r.agentConfig(ctx, t, settings)
	if err != nil {
		return nil, nil, err
	}
	if err := r.secrets(ctx, t, settings); err != nil {
		return nil, nil, err
	}
	agent, err := r.svc.agent(t.ID, t.Ip, t.AgentCertFingerprint, t.AgentControlSealed)
	if err != nil {
		return nil, nil, err
	}
	// One status a pass: what it reports drifted is reported once.
	st, err := agent.Status(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("agent: %w", err)
	}
	if cfg.PackagesLocked && len(st.PackageDrift) > 0 {
		if err := r.fixed(ctx, t, "package_config", map[string]any{"paths": st.PackageDrift}); err != nil {
			return nil, nil, err
		}
	}
	if t.WorkspaceKind == KindWindowsVM {
		if err := r.desktop(ctx, t, agent, settings, st.Desktop); err != nil {
			return nil, nil, err
		}
		if err := r.svc.applySites(ctx, t.ID, agent); err != nil {
			return nil, nil, err
		}
		if err := r.editor(ctx, t, agent, settings, st); err != nil && !tooOld(err) {
			return nil, nil, err
		}
		return agent, driveProblems(st), r.svc.applyApps(ctx, t.ID, agent, settings, false, st)
	}
	// Apps added or removed in Edit settings change live, with no restart (spec §12.15).
	if err := r.svc.applyApps(ctx, t.ID, agent, settings, false, st); err != nil {
		return nil, nil, err
	}
	if err := r.svc.applySites(ctx, t.ID, agent); err != nil {
		return nil, nil, err
	}
	if err := r.editor(ctx, t, agent, settings, st); err != nil {
		return nil, nil, err
	}
	if err := r.hooks(ctx, agent, ents, st); err != nil {
		return nil, nil, err
	}
	if err := r.recordBlocks(ctx, t, st.HookBlocks); err != nil {
		return nil, nil, err
	}
	if err := r.recordSecretEvents(ctx, t, st.SecretEvents); err != nil {
		return nil, nil, err
	}
	return agent, driveProblems(st), r.inside(ctx, t, agent, st)
}

// inside tells the agent who works in the igloo beside its owner when it has
// others. One that never had any is left alone, and so is an older agent.
func (r *Reconciler) inside(ctx context.Context, t store.ReconcileTargetsRow, agent Agent, st agentapi.Status) error {
	if r.Inside == nil || st.Protocol < agentapi.ProtocolGuests {
		return nil
	}
	want, err := r.Inside(ctx, t.ID)
	if err != nil {
		return err
	}
	if len(want.People) == 0 && st.CollabHash == "" || agentapi.CollabHash(want) == st.CollabHash {
		return nil
	}
	if err := agent.SetCollab(ctx, want); err != nil {
		return fmt.Errorf("agent: who else is in the igloo: %w", err)
	}
	return nil
}

// firewall keeps the igloo's rules to the baseline, its site ports and what
// its attached data sources may reach, records data attachments whose
// status changed, and ends the flows of rules it removed. A cut igloo gets
// the cut firewall alone (spec §15, §24.1). It returns the attached sources
// for the igloo's connection files, nil when data sources are off.
func (r *Reconciler) firewall(ctx context.Context, t store.ReconcileTargetsRow, settings []byte, drives map[string]datasources.DriveState) ([]agentapi.DataSource, error) {
	want, restored := network.Cut(r.network, t.ID), "the network cut was restored"
	if !t.NetworkCut {
		restored = "the baseline firewall was restored"
		var err error
		if want, err = r.svc.firewall(ctx, r.network, t.ID, t.WorkspaceKind, settings); err != nil {
			return nil, err
		}
	}
	var files []agentapi.DataSource
	// Sources whose status changed have their own audit record.
	restated := map[string]bool{}
	if r.Data != nil {
		var stored map[string]json.RawMessage
		if err := json.Unmarshal(settings, &stored); err != nil {
			return nil, err
		}
		reach, changed, err := r.Data.Deliver(ctx, t.ID.String(), t.OwnerID.String(), t.TemplateID, stored, drives)
		if err != nil {
			return nil, fmt.Errorf("data: %w", err)
		}
		files = []agentapi.DataSource{}
		targets := map[netip.AddrPort]string{}
		for _, x := range reach {
			for _, a := range x.To {
				targets[a] = x.Slug
			}
			if !t.NetworkCut {
				want = append(want, network.Data(t.ID, x.Slug, x.To)...)
			}
			r.services.add(x.To)
			files = append(files, x.File)
		}
		r.dataTargets.Store(t.ID.String(), targets)
		for _, c := range changed {
			// A source that changed state may have a cached credential in the
			// igloo, which the agent drops as it takes the files (§8.6).
			if c.From != c.To {
				restated[c.Source] = true
				if err := store.New(r.svc.pool).SetIglooDataFilesHash(ctx, store.SetIglooDataFilesHashParams{ID: t.ID}); err != nil {
					return nil, err
				}
			}
			if err := r.dataChanged(ctx, t, c); err != nil {
				return nil, err
			}
		}
	}
	done, err := network.Apply(ctx, r.svc.pve, t.Node, int(t.Vmid.Int32), want)
	r.flush(ctx, t, done.Dropped)
	if !t.NetworkCut {
		// A cut is marked before it is made, so one that these rules undid is
		// marked by now, and one marked later is still to be made.
		if ig, getErr := r.svc.Get(ctx, t.ID.String()); getErr != nil {
			return nil, errors.Join(err, getErr)
		} else if ig.NetworkCutAt.Valid {
			return nil, errors.Join(err, r.svc.sever(ctx, ig))
		}
	}
	if !t.NetworkCut {
		if err := r.dataMoved(ctx, t, done, restated); err != nil {
			return nil, err
		}
	}
	if err != nil {
		return nil, fmt.Errorf("firewall: %w", err)
	}
	if slices.ContainsFunc(slices.Concat(done.Added, done.Dropped), func(x proxmox.Rule) bool { return !network.IsData(x) }) {
		return files, r.fixed(ctx, t, "firewall", map[string]any{"rules": restored})
	}
	return files, nil
}

// dataMoved audits the data rules added or dropped for a source that stayed
// as it was: its name resolved somewhere else (spec §7.4).
func (r *Reconciler) dataMoved(ctx context.Context, t store.ReconcileTargetsRow, done network.Applied, restated map[string]bool) error {
	type moved struct{ old, new []string }
	sources := map[string]*moved{}
	of := func(x proxmox.Rule) *moved {
		_, slug, _ := strings.Cut(x.Comment, ":"+network.DataPurpose)
		if !network.IsData(x) || restated[slug] {
			return &moved{}
		}
		if sources[slug] == nil {
			sources[slug] = &moved{old: []string{}, new: []string{}}
		}
		return sources[slug]
	}
	for _, x := range done.Dropped {
		m := of(x)
		m.old = append(m.old, net.JoinHostPort(x.Dest, x.Dport))
	}
	for _, x := range done.Added {
		m := of(x)
		m.new = append(m.new, net.JoinHostPort(x.Dest, x.Dport))
	}
	for slug, m := range sources {
		slog.InfoContext(ctx, "a data source's firewall rules moved", "event", "igloo.data_firewall", "igloo_id", t.ID.String(),
			"source", slug, "old", m.old, "new", m.new)
		if err := r.svc.audit.Write(ctx, audit.Event{Action: "igloo.reconcile", TargetType: "igloo", TargetID: t.ID.String(), Outcome: audit.Success,
			Details: map[string]any{"what": "data_firewall", "changes": map[string]any{"source": slug, "old": m.old, "new": m.new}}}); err != nil {
			return err
		}
	}
	return nil
}

// dataFiles sends the agent the attached sources when they changed since it
// last took them, so the igloo's connection files and ~/data/README.md
// follow attach and detach within a pass (spec §8.6). A change of status
// sends them again: a reset or restore puts back a disk without them.
func (r *Reconciler) dataFiles(ctx context.Context, t store.ReconcileTargetsRow, agent Agent, files []agentapi.DataSource) error {
	if files == nil {
		return nil
	}
	raw, _ := json.Marshal(files) // strings and ints always marshal
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:]) + t.StatusAt.Time.UTC().Format(time.RFC3339Nano)
	// In the database: the last pass may have been another instance's.
	q := store.New(r.svc.pool)
	if last, err := q.IglooDataFilesHash(ctx, t.ID); err != nil || last == hash {
		return err
	}
	if err := agent.ApplyData(ctx, agentapi.Data{Sources: files}); err != nil {
		return fmt.Errorf("agent: data files: %w", err)
	}
	return q.SetIglooDataFilesHash(ctx, store.SetIglooDataFilesHashParams{ID: t.ID, DataFilesHash: hash})
}

// hoursEnding tells the owner, once a day, that a source's hours window
// ends within datasources.HoursWarning (spec §8.4).
func (r *Reconciler) hoursEnding(ctx context.Context, t store.ReconcileTargetsRow, c datasources.Changed) {
	if r.notices == nil {
		return
	}
	name := cmp.Or(c.Name, c.Source)
	n := notify.Notice{Kind: notify.DataAttachmentChanged, Severity: "info", Link: "/?igloo=" + t.ID.String(),
		Title: name + " closes in 15 minutes in " + t.Name,
		Body:  "Its hours window ends soon. Save what you are doing with it; it opens again with its next window."}
	key := "igloo:" + t.ID.String() + "/data:" + c.Source + "/closes:" + c.Closes
	if _, err := r.notices.SendOnce(ctx, key, []string{t.OwnerID.String()}, n); err != nil {
		slog.ErrorContext(ctx, "a data notice could not be sent", "event", "igloo.data_notice_failed", "igloo_id", t.ID.String(), "error", err.Error())
	}
}

// flush ends the flows of removed data rules; a failure is logged, as the
// rule itself is already gone.
func (r *Reconciler) flush(ctx context.Context, t store.ReconcileTargetsRow, dropped []proxmox.Rule) {
	if r.Flush == nil || t.Ip == nil {
		return
	}
	for _, x := range dropped {
		if !network.IsData(x) {
			continue
		}
		port, _ := strconv.Atoi(x.Dport)
		if err := r.Flush(ctx, t.Node, hostapi.Flows{Igloo: t.Ip.String(), Target: x.Dest, Protocol: x.Proto, Port: port}); err != nil {
			slog.ErrorContext(ctx, "flows to a removed data source could not be ended", "event", "igloo.data_flush_failed", "igloo_id", t.ID.String(),
				"target", x.Dest, "error", err.Error())
		}
	}
}

// dataChanged records an attachment the loop took off or put back, and
// tells the owner when their data stops or starts working (spec §8.1, §8.4).
func (r *Reconciler) dataChanged(ctx context.Context, t store.ReconcileTargetsRow, c datasources.Changed) error {
	if c.Closes != "" {
		r.hoursEnding(ctx, t, c)
		return nil
	}
	if err := r.fixed(ctx, t, "data", map[string]any{"source": c.Source, "from": c.From, "to": c.To, "reason": c.Reason}); err != nil {
		return err
	}
	if r.notices == nil || (c.From != "attached" && c.To != "attached") {
		return nil
	}
	name := c.Name
	if name == "" {
		name = c.Source
	}
	n := notify.Notice{Kind: notify.DataAttachmentChanged, Severity: "warning", Link: "/?igloo=" + t.ID.String(),
		Title: name + " is no longer reachable from " + t.Name, Body: c.Reason}
	if c.To == "attached" {
		n.Severity, n.Title, n.Body = "info", name+" works again in "+t.Name, "Its connection is back in place."
	}
	key := "igloo:" + t.ID.String() + "/data:" + c.Source + "/" + c.To + ":" + r.svc.Now().UTC().Format(time.RFC3339)
	if _, err := r.notices.SendOnce(ctx, key, []string{t.OwnerID.String()}, n); err != nil {
		slog.ErrorContext(ctx, "a data notice could not be sent", "event", "igloo.data_notice_failed", "igloo_id", t.ID.String(), "error", err.Error())
	}
	return nil
}

// restartNeeded tells the owner, once for each new set of limits, that the
// igloo's cores, memory or docker change at its next restart; a running
// container is left as it is until then (spec §12.5).
func (r *Reconciler) restartNeeded(ctx context.Context, t store.ReconcileTargetsRow, settings []byte, have map[string]string) error {
	size, err := readSizes(settings)
	if err != nil {
		return err
	}
	want := sizeConfig(size, have)
	if len(want) == 0 {
		return nil
	}
	changes := map[string]any{}
	for key := range want {
		after := want.Get(key)
		if key == "delete" {
			key, after = want.Get(key), ""
		}
		changes[key] = map[string]string{"before": have[key], "after": after}
	}
	sent, err := r.notices.SendOnce(ctx, "igloo:"+t.ID.String()+"/restart:"+want.Encode(), []string{t.OwnerID.String()}, notify.Notice{
		Kind: notify.IglooRestartNeeded, Severity: "warning", Link: "/?igloo=" + t.ID.String(),
		Title: "An igloo needs a restart",
		Body:  "Its new limits on processors, memory or docker apply when it restarts. Restart it when your work is saved.",
	})
	if err != nil || !sent {
		return err
	}
	return r.fixed(ctx, t, "restart_needed", changes)
}

// rules saves and stops an igloo whose owner is suspended, that has reached
// its maximum lifetime, whose blocked template's grace period is over, or
// whose team's budget is used up where that stops running igloos (spec §4,
// §12.5, §12.7, §12.8, §14.4). Before that it warns the owner: once in
// the last 24 hours of the lifetime, once when the template is blocked. It
// says whether it stopped the igloo.
func (r *Reconciler) rules(ctx context.Context, t store.ReconcileTargetsRow) (bool, error) {
	end, limited, err := lifetimeEnd(t.SettingsJson, t.CreatedAt.Time)
	if err != nil {
		return false, err
	}
	idle, idleMinutes, err := idleEnd(t.SettingsJson, t.LastActiveAt.Time)
	if err != nil {
		return false, err
	}
	if idleMinutes > 0 {
		kept, err := r.svc.keptAwake(ctx, t.ID)
		if err != nil {
			return false, err
		}
		if kept {
			idleMinutes = 0
		}
	}
	blocked := t.TemplateBlockedAt.Valid
	grace := r.svc.graceEnd(t.TemplateBlockedAt.Time)
	now := r.svc.Now()
	owner, link := []string{t.OwnerID.String()}, "/?igloo="+t.ID.String()
	why := ""
	switch {
	case t.OwnerStatus != "active":
		why = "the owner is suspended"
	case limited && !now.Before(end):
		why = "the igloo reached its maximum lifetime"
	case blocked && !now.Before(grace):
		why = "the igloo's template version is blocked"
	case idleMinutes > 0 && !now.Before(idle):
		why = fmt.Sprintf("the igloo was idle for %d minutes", idleMinutes)
		if _, err := r.svc.Park(ctx, t.ID.String(), why); err != nil {
			return true, err
		}
		_, err := r.notices.Send(ctx, owner, notify.Notice{
			Kind: notify.IglooIdleStopped, Severity: "info", Link: link,
			Title: "An idle igloo was saved and stopped",
			Body:  fmt.Sprintf("Nobody used it for %d minutes. Its files are kept: Resume starts it again where it was.", idleMinutes),
		})
		return true, err
	}
	if why != "" {
		_, err = r.svc.Park(ctx, t.ID.String(), why)
		return true, err
	}
	if spent, err := r.svc.budgetStops(ctx, t); err != nil {
		return false, err
	} else if spent != "" {
		if _, err := r.svc.Park(ctx, t.ID.String(), "the team's budget is used up"); err != nil {
			return true, err
		}
		_, err := r.notices.Send(ctx, owner, notify.Notice{
			Kind: notify.IglooBudgetStopped, Severity: "warning", Link: link,
			Title: t.Name + " was saved and stopped",
			Body:  spent + " Its files are kept.",
		})
		return true, err
	}
	if idleMinutes > 0 && now.After(idle.Add(-idleWarning)) {
		if _, err := r.notices.SendOnce(ctx, "igloo:"+t.ID.String()+"/idle:"+idle.UTC().Format(time.RFC3339), owner, notify.Notice{
			Kind: notify.IglooIdleSoon, Severity: "warning", Link: link,
			Title: "An idle igloo stops soon",
			Body:  "Nobody has used it for a while, so Iglu saves it and stops it at " + idle.UTC().Format("15:04 UTC") + ". Open it to keep it running.",
		}); err != nil {
			return false, err
		}
	}
	if limited && now.After(end.Add(-24*time.Hour)) {
		if _, err := r.notices.SendOnce(ctx, "igloo:"+t.ID.String()+"/lifetime-24h", owner, notify.Notice{
			Kind: notify.IglooExpiring, Severity: "warning", Link: link,
			Title: "An igloo stops tomorrow",
			Body:  "It reaches its maximum lifetime on " + end.UTC().Format(noticeTime) + ". Iglu then saves it and stops it for good. Push any work you want to keep.",
		}); err != nil {
			return false, err
		}
	}
	if blocked {
		if _, err := r.notices.SendOnce(ctx, "igloo:"+t.ID.String()+"/template-blocked:"+t.TemplateBlockedAt.Time.UTC().Format(time.RFC3339), owner, notify.Notice{
			Kind: notify.IglooTemplateBlocked, Severity: "warning", Link: link,
			Title: "An igloo's template is blocked",
			Body:  "The template version it was built from is blocked. On " + grace.UTC().Format(noticeTime) + " Iglu saves it and stops it, and it cannot start until it moves to a newer version. Push any work you want to keep.",
		}); err != nil {
			return false, err
		}
	}
	return false, nil
}

// idleWarning is how long before an idle stop the owner is told.
const idleWarning = 10 * time.Minute

// noticeTime is how notices name a moment.
const noticeTime = "2 January 2006 at 15:04 UTC"

// reclamp holds the igloo's settings to its owner's entitlements (spec §5.4:
// when entitlements shrink, the settings are clamped, audited and the owner
// told; when they grow, nothing changes). It returns the settings to apply.
func (r *Reconciler) reclamp(ctx context.Context, t store.ReconcileTargetsRow, ents map[string]entitlements.Field) ([]byte, error) {
	var stored map[string]json.RawMessage
	if err := json.Unmarshal(t.SettingsJson, &stored); err != nil {
		return nil, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	clamped, violations, err := entitlements.ValidateSettings(registry.All(), ents, stored)
	if err != nil || len(violations) == 0 {
		return t.SettingsJson, err
	}
	after, err := json.Marshal(clamped)
	if err != nil {
		return nil, err
	}
	n, err := store.New(r.svc.pool).ReclampIglooSettings(ctx, store.ReclampIglooSettingsParams{ID: t.ID, SettingsJson: after, Was: t.SettingsJson})
	if err != nil || n == 0 {
		return t.SettingsJson, err // changed meanwhile: the next pass judges the new settings
	}
	changes := map[string]any{}
	for _, v := range violations {
		changes[v.Field] = map[string]json.RawMessage{"before": stored[v.Field], "after": clamped[v.Field]}
	}
	if err := r.fixed(ctx, t, "settings", changes); err != nil {
		return nil, err
	}
	_, err = r.notices.Send(ctx, []string{t.OwnerID.String()}, notify.Notice{
		Kind: notify.IglooTightened, Severity: "warning",
		Title: "An igloo's settings were tightened",
		Body:  fmt.Sprintf("Your access changed, so %d of this igloo's settings now follow the new limits.", len(violations)),
	})
	return after, err
}

// policies records which policy versions shape the igloo's entitlements
// now, and keeps an event each time that changes (spec §13.2), so the
// explanation can say "policy Dev-Standard v7" for this igloo.
func (r *Reconciler) policies(ctx context.Context, t store.ReconcileTargetsRow, ents map[string]entitlements.Field) error {
	now, err := json.Marshal(entitlements.Policies(ents))
	if err != nil {
		return err
	}
	var was, is []entitlements.PolicyVersion
	if err := errors.Join(json.Unmarshal(t.PolicyVersionsJson, &was), json.Unmarshal(now, &is)); err != nil {
		return err
	}
	if slices.Equal(was, is) {
		return nil
	}
	if err := store.New(r.svc.pool).SetIglooPolicyVersions(ctx, store.SetIglooPolicyVersionsParams{ID: t.ID, PolicyVersionsJson: now}); err != nil {
		return err
	}
	data, err := json.Marshal(map[string]any{"before": was, "after": is})
	if err != nil {
		return err
	}
	return store.New(r.svc.pool).InsertIglooEvent(ctx, store.InsertIglooEventParams{IglooID: t.ID, Kind: "reconcile.policies", DataJson: data})
}

// agentConfig pushes the configuration the settings call for, if the agent
// last applied something else.
func (r *Reconciler) agentConfig(ctx context.Context, t store.ReconcileTargetsRow, settings []byte) (agentapi.Config, error) {
	cfg, err := r.svc.agentConfig(ctx, t.ID, t.OwnerID, t.WorkspaceKind, settings)
	if err != nil {
		return cfg, err
	}
	hash := ConfigHash(cfg)
	if hash == t.SettingsHash {
		return cfg, nil
	}
	agent, err := r.svc.agent(t.ID, t.Ip, t.AgentCertFingerprint, t.AgentControlSealed)
	if err != nil {
		return cfg, err
	}
	if _, err := agent.ApplyConfig(ctx, cfg); err != nil {
		return cfg, fmt.Errorf("agent: %w", err)
	}
	if err := store.New(r.svc.pool).SetIglooSettingsHash(ctx, store.SetIglooSettingsHashParams{ID: t.ID, SettingsHash: hash}); err != nil {
		return cfg, err
	}
	return cfg, r.fixed(ctx, t, "agent_config", map[string]any{"before": t.SettingsHash, "after": hash})
}

// secrets delivers the igloo's secrets again when what it may have is no
// longer what it was given: a policy or catalogue change took one away or
// let one in, or a personal secret was added, rotated or deleted (spec
// §12.10). Vault values are not compared, so a rotation in the secrets store waits
// for the next start or Refresh secrets. A cut igloo is given none.
func (r *Reconciler) secrets(ctx context.Context, t store.ReconcileTargetsRow, settings []byte) error {
	if r.svc.Secrets == nil || t.NetworkCut {
		return nil
	}
	w, err := r.svc.wantedSecrets(ctx, t.ID, t.OwnerID, settings)
	if err != nil {
		return err
	}
	ids := w.ids
	had, err := store.New(r.svc.pool).DeliveredSecrets(ctx, t.ID)
	if err != nil || slices.Equal(ids, had) {
		return err
	}
	agent, err := r.svc.agent(t.ID, t.Ip, t.AgentCertFingerprint, t.AgentControlSealed)
	if err != nil {
		return err
	}
	if err := r.svc.applySecrets(ctx, t.ID, t.OwnerID, agent, settings); err != nil {
		return err
	}
	return r.fixed(ctx, t, "secrets", map[string]any{"before": had, "after": ids})
}

// fixed records one correction as an igloo event and in the audit log.
func (r *Reconciler) fixed(ctx context.Context, t store.ReconcileTargetsRow, what string, changes map[string]any) error {
	metrics.ReconcileCorrections.WithLabelValues(what).Inc()
	data, err := json.Marshal(map[string]any{"what": what, "changes": changes})
	if err != nil {
		return err
	}
	if err := store.New(r.svc.pool).InsertIglooEvent(ctx, store.InsertIglooEventParams{IglooID: t.ID, Kind: "reconcile.fixed", DataJson: data}); err != nil {
		return err
	}
	return r.svc.audit.Write(ctx, audit.Event{
		Action: "igloo.reconcile", TargetType: "igloo", TargetID: t.ID.String(), Outcome: audit.Success,
		Details: map[string]any{"what": what, "changes": changes},
	})
}
