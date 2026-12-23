package igloos

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/network"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// maxSwapMB caps swap at 4 GB (spec §12.2).
const maxSwapMB = 4096

// Provisioner builds the igloos waiting in the provision queue (spec §12.2):
// first in, first out, each on its own worker, and any number of Iglu
// instances can share the queue.
type Provisioner struct {
	svc     *Service
	network network.Config
	// pool and storage are the Proxmox resource pool igloos join and the
	// storage their disks go on ("" keeps the template's).
	pool, storage string
	// Workers is how many igloos are built at once by this instance.
	Workers int
	// Beat, if set, hears each turn of every worker and its error, as its
	// heartbeat (spec §19.1).
	Beat func(error)
	wake chan struct{}
	// drills is this server's restore drill and publishes its work on team
	// templates. drillWait is how long a copy of an igloo may take to enrol.
	drills, publishes beside
	drillWait         time.Duration
}

// NewProvisioner returns a Provisioner with four workers.
func NewProvisioner(svc *Service, net network.Config, pool, storage string) *Provisioner {
	return &Provisioner{
		svc: svc, network: net, pool: pool, storage: storage, Workers: 4,
		wake: make(chan struct{}, 1), drillWait: EnrolWindow,
	}
}

// Wake tells an idle worker that an igloo was queued.
func (p *Provisioner) Wake() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Run builds queued igloos until ctx ends. Idle workers look at the queue
// every five seconds, or at once when woken.
// shortcut: no admission control or placement yet; every queued igloo is
// built on its template's node as soon as a worker is free. Capacity
// admission (§12.9) and the placement scheduler (§15.3) replace this in P1.
func (p *Provisioner) Run(ctx context.Context) {
	for range p.Workers {
		go func() {
			for ctx.Err() == nil {
				took, err := p.Next(ctx)
				if err != nil {
					slog.Error("the provision queue cannot be read", "event", "provision.queue_failed", "error", err.Error())
				}
				if p.Beat != nil {
					p.Beat(err)
				}
				if took {
					continue
				}
				select {
				case <-ctx.Done():
				case <-p.wake:
				case <-time.After(5 * time.Second):
				}
			}
		}()
	}
}

// Next takes an enrolled igloo through its first configure to running; with
// none waiting, it takes the igloo that has been queued longest and builds it
// up to starting, where it waits to enrol (§12.3). An igloo that is almost
// ready goes first, so a burst does not make everybody wait for the whole
// queue. It reports whether there was one. A build that fails leaves the
// igloo in error with a readable reason, not an error here.
func (p *Provisioner) Next(ctx context.Context) (bool, error) {
	q := store.New(p.svc.pool)
	row, err := q.ClaimEnrolledIgloo(ctx)
	switch {
	case err == nil:
		b := &build{p: p, id: row.ID, status: "configuring", step: "agent"}
		if err := b.configure(ctx, row); err != nil {
			b.fail(ctx, err)
		} else {
			p.svc.ready(ctx, row.ID, row.ArchivedAt.Valid)
		}
		return true, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return false, err
	}
	claimed, err := q.ClaimQueuedIgloo(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	metrics.QueueWait.Observe(claimed.WaitedSeconds)
	b := &build{p: p, id: claimed.ID, status: claimed.Status, step: "plan"}
	if err := b.run(ctx); err != nil {
		b.fail(ctx, err)
	}
	return true, nil
}

// build is one igloo on its way through the steps.
type build struct {
	p      *Provisioner
	id     pgtype.UUID
	status string
	step   string
}

// errStopped means the igloo's status moved on without us (for example it was
// deleted or recovery gave up on it), so the build ends quietly.
var errStopped = errors.New("the igloo moved on")

// do runs one step and records how long it took (spec §12.2: provision-time
// histogram).
func (b *build) do(ctx context.Context, step, detail string, f func() error) error {
	b.step = step
	q := store.New(b.p.svc.pool)
	if err := q.SetIglooDetail(ctx, store.SetIglooDetailParams{ID: b.id, Status: b.status, Detail: detail}); err != nil {
		return err
	}
	// The step logs are the live console's Provisioning source (spec §19.5).
	slog.Info(detail, "event", "provision.step_started", "igloo_id", b.id.String(), "status", b.status, "step", step)
	start := time.Now()
	if err := f(); err != nil {
		return err
	}
	took := time.Since(start)
	metrics.ProvisionDuration.WithLabelValues(step).Observe(took.Seconds())
	slog.Info("step "+step+" done", "event", "provision.step_done", "igloo_id", b.id.String(), "status", b.status, "step", step, "ms", took.Milliseconds())
	return b.event(ctx, "provision.step", map[string]any{"step": step, "ms": took.Milliseconds()})
}

// copyingTemplate is an igloo's detail while its template is copied.
const copyingTemplate = "Copying the template"

// cloneTemplate begins a clone of a template. Proxmox locks a template while
// iglu-hostd has its disk mounted for a scan, so that is waited for.
func (b *build) cloneTemplate(ctx context.Context, req proxmox.CloneRequest) (string, error) {
	svc := b.p.svc
	say := func(detail string) error {
		return store.New(svc.pool).SetIglooDetail(ctx, store.SetIglooDetailParams{ID: b.id, Status: b.status, Detail: detail})
	}
	until := time.Now().Add(hostapi.ScanTimeout)
	for waited := false; ; waited = true {
		upid, err := svc.pve.Clone(ctx, req)
		if err == nil && waited {
			err = say(copyingTemplate)
		}
		if err == nil || !strings.Contains(err.Error(), "is locked") || time.Now().After(until) {
			return upid, err
		}
		if err := say("Waiting for the template, which is being scanned or backed up"); err != nil {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(copyRetry):
		}
	}
}

func (b *build) event(ctx context.Context, kind string, data map[string]any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return store.New(b.p.svc.pool).InsertIglooEvent(ctx, store.InsertIglooEventParams{IglooID: b.id, Kind: kind, DataJson: raw})
}

func (b *build) move(ctx context.Context, to string) error {
	n, err := store.New(b.p.svc.pool).MoveIglooStatus(ctx, store.MoveIglooStatusParams{ID: b.id, Status: to, ExpectedStatus: b.status})
	if err != nil {
		return err
	}
	if n == 0 {
		return errStopped
	}
	b.status = to
	return nil
}

// fail puts the igloo in error with the reason, or leaves it archived when it
// was being restored, and records which step broke.
func (b *build) fail(ctx context.Context, err error) {
	if errors.Is(err, errStopped) {
		return
	}
	// The server may be stopping, which is often why the step failed.
	ctx, done := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer done()
	reason := err.Error()
	slog.Error("an igloo could not be built", "event", "provision.failed", "igloo_id", b.id.String(), "step", b.step, "error", reason)
	q := store.New(b.p.svc.pool)
	now, dbErr := markError(ctx, q, b.id, reason, b.status)
	if dbErr == nil && now != "" {
		dbErr = b.event(ctx, "provision.failed", map[string]any{"step": b.step, "error": reason})
		b.p.svc.failed(ctx, b.id, now, reason)
		if errors.Is(err, network.ErrNoAddress) {
			b.p.svc.poolFull(ctx)
		}
	}
	if dbErr != nil {
		slog.Error("the igloo's failure was not recorded; recovery will catch it", "event", "provision.record_failed", "igloo_id", b.id.String(), "error", dbErr.Error())
	}
}

// sizes are the settings provisioning applies to the container.
type sizes struct {
	Cores    int  `json:"igloos.cores"`
	MemoryMB int  `json:"igloos.memory_mb"`
	DiskGB   int  `json:"igloos.disk_gb"`
	Docker   bool `json:"features.docker"`
}

func readSizes(raw []byte) (sizes, error) {
	var s sizes
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("the igloo's settings cannot be read: %w", err)
	}
	for key, v := range map[string]int{"igloos.cores": s.Cores, "igloos.memory_mb": s.MemoryMB, "igloos.disk_gb": s.DiskGB} {
		if v <= 0 {
			return s, fmt.Errorf("the igloo's settings have no %s", key)
		}
	}
	return s, nil
}

func (b *build) run(ctx context.Context) error {
	svc, pve := b.p.svc, b.p.svc.pve
	q := store.New(svc.pool)
	plan, err := q.ProvisionPlan(ctx, b.id)
	if err != nil {
		return err
	}
	// An emergency stop does not list an igloo being built, so the build asks
	// about its freeze, here and before the start (spec §15.1).
	if err := svc.frozen(ctx, plan.OwnerID, plan.TemplateID); err != nil {
		return err
	}
	size, err := readSizes(plan.SettingsJson)
	if err != nil {
		return err
	}
	tpl := "Template " + plan.TemplateID + " " + plan.TemplateVersion
	archived := plan.ArchivedAt.Valid // back from its archive (spec §12.8): it needs no template
	switch {
	case archived:
	case !plan.TemplateVmid.Valid:
		return errors.New(tpl + " is not registered")
	case plan.TemplateStatus.String == "blocked":
		return errors.New(tpl + " is blocked, so no new igloo can be made from it")
	}
	from, whose := int(plan.TemplateVmid.Int32), tpl
	var dup *CopyOf // the igloo whose disk it copies instead (spec §25.1)
	if plan.DuplicateFrom != nil && !plan.RestoreFrom.Valid {
		if err := json.Unmarshal(plan.DuplicateFrom, &dup); err != nil {
			return fmt.Errorf("what the igloo is copied from cannot be read: %w", err)
		}
		src, err := svc.Get(ctx, dup.Igloo)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		from, whose = int(src.Vmid.Int32), dup.Name // 0, which no container has, when it is gone
	}

	var node string
	if archived && plan.Vmid.Valid {
		err = b.do(ctx, "tidy", "Removing what the last try left", func() error {
			return svc.shed(ctx, b.id)
		})
		if err != nil {
			return err
		}
		plan.Vmid, plan.Ip = pgtype.Int4{}, nil
	}
	err = b.do(ctx, "address", "Choosing a number and an address", func() error {
		guests, err := pve.Resources(ctx, "vm")
		if err != nil {
			return err
		}
		for _, g := range guests {
			if g.VMID == from {
				node = g.Node
			}
		}
		if archived {
			node = plan.Node
		}
		if node == "" {
			return fmt.Errorf("%s: number %d is not on the cluster", whose, from)
		}
		if !plan.Vmid.Valid {
			vmid := int(plan.ArchiveVmid.Int32)
			if plan.ArchiveIsBackup { // its own number, which its backups are filed under
				err = svc.takeVMID(ctx, b.id, vmid, guests)
			} else {
				vmid, err = svc.AllocateVMID(ctx, b.id)
			}
			if err != nil {
				return err
			}
			plan.Vmid = pgtype.Int4{Int32: int32(vmid), Valid: true} //nolint:gosec // within the configured range
		}
		if plan.Ip == nil {
			var had netip.Addr
			if plan.ArchiveIp != nil {
				had = *plan.ArchiveIp
			}
			ip, mac, err := network.Allocate(ctx, svc.pool, b.p.network, b.id, had)
			if err != nil {
				return err
			}
			plan.Ip, plan.Mac = &ip, mac
		}
		return nil
	})
	if err != nil {
		return err
	}
	vmid := int(plan.Vmid.Int32)

	clone := proxmox.CloneRequest{
		Node: node, Template: from, NewID: vmid, Hostname: "iglu-" + plan.Name,
		Pool: b.p.pool, Storage: b.p.storage, Description: description(b.id, plan.Upn), VM: IsVM(plan.WorkspaceKind),
	}
	step, detail, create := "clone", copyingTemplate, func() (string, error) { return b.cloneTemplate(ctx, clone) }
	if dup != nil {
		detail = "Copying " + dup.Name
	}
	// Placement (spec §15.3) chose plan.Node at admission; a clone is made on
	// the template's node and moved there, a backup restored there directly.
	target := cmp.Or(plan.Node, node)
	if plan.RestoreFrom.Valid { // "Restore as new igloo" (spec §15.3)
		node = target
		step, detail, whose = "restore", "Restoring the backup", "The backup"
		if archived {
			detail = "Restoring, this may take a few minutes"
		}
		create = func() (string, error) {
			return pve.Restore(ctx, proxmox.RestoreRequest{
				Node: node, VMID: vmid, Volid: plan.RestoreFrom.String, Storage: b.p.storage, Pool: b.p.pool, Unique: true,
			})
		}
	}
	err = b.do(ctx, step, detail, func() error {
		if dup != nil {
			node, err = svc.copyDisk(ctx, copyTo{
				owner: plan.OwnerID, diskGB: size.DiskGB, details: map[string]any{"duplicate": b.id.String()},
				made: func(node string) error {
					return q.SetIglooNode(ctx, store.SetIglooNodeParams{ID: b.id, Node: node})
				},
				waiting: func() error {
					return q.SetIglooDetail(ctx, store.SetIglooDetailParams{ID: b.id, Status: b.status, Detail: detail})
				},
			}, *dup, clone)
			return err
		}
		upid, err := create()
		if err != nil {
			return err
		}
		if err := q.SetIglooNode(ctx, store.SetIglooNodeParams{ID: b.id, Node: node}); err != nil {
			return err
		}
		if plan.RestoreFrom.Valid {
			return svc.follow(ctx, b.id, b.status, detail, upid)
		}
		return pve.Wait(ctx, upid)
	})
	if err != nil {
		return err
	}
	// A copy or a backup brings the GPU of where it was taken.
	came, err := pve.Config(ctx, node, vmid)
	if err == nil {
		err = svc.setGPUs(ctx, node, vmid, pgtype.UUID{}, came)
	}
	if err != nil {
		return err
	}
	if target != node {
		err = b.do(ctx, "move", "Moving to "+target, func() error {
			upid, err := pve.Migrate(ctx, proxmox.MigrateRequest{Node: node, VMID: vmid, Target: target})
			if err == nil {
				err = pve.Wait(ctx, upid)
			}
			if err != nil {
				return err
			}
			node = target
			return q.SetIglooNode(ctx, store.SetIglooNodeParams{ID: b.id, Node: node})
		})
		if err != nil {
			return err
		}
	}

	var vm, grow bool
	err = b.do(ctx, "configure", "Setting size, network and tags", func() error {
		have, err := pve.Config(ctx, node, vmid)
		if err != nil {
			return err
		}
		// Proxmox says unprivileged must not be changed after creation, so a
		// privileged template is refused rather than converted.
		if vm = proxmox.IsVM(have); !vm && have["unprivileged"] != "1" {
			return errors.New(whose + " is a privileged container; igloos must be unprivileged")
		}
		if plan.ImportNode.Valid {
			if err := importable(have, vmid, size.DiskGB); err != nil {
				return err
			}
		}
		grow = tooSmall(size, have)
		if plan.ArchiveIsBackup && !isContainerOf(have, b.id, plan.ShortID.String) {
			return errOtherIgloos
		}
		values := guestConfig(b.p.network, plan, size, have)
		if plan.RestoreFrom.Valid { // the backup names the igloo it was taken of
			values.Set(nameKey(vm), "iglu-"+plan.Name)
			values.Set("description", description(b.id, plan.Upn))
		}
		return svc.setSize(ctx, node, vmid, size, have, values)
	})
	if err != nil {
		return err
	}

	err = b.do(ctx, "resize", "Growing the disk", func() error {
		if !grow { // the template's, or the backup's, is as large already
			return nil
		}
		upid, err := pve.Resize(ctx, node, vmid, proxmox.SystemDisk(vm), strconv.Itoa(size.DiskGB)+"G")
		if err != nil {
			return err
		}
		return pve.Wait(ctx, upid)
	})
	if err != nil {
		return err
	}

	if svc.Drives != nil {
		err = b.do(ctx, "drives", "Mounting drives", func() error {
			return svc.prepareDrives(ctx, b.id, plan.OwnerID, plan.TemplateID, plan.SettingsJson, node, vmid)
		})
		if err != nil {
			return err
		}
	}
	err = b.do(ctx, "firewall", "Closing the firewall", func() error {
		rules, err := svc.firewall(ctx, b.p.network, b.id, plan.WorkspaceKind, plan.SettingsJson)
		if err == nil && vm {
			err = pve.AllowAddress(ctx, node, vmid, plan.Ip.String())
		}
		if err == nil {
			_, err = network.Apply(ctx, pve, node, vmid, rules)
		}
		return err
	})
	if err != nil {
		return err
	}

	if err := b.move(ctx, "starting"); err != nil {
		return err
	}
	// Asked after the move: a stop that lists igloos from now on lists this one.
	if err := svc.frozen(ctx, plan.OwnerID, plan.TemplateID); err != nil {
		return err
	}
	err = b.do(ctx, "start", "Starting", func() error {
		have, err := pve.Config(ctx, node, vmid)
		if err == nil {
			err = svc.setGPUs(ctx, node, vmid, b.id, have)
		}
		if err == nil {
			err = svc.task(ctx, func() (string, error) { return pve.Start(ctx, node, vmid) })
		}
		return svc.release(ctx, b.id, err)
	})
	if err != nil {
		return err
	}
	if vm {
		err = b.do(ctx, "boot", "Waiting for the virtual machine to take its address", func() error {
			return svc.tookAddress(ctx, node, vmid, *plan.Ip)
		})
		if err != nil {
			return err
		}
	}
	svc.Drives.Started(ctx, node, vmid, b.id.String())
	// The igloo now enrols itself (§12.3); until it does it stays starting.
	return q.SetIglooDetail(ctx, store.SetIglooDetailParams{ID: b.id, Status: b.status, Detail: "Waiting for the igloo to check in"})
}

// errOtherIgloos is a backup filed under an igloo's container id that is not
// its own: the id was another's by then, so Iglu's database is older than the
// backup.
var errOtherIgloos = errors.New("the backup under this igloo's container id is of another igloo: this one was deleted after the time that Iglu's database is from")

// isContainerOf says whether a container's configuration is the igloo's, by the
// description or the tag Iglu gave it.
func isContainerOf(have map[string]string, id pgtype.UUID, short string) bool {
	return strings.Contains(have["description"], id.String()) ||
		slices.Contains(strings.Split(have["tags"], ";"), "iglu-"+short)
}

// description names the igloo and its owner on Proxmox, and nothing secret.
func description(id pgtype.UUID, upn string) string {
	return "Iglu igloo " + id.String() + " owner " + upn
}

// tagOf is the Proxmox tag of an igloo's owner.
func tagOf(owner pgtype.UUID) string {
	return "owner-" + strings.ReplaceAll(owner.String(), "-", "")[:8]
}

// nameKey is the configuration key of a guest's name, which is also its
// hostname.
func nameKey(vm bool) string {
	if vm {
		return "name"
	}
	return "hostname"
}

// guestConfig is everything step 2 of spec §12.2 sets on the container or VM.
func guestConfig(net network.Config, plan store.ProvisionPlanRow, size sizes, have map[string]string) url.Values {
	tags := "iglu;iglu-" + plan.ShortID.String + ";" + tagOf(plan.OwnerID)
	if plan.Practice { // an emergency stop's tag scope can drill on these alone (spec §29.3)
		tags += ";iglu-practice"
	}
	vm := proxmox.IsVM(have)
	v := network.Guest(net, *plan.Ip, plan.Mac, vm)
	v.Set("onboot", "0")
	v.Set("tags", tags)
	if vm { // a first start that upgrades packages takes minutes, and the template is patched (spec §12.7)
		v.Set("ciupgrade", "0")
	}
	maps.Copy(v, sizeConfig(size, have))
	return v
}

// tookAddress waits for a started VM's guest agent to report ip, the address
// cloud-init was given (spec §12.18). A VM that only reports others would
// never check in; one whose guest agent says nothing yet may still.
func (s *Service) tookAddress(ctx context.Context, node string, vmid int, ip netip.Addr) error {
	var others []string
	for deadline := time.Now().Add(s.agentWait); time.Now().Before(deadline); {
		if got, err := s.pve.Addresses(ctx, node, vmid); err == nil {
			if slices.Contains(got, ip.String()) {
				return nil
			}
			others = slices.DeleteFunc(got, func(a string) bool {
				addr, err := netip.ParseAddr(a)
				return err != nil || addr.IsLoopback() || addr.IsLinkLocalUnicast()
			})
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.retry):
		}
	}
	if len(others) > 0 {
		return fmt.Errorf("the virtual machine took the address %s instead of %s: its template does not take addresses from cloud-init", strings.Join(others, ", "), ip)
	}
	return nil
}

// sizeConfig is what the container or VM needs changed for its cores, memory
// and docker to match the settings; empty when they already do. The disk is not
// here: Proxmox can grow a disk but never shrink one. A VM has its own swap,
// and docker needs nothing from Proxmox in one.
func sizeConfig(size sizes, have map[string]string) url.Values {
	v := url.Values{}
	want := map[string]int{"cores": size.Cores, "memory": size.MemoryMB}
	vm := proxmox.IsVM(have)
	if !vm {
		want["swap"] = min(size.MemoryMB/2, maxSwapMB)
	}
	for key, want := range want {
		if have[key] != strconv.Itoa(want) {
			v.Set(key, strconv.Itoa(want))
		}
	}
	if vm {
		return v
	}
	switch {
	case size.Docker && !strings.Contains(have["features"], "nesting=1"):
		// keyctl=1 is setSize's: Proxmox lets only root@pam change it.
		v.Set("features", "nesting=1")
	case !size.Docker && have["features"] != "":
		v.Set("delete", "features")
	}
	return v
}

// setSize applies values, made for size from what the container has, and has
// the node's iglu-hostd set or clear keyctl=1, which docker needs and Proxmox
// lets no API token change (spec §12.2). On a node without a helper docker
// gets nesting=1 alone, which is logged. The container must be stopped.
func (s *Service) setSize(ctx context.Context, node string, vmid int, size sizes, have map[string]string, values url.Values) error {
	if proxmox.IsVM(have) {
		size.Docker = false // nothing to set for it on Proxmox
	}
	keyctl := strings.Contains(have["features"], "keyctl=1")
	setDocker := func() error {
		if s.Drives == nil {
			return hostapi.ErrNoHelper
		}
		host, err := s.Drives.Hosts.For(node)
		if err != nil {
			return err
		}
		return host.SetDocker(ctx, hostapi.Docker{VMID: vmid, On: size.Docker})
	}
	if keyctl && !size.Docker {
		if err := setDocker(); err != nil {
			return fmt.Errorf("docker could not be turned off: %w", err)
		}
		values.Del("delete") // the helper removed the flags, the only key ever deleted here
	}
	if len(values) > 0 {
		if err := s.pve.Configure(ctx, node, vmid, values); err != nil {
			return err
		}
	}
	if size.Docker && !keyctl {
		if err := setDocker(); err != nil {
			slog.WarnContext(ctx, "docker may not start containers in an igloo: its node's iglu-hostd did not set keyctl", "event", "igloo.keyctl_missing", "node", node, "vmid", vmid, "error", err.Error())
		}
	}
	return nil
}
