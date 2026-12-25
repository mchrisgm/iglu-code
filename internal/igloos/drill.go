package igloos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Restore drills (spec §15.3). A drill restores the newest backups of a few
// igloos picked at random, one after the other, each into a new container in a
// resource pool of its own, with a firewall that lets it talk to Iglu alone. A
// backup passes when the container starts, its agent enrols and the work folder
// can be read; the container is then deleted. The restored disk has no agent
// credentials (backupExcludes), so it cannot speak for the igloo it came from.
const (
	// DrillEvery is how often TendDrills looks for something to do.
	DrillEvery = time.Minute
	// drillSize is how many backups a drill restores.
	drillSize = 3
	// drillTries is how often a restore that a stopping server cut short is
	// begun again.
	drillTries = 3
	// drillKept is how long finished drills are kept.
	drillKept = 400 * 24 * time.Hour
	// drillCores and drillMemoryMB are what a restored igloo gets, whatever the
	// igloo has: enough to start.
	drillCores, drillMemoryMB = 2, 4096
	// drillTag marks a drill's container, besides iglu.
	drillTag = "iglu-drill"
)

// ErrDrillRuns refuses a drill while another is not finished.
var ErrDrillRuns = &Refusal{"drill_running", "A restore drill is running already. Wait for it to finish."}

// StartDrill asks for a restore drill now; the leader begins it within
// DrillEvery, or at once when it is this server.
func (s *Service) StartDrill(ctx context.Context, by pgtype.UUID) (pgtype.UUID, error) {
	cov, err := s.BackupCoverage(ctx)
	switch {
	case err != nil:
		return pgtype.UUID{}, err
	case cov.Storage == "":
		return pgtype.UUID{}, &Refusal{"backups_off", "Backups are off, so there is nothing to restore."}
	case !slices.ContainsFunc(cov.Igloos, hasBackup):
		return pgtype.UUID{}, &Refusal{"no_backup", "No igloo has a backup yet, so there is nothing to restore."}
	}
	d, err := store.New(store.Route(s.pool)).StartDrill(ctx, store.StartDrillParams{RequestedBy: by})
	if errors.Is(err, pgx.ErrNoRows) {
		return d.ID, ErrDrillRuns
	}
	return d.ID, err
}

// WakeDrills has this server look at once for a drill that was asked for.
func (s *Service) WakeDrills() {
	select {
	case s.drillWake <- struct{}{}:
	default:
	}
}

// DrillWoken is told by WakeDrills.
func (s *Service) DrillWoken() <-chan struct{} { return s.drillWake }

// drillDue reports whether dr.restore_drill asks for a drill now.
func (s *Service) drillDue(ctx context.Context) (bool, error) {
	every := "weekly"
	if s.Settings != nil {
		if err := s.Settings.Decode("dr.restore_drill", &every); err != nil {
			return false, err
		}
	}
	if every == "off" {
		return false, nil
	}
	last, err := store.New(s.pool).LastScheduledDrill(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	next := last.Time.AddDate(0, 0, 7)
	if every == "monthly" {
		next = last.Time.AddDate(0, 1, 0)
	}
	return !next.After(s.Now()), err
}

// beside is work that takes longer than a pass of a worker may: hours, on large
// disks. It runs beside the passes, once at a time.
type beside struct {
	mu   sync.Mutex
	busy bool
	err  error
}

// run begins the work unless it is under way, and gives the error it last ended
// with.
func (b *beside) run(ctx context.Context, work func(context.Context) error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.busy {
		return nil
	}
	err := b.err
	b.busy, b.err = true, nil
	go func() {
		err := work(ctx)
		b.mu.Lock()
		defer b.mu.Unlock()
		b.busy, b.err = false, err
	}()
	return err
}

// TendDrills starts the drill that is due or asked for, and goes on with one
// that was cut short.
func (p *Provisioner) TendDrills(ctx context.Context) error { return p.drills.run(ctx, p.drill) }

// drill does what there is to do: it removes what an earlier run left on the
// cluster, then takes the open drill to its end.
func (p *Provisioner) drill(ctx context.Context) error {
	q := store.New(p.svc.pool)
	left, err := q.DrillContainers(ctx)
	if err != nil {
		return err
	}
	var errs error
	for _, x := range left {
		err := p.removeDrill(ctx, x.ID)
		if err == nil {
			continue
		}
		// Proxmox may still be at the restore that the last run began.
		if x.Result == "" && p.svc.Now().Sub(x.StartedAt.Time) < longTask {
			return err
		}
		errs = errors.Join(errs, err, p.failDrill(ctx, x.ID, err))
	}
	d, err := p.openDrill(ctx)
	if err != nil || !d.Valid {
		return errors.Join(errs, err)
	}
	for {
		x, none, err := p.nextBackup(ctx, d)
		if err != nil || none != "" {
			if err == nil {
				err = p.endDrill(ctx, d, none)
			}
			return errors.Join(errs, err)
		}
		if !x.ID.Valid {
			return errors.Join(errs, p.endDrill(ctx, d, ""))
		}
		restored := false
		err = errors.New("the Iglu server stopped during it, " + strconv.Itoa(drillTries) + " times")
		if x.Tries <= drillTries {
			slog.InfoContext(ctx, "restoring a backup in a drill", "event", "drill.restore_started", "igloo", x.IglooName, "backup", x.Backup)
			restored, err = p.tryBackup(ctx, x)
		}
		if ctx.Err() != nil {
			return ctx.Err() // the next run, here or on another server, begins it again
		}
		gone := err != nil && !restored && !p.held(ctx, x)
		switch {
		case gone:
			slog.InfoContext(ctx, "a backup was deleted before a drill restored it", "event", "drill.backup_gone", "igloo", x.IglooName, "backup", x.Backup)
		case err != nil:
			slog.WarnContext(ctx, "a backup did not pass its restore drill", "event", "drill.restore_failed", "igloo", x.IglooName, "backup", x.Backup, "error", err.Error())
			err = p.failDrill(ctx, x.ID, err)
		default:
			err = q.FinishDrillSample(ctx, store.FinishDrillSampleParams{ID: x.ID, Result: "passed"})
		}
		if err != nil && !gone {
			return errors.Join(errs, err)
		}
		if err := p.removeDrill(ctx, x.ID); err != nil {
			errs = errors.Join(errs, err, p.failDrill(ctx, x.ID, err))
		} else if gone {
			if err := q.DropDrillSample(ctx, x.ID); err != nil {
				return errors.Join(errs, err)
			}
		}
	}
}

func (p *Provisioner) failDrill(ctx context.Context, id pgtype.UUID, why error) error {
	return store.New(p.svc.pool).FinishDrillSample(ctx, store.FinishDrillSampleParams{ID: id, Result: "failed", Detail: why.Error()})
}

// held reports whether a backup is still on its storage: one that its owner or
// the retention deleted meanwhile has failed nothing.
func (p *Provisioner) held(ctx context.Context, x store.RestoreDrillSample) bool {
	list, err := p.svc.pve.Backups(ctx, x.Node, archiveOn(x.Backup), 0)
	return err != nil || slices.ContainsFunc(list, func(b Backup) bool { return b.Volid == x.Backup })
}

// openDrill is the drill to go on with: the unfinished one, or a new one when it
// is due and there may be a backup. It is not valid when there is nothing to do.
func (p *Provisioner) openDrill(ctx context.Context) (none pgtype.UUID, err error) {
	open, err := store.New(p.svc.pool).OpenDrill(ctx)
	if !errors.Is(err, pgx.ErrNoRows) {
		return open.ID, err
	}
	if due, err := p.svc.drillDue(ctx); err != nil || !due {
		return none, err
	}
	// Without any backup there is nothing to drill. When a node could not list
	// them nobody knows, and the drill fails and says so.
	cov, err := p.svc.BackupCoverage(ctx)
	if err != nil || !slices.ContainsFunc(cov.Igloos, hasBackup) && len(cov.Unreachable) == 0 {
		return none, err
	}
	err = pgx.BeginFunc(ctx, p.svc.pool, func(tx pgx.Tx) error {
		d, err := store.New(tx).StartDrill(ctx, store.StartDrillParams{Scheduled: true})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // someone asked for one just now: the next run has it
		}
		if err != nil {
			return err
		}
		none = d.ID
		return p.svc.audit.Record(ctx, tx, audit.Event{Action: "backup.drill.start", TargetType: "restore_drill", TargetID: d.ID.String(), Outcome: audit.Success,
			Details: map[string]any{"scheduled": true}})
	})
	return none, err
}

func hasBackup(c Covered) bool { return c.Volid != "" }

// nextBackup is the drill's next backup to restore: the one that was cut short,
// or that of an igloo picked at random among those not in the drill yet. It has
// no id when the drill is done, and why is set when there never was any. Each is
// picked only when its turn comes, as a restore can take hours and backups are
// deleted meanwhile.
func (p *Provisioner) nextBackup(ctx context.Context, drill pgtype.UUID) (none store.RestoreDrillSample, why string, err error) {
	q := store.New(p.svc.pool)
	if x, err := q.ResumeDrillSample(ctx, drill); !errors.Is(err, pgx.ErrNoRows) {
		return x, "", err
	}
	done, err := q.DrillSamples(ctx, []pgtype.UUID{drill})
	if err != nil || len(done) >= drillSize {
		return none, "", err
	}
	cov, err := p.svc.BackupCoverage(ctx)
	if err != nil {
		return none, "", err
	}
	left := slices.DeleteFunc(cov.Igloos, func(c Covered) bool {
		return !hasBackup(c) || slices.ContainsFunc(done, func(x store.RestoreDrillSample) bool { return x.IglooID == c.ID })
	})
	if len(left) == 0 {
		switch {
		case len(done) > 0:
		case len(cov.Unreachable) > 0:
			why = "No backup was found, and none could be listed through " + strings.Join(cov.Unreachable, ", ") + "."
		default:
			why = "No igloo has a backup to restore."
		}
		return none, why, nil
	}
	c, position := left[rand.IntN(len(left))], int16(len(done)) //nolint:gosec // G404, G115: a sample, not a secret; below drillSize
	x, err := q.AddDrillSample(ctx, store.AddDrillSampleParams{DrillID: drill, Position: position, IglooID: c.ID, IglooName: c.Name,
		Backup: c.Volid, BackupAt: pgtype.Timestamptz{Time: c.Newest, Valid: true}, Node: c.Node})
	return x, "", err
}

// endDrill records how a drill ended: detail is why it could not try anything.
func (p *Provisioner) endDrill(ctx context.Context, id pgtype.UUID, detail string) error {
	return pgx.BeginFunc(ctx, p.svc.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		d, err := q.FinishDrill(ctx, store.FinishDrillParams{ID: id, Detail: detail})
		if err != nil {
			return err
		}
		samples, err := q.DrillSamples(ctx, []pgtype.UUID{id})
		if err != nil {
			return err
		}
		passed, failed := []string{}, map[string]string{}
		for _, x := range samples {
			if x.Result == "passed" {
				passed = append(passed, x.IglooName)
			} else {
				failed[x.IglooName] = x.Detail
			}
		}
		if err := q.ForgetDrills(ctx, pgtype.Timestamptz{Time: p.svc.Now().Add(-drillKept), Valid: true}); err != nil {
			return err
		}
		outcome := audit.Success
		if d.Result != "passed" {
			outcome = audit.Failure
		}
		slog.InfoContext(ctx, "a restore drill ended", "event", "drill.finished", "result", d.Result, "passed", len(passed), "failed", len(failed))
		return p.svc.audit.Record(ctx, tx, audit.Event{Action: "backup.drill.finish", TargetType: "restore_drill", TargetID: id.String(), Outcome: outcome,
			Details: map[string]any{"passed": passed, "failed": failed, "detail": detail}})
	})
}

// drillNode is where to restore a backup: a node with room for it that reaches
// the storage it is on.
func (p *Provisioner) drillNode(ctx context.Context, x store.RestoreDrillSample) (string, error) {
	q := store.New(p.svc.pool)
	nodes, err := q.CapacityNodes(ctx)
	if err != nil || len(nodes) == 0 { // none measured yet
		return x.Node, err
	}
	committed, err := q.NodeCommitments(ctx, pgtype.UUID{})
	if err != nil {
		return "", err
	}
	loads, err := p.svc.loadsOf(ctx, q, nodes, committed)
	if err != nil {
		return "", err
	}
	n := need{cores: drillCores, memoryMB: drillMemoryMB, spot: spot{vm: proxmox.VMBackup(x.Backup), archive: archiveOn(x.Backup), holder: x.Node}}
	storage, cpu, mem := p.svc.placing()
	to, wait := place(loads, n, storage, cpu, mem, p.svc.Now())
	if wait != "" {
		return "", errors.New("it could not be restored anywhere. " + wait)
	}
	return to.node, nil
}

// notInDrill are the parts of a container's or a VM's configuration that would
// reach outside it: mount points, shared folders, devices and further network
// cards, which the firewall rules say nothing about.
var notInDrill = regexp.MustCompile(`^(mp|dev|net|virtiofs|hostpci|usb|parallel)\d+$`)

// tryBackup restores one backup and tries it. It returns what is wrong with it,
// and whether it got as far as having it restored.
func (p *Provisioner) tryBackup(ctx context.Context, x store.RestoreDrillSample) (restored bool, err error) {
	svc, q := p.svc, store.New(p.svc.pool)
	node, err := p.drillNode(ctx, x)
	if err != nil {
		return false, err
	}
	vmid, err := svc.holdVMID(ctx, func(q *store.Queries, vmid int32) error {
		n, err := q.HoldDrillVMID(ctx, store.HoldDrillVMIDParams{ID: x.ID, Vmid: vmid, Node: node})
		if err == nil && n == 0 {
			err = errors.New("the drill's container id was given out twice")
		}
		return err
	})
	if err != nil {
		return false, err
	}
	ip, mac, err := network.AllocateApart(ctx, svc.pool, p.network, x.ID, func(q *store.Queries, ip netip.Addr, mac net.HardwareAddr) (int64, error) {
		return q.SetDrillAddress(ctx, store.SetDrillAddressParams{Ip: &ip, Mac: mac, ID: x.ID})
	})
	if err != nil {
		return false, err
	}
	pool, err := svc.drillPool()
	if err != nil {
		return false, err
	}
	if pool == p.pool {
		return false, errors.New("the resource pool for restore drills is the igloos' own; give dr.drill_pool another")
	}
	upid, err := svc.pve.Restore(ctx, proxmox.RestoreRequest{Node: node, VMID: vmid, Volid: x.Backup, Storage: p.storage, Pool: pool, Unique: true})
	if err == nil {
		err = svc.waitLong(ctx, upid, func() error { return nil })
	}
	if no := (*proxmox.Error)(nil); errors.As(err, &no) && no.Kind == proxmox.Denied {
		return false, fmt.Errorf("the backup could not be restored: %w. Run scripts/create-proxmox-role.sh again, so that Proxmox has the pool %s and Iglu may use it", err, pool)
	}
	if err != nil {
		return false, fmt.Errorf("the backup could not be restored: %w", err)
	}
	as := apart{tag: drillTag, hostname: "iglu-drill-" + strconv.Itoa(vmid), description: "Iglu restore drill " + x.ID.String()}
	if err := p.shutIn(ctx, x.ID, as, node, vmid, ip, mac); err != nil {
		return true, err
	}
	if err := q.DrillBooted(ctx, x.ID); err != nil {
		return true, err
	}
	if err := svc.task(ctx, func() (string, error) { return svc.pve.Start(ctx, node, vmid) }); err != nil {
		return true, fmt.Errorf("the restored igloo did not start: %w", err)
	}
	return true, p.readDrill(ctx, x.ID)
}

// drillPool is the resource pool of drills, apart from the igloos'.
func (s *Service) drillPool() (string, error) {
	pool := "iglu-drill"
	if s.Settings == nil {
		return pool, nil
	}
	return pool, s.Settings.Decode("dr.drill_pool", &pool)
}

// apart is how a copy of an igloo that is shut in is known on the cluster.
type apart struct{ tag, hostname, description string }

// shutIn turns a copy of an igloo, such as one a drill restored, into something
// of its own and closes it off, before it starts: it can talk to Iglu alone. One
// that keeps something that reaches outside is not started.
func (p *Provisioner) shutIn(ctx context.Context, id pgtype.UUID, as apart, node string, vmid int, ip netip.Addr, mac net.HardwareAddr) error {
	pve := p.svc.pve
	have, err := pve.Config(ctx, node, vmid)
	if err != nil {
		return err
	}
	vm := proxmox.IsVM(have)
	if passesGPU(have) { // Proxmox lets only root take it off
		if err := p.svc.setGPUs(ctx, node, vmid, pgtype.UUID{}, have); err != nil {
			return err
		}
		if have, err = pve.Config(ctx, node, vmid); err != nil {
			return err
		}
	}
	if !vm && p.svc.Drives != nil { // Proxmox lets only root take a bind mount off
		if host, err := p.svc.Drives.Hosts.For(node); err == nil {
			if _, err := host.Bind(ctx, hostapi.Binds{VMID: vmid, Binds: []hostapi.Bind{}}); err != nil {
				return fmt.Errorf("its drives could not be taken off: %w", err)
			}
			if have, err = pve.Config(ctx, node, vmid); err != nil {
				return err
			}
		}
	}
	if !vm && have["unprivileged"] != "1" {
		return errors.New("it is a privileged container; igloos must be unprivileged")
	}
	values := network.Guest(p.network, ip, mac, vm)
	for key, value := range map[string]string{
		nameKey(vm): as.hostname, "description": as.description,
		"onboot": "0", "tags": "iglu;" + as.tag, "cores": strconv.Itoa(drillCores), "memory": strconv.Itoa(drillMemoryMB),
	} {
		values.Set(key, value)
	}
	if !vm {
		values.Set("swap", "0")
	}
	if out := reachesOut(have); len(out) > 0 {
		values.Set("delete", strings.Join(out, ","))
	}
	if err := pve.Configure(ctx, node, vmid, values); err != nil {
		return fmt.Errorf("the restored igloo could not be set up: %w", err)
	}
	if have, err = pve.Config(ctx, node, vmid); err != nil {
		return err
	}
	if out := reachesOut(have); len(out) > 0 {
		return errors.New("the restored igloo still has " + strings.Join(out, ", ") + ", so it was not started")
	}
	if vm {
		if err := pve.AllowAddress(ctx, node, vmid, ip.String()); err != nil {
			return fmt.Errorf("the restored igloo's firewall could not be closed: %w", err)
		}
	}
	if _, err := network.Apply(ctx, pve, node, vmid, network.Apart(p.network, id)); err != nil {
		return fmt.Errorf("the restored igloo's firewall could not be closed: %w", err)
	}
	return nil
}

func reachesOut(config map[string]string) []string {
	var out []string
	for key := range config {
		if key != "net0" && notInDrill.MatchString(key) {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

// enrolled is what the agent of a copy that is shut in enrolled with.
type enrolled struct {
	ip          *netip.Addr
	fingerprint string
	control     []byte // sealed; nil until it did
}

// agentOf waits for a started copy's agent to enrol, and returns the way to it.
// read says how far it is; sealedFor is what its control token is sealed to.
func (p *Provisioner) agentOf(ctx context.Context, sealedFor []byte, read func() (enrolled, error)) (Agent, error) {
	svc := p.svc
	for deadline := time.Now().Add(p.drillWait); ; {
		x, err := read()
		if err != nil {
			return nil, err
		}
		if x.control != nil {
			if svc.Exposed != nil && svc.Exposed(ctx, *x.ip) {
				return nil, errExposed
			}
			control, err := svc.keys.Open(x.control, sealedFor)
			if err != nil {
				return nil, err
			}
			return svc.Dial(netip.AddrPortFrom(*x.ip, agentapi.Port), x.fingerprint, string(control)), nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the restored igloo started, but its agent did not enrol within %d minutes", int(p.drillWait.Minutes()))
		}
		if err := svc.pause(ctx); err != nil {
			return nil, err
		}
	}
}

// pause waits a moment before something is tried again.
func (s *Service) pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.retry):
		return nil
	}
}

// readDrill waits for the started container's agent to enrol, and lists the
// work folder through it.
func (p *Provisioner) readDrill(ctx context.Context, id pgtype.UUID) error {
	agent, err := p.agentOf(ctx, drillContext(id), func() (enrolled, error) {
		x, err := store.New(p.svc.pool).DrillSample(ctx, id)
		return enrolled{x.Ip, x.CertFingerprint, x.ControlSealed}, err
	})
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(p.svc.agentWait); ; {
		if _, err = agent.WorkFiles(ctx, ""); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the agent enrolled, but /home/dev/work could not be read: %w", err)
		}
		if err := p.svc.pause(ctx); err != nil {
			return err
		}
	}
}

// removeDrill deletes a sample's container, if it has one, and frees its
// address. It leaves alone what does not look like a drill's.
func (p *Provisioner) removeDrill(ctx context.Context, id pgtype.UUID) error {
	svc, q := p.svc, store.New(p.svc.pool)
	x, err := q.DrillSample(ctx, id)
	if err != nil || !x.Vmid.Valid {
		return err
	}
	vmid := int(x.Vmid.Int32)
	guests, err := svc.pve.Resources(ctx, "vm")
	if err != nil {
		return err
	}
	pool, err := svc.drillPool()
	if err != nil {
		return err
	}
	for _, g := range guests {
		if g.VMID != vmid {
			continue
		}
		if g.Pool != pool && !strings.Contains(g.Tags, drillTag) {
			return fmt.Errorf("container %d on %s is not in the pool %s, so the drill left it alone", vmid, g.Node, pool)
		}
		if g.Status == "running" {
			if err := svc.task(ctx, func() (string, error) { return svc.pve.Stop(ctx, g.Node, vmid) }); err != nil {
				return fmt.Errorf("the drill's container %d on %s could not be stopped: %w", vmid, g.Node, err)
			}
		}
		if err := svc.task(ctx, func() (string, error) { return svc.pve.Delete(ctx, g.Node, vmid) }); err != nil {
			return fmt.Errorf("the drill's container %d on %s could not be deleted: %w", vmid, g.Node, err)
		}
	}
	if x.Ip != nil {
		if err := q.ReleaseDrillIP(ctx, *x.Ip); err != nil {
			return err
		}
	}
	return q.ForgetDrillContainer(ctx, id)
}

// Drill is one restore drill, for Admin → Backups.
type Drill struct {
	store.RestoreDrill
	By      string // who asked for it; empty when scheduled
	Samples []store.RestoreDrillSample
}

// Drills are the latest restore drills, newest first.
func (s *Service) Drills(ctx context.Context, most int) ([]Drill, error) {
	q := store.New(s.pool)
	rows, err := q.LatestDrills(ctx, int32(most)) //nolint:gosec // G115: a small constant
	if err != nil {
		return nil, err
	}
	ids := make([]pgtype.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.RestoreDrill.ID
	}
	samples, err := q.DrillSamples(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]Drill, len(rows))
	for i, r := range rows {
		out[i] = Drill{RestoreDrill: r.RestoreDrill, By: r.RequestedByName}
		for _, x := range samples {
			if x.DrillID == r.RestoreDrill.ID {
				out[i].Samples = append(out[i].Samples, x)
			}
		}
	}
	return out, nil
}

// Slowest is how long the slowest restore that passed took, from the start until
// the work folder was read; zero when none did.
func (d Drill) Slowest() time.Duration {
	var most time.Duration
	for _, x := range d.Samples {
		if x.Result == "passed" {
			most = max(most, x.FinishedAt.Time.Sub(x.StartedAt.Time))
		}
	}
	return most
}
