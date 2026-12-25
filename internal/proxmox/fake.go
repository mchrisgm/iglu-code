package proxmox

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Fake is an in-memory Proxmox for mock mode and tests (spec §30): one node,
// a snapshot-capable storage, and containers whose tasks finish after Delay.
type Fake struct {
	// Delay is how long each task takes; mock mode sets a short one so the
	// dashboard shows the steps.
	Delay time.Duration
	// SnapshotCopies: the storage copies a VM's snapshot, as LVM-thin and Ceph
	// do and ZFS does not.
	SnapshotCopies bool
	// Address, if set, is the one every VM reports instead of the one it was
	// given.
	Address string

	mu         sync.Mutex
	node       string
	storages   []Resource
	containers map[int]*FakeContainer
	tasks      map[string]fakeTask
	seq        int
	jobs       map[string]url.Values
	backups    []fakeBackup
	// more are nodes beyond the first, added with AddNode.
	more []Resource
	// Migrated lists the guests moved by Migrate, as "vmid:from>to", with
	// "+" at the end for one that ran on meanwhile.
	Migrated []string
	ipsets   map[string][]IPSetEntry
	// ha holds the HA resources, by container.
	ha map[int]HAResource
}

// FakeContainer is what the Fake knows of one guest.
type FakeContainer struct {
	VMID int
	// VM is set on a virtual machine; every other guest is a container.
	VM        bool
	Node      string
	Name      string
	Pool      string
	Status    string // running or stopped
	Template  bool
	Config    url.Values
	Disks     map[string]string
	Snapshots []string
	notes     map[string]Snapshot
	configs   map[string]url.Values // each snapshot's configuration
	// RolledBack lists the snapshots rolled back to, in order.
	RolledBack []string
	// Firewall holds the firewall options and Rules its rules, in order.
	Firewall url.Values
	Rules    []Rule
	// Allowed is the one address a VM's network card may use.
	Allowed string
	// started is when it last started, for its uptime and traffic.
	started time.Time
	// backedUp holds the storages it has had a backup on.
	backedUp map[string]bool
}

type fakeTask struct {
	done time.Time
	err  string
}

// configID is Proxmox's pve-configid format, which snapshot names follow.
var configID = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]+$`)

// FakeNode is the Fake's one node.
const FakeNode = "pve-mock"

// FakeStorage is the fake's snapshot-capable storage, where mock igloo disks go.
const FakeStorage = "local-zfs"

// FakeBackupStorage is the backup server every node of the fake reaches.
const FakeBackupStorage = "pbs-mock"

// NewFake returns a Fake with storage "local-zfs" (zfspool), "local" (dir)
// and "pbs-mock" (pbs), and the given template container ids.
func NewFake(templates ...int) *Fake {
	f := &Fake{
		node: FakeNode,
		storages: []Resource{
			{ID: "storage/" + FakeNode + "/" + FakeStorage, Type: "storage", Node: FakeNode, Storage: FakeStorage, PluginType: "zfspool", MaxDisk: 2 << 40, Disk: 300 << 30},
			{ID: "storage/" + FakeNode + "/local", Type: "storage", Node: FakeNode, Storage: "local", PluginType: "dir"},
			{ID: "storage/" + FakeNode + "/" + FakeBackupStorage, Type: "storage", Node: FakeNode, Storage: FakeBackupStorage, PluginType: "pbs", Shared: true},
		},
		containers: map[int]*FakeContainer{},
		tasks:      map[string]fakeTask{},
		jobs:       map[string]url.Values{},
	}
	for _, id := range templates {
		f.AddTemplate(id)
	}
	return f
}

// AddTemplate adds a template container on the first node.
func (f *Fake) AddTemplate(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.containers[id] = &FakeContainer{VMID: id, Node: FakeNode, Name: "template-" + strconv.Itoa(id), Status: "stopped", Template: true, Config: url.Values{"unprivileged": {"1"}}, Disks: map[string]string{"rootfs": "8G"}}
}

// AddVMTemplate adds a VM template on the first node, as Packer builds one.
func (f *Fake) AddVMTemplate(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.containers[id] = &FakeContainer{VMID: id, VM: true, Node: FakeNode, Name: "template-" + strconv.Itoa(id), Status: "stopped", Template: true,
		Config: url.Values{"agent": {"1"}, "scsihw": {"virtio-scsi-single"}, "ide2": {"local-zfs:vm-" + strconv.Itoa(id) + "-cloudinit,media=cdrom"}},
		Disks:  map[string]string{"scsi0": "20G"}}
}

// AddNode adds a node with the same storages as the first, holding no
// containers, so mock mode and tests have a cluster of more than one node.
func (f *Fake) AddNode(name string, cores int, memGiB int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.more = append(f.more, Resource{ID: "node/" + name, Type: "node", Node: name, Status: "online",
		CPU: 0.05, MaxCPU: float64(cores), Mem: memGiB << 28, MaxMem: memGiB << 30, Uptime: 432000})
	f.storages = append(f.storages,
		Resource{ID: "storage/" + name + "/" + FakeStorage, Type: "storage", Node: name, Storage: FakeStorage, PluginType: "zfspool", MaxDisk: 2 << 40, Disk: 100 << 30, Shared: f.storages[0].Shared},
		Resource{ID: "storage/" + name + "/local", Type: "storage", Node: name, Storage: "local", PluginType: "dir"},
		Resource{ID: "storage/" + name + "/" + FakeBackupStorage, Type: "storage", Node: name, Storage: FakeBackupStorage, PluginType: "pbs", Shared: true})
}

// ShareStorage makes the igloo storage shared, as Ceph would be, so
// templates clone to any node and containers move without copying.
func (f *Fake) ShareStorage() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.storages {
		if f.storages[i].Storage == FakeStorage {
			f.storages[i].Shared = true
		}
	}
}

// online says whether a node exists and is online. Call with mu held.
func (f *Fake) online(node string) bool {
	if node == f.node {
		return true
	}
	i := slices.IndexFunc(f.more, func(r Resource) bool { return r.Node == node })
	return i >= 0 && f.more[i].Status == "online"
}

// Migrate implements API: like pct migrate, a running container moves only
// with restart, and the target must be another online node. A running VM
// moves online, unless a snapshot on local storage would have to go too.
func (f *Fake) Migrate(_ context.Context, req MigrateRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := "POST migrate"
	c, err := f.container(op, req.Node, req.VMID)
	if err != nil {
		return "", err
	}
	switch {
	case req.Target == req.Node || !f.online(req.Target):
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("target node '%s' is not online", req.Target)}
	case c.Status == "running" && (!c.VM || !req.Online):
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: "CT is running - use online migration or restart mode"}
	case c.hasPCI():
		return f.startTask("qmigrate", req.VMID, "migration aborted: cannot migrate VM "+strconv.Itoa(req.VMID)+" with local resources: hostpci0"), nil
	case c.Status == "running" && len(c.Snapshots) > 0 && !bool(f.storages[0].Shared):
		return f.startTask("qmigrate", req.VMID, "migration aborted: online storage migration not possible if non-replicated snapshot exists"), nil
	}
	c.Node = req.Target
	moved := fmt.Sprintf("%d:%s>%s", req.VMID, req.Node, req.Target)
	if c.Status == "running" {
		moved += "+"
	}
	f.Migrated = append(f.Migrated, moved)
	return f.startTask(c.task("migrate"), req.VMID, ""), nil
}

// disk is the size of the guest's first disk, such as "8G".
func (c *FakeContainer) disk() string { return c.Disks[SystemDisk(c.VM)] }

// task is the kind of a task Proxmox runs for the guest: vzstart or qmstart.
func (c *FakeContainer) task(what string) string {
	if c.VM {
		return "qm" + what
	}
	return "vz" + what
}

// Adopt moves a container's configuration to node, as moving its file in
// /etc/pve does after its node failed (spec §15.3): it ends up stopped there.
func (f *Fake) Adopt(vmid int, node string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.containers[vmid]
	if !ok {
		return fmt.Errorf("CT %d does not exist", vmid)
	}
	c.Node, c.Status = node, "stopped"
	return nil
}

// SetDocker sets or clears a container's nesting and keyctl flags, as
// iglu-hostd does as root on the node (spec §12.2).
func (f *Fake) SetDocker(vmid int, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.containers[vmid]
	if !ok {
		return fmt.Errorf("CT %d does not exist", vmid)
	}
	c.Config.Del("features")
	if on {
		c.Config.Set("features", "nesting=1,keyctl=1")
	}
	return nil
}

// PassGPUs gives a stopped guest the named cards of its node and takes any
// others away, as iglu-hostd does as root there (spec §12.17).
func (f *Fake) PassGPUs(vmid int, cards []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.containers[vmid]
	if !ok {
		return fmt.Errorf("CT %d does not exist", vmid)
	}
	if c.Status == "running" {
		return fmt.Errorf("CT %d is running", vmid)
	}
	maps.DeleteFunc(c.Config, func(k string, _ []string) bool { return passed.MatchString(k) })
	for i, card := range cards {
		if c.VM {
			c.Config.Set("hostpci"+strconv.Itoa(i), "mapping="+card+",pcie=1")
			continue
		}
		c.Config.Set("dev"+strconv.Itoa(i), "/dev/nvidia-"+card+",mode=0666")
	}
	return nil
}

// passed is a device of the node in a guest's configuration.
var passed = regexp.MustCompile(`^(hostpci|dev)\d+$`)

// hasPCI says whether a VM has a card of its node.
func (c *FakeContainer) hasPCI() bool { return c.Config.Has("hostpci0") }

// SetNodeStatus sets an added node's status: online or offline.
func (f *Fake) SetNodeStatus(name, status string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.more {
		if f.more[i].Node == name {
			f.more[i].Status = status
		}
	}
}

// Container returns a copy of one container, if it exists.
func (f *Fake) Container(vmid int) (FakeContainer, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.containers[vmid]
	if !ok {
		return FakeContainer{}, false
	}
	out := *c
	out.Config = url.Values{}
	for k, v := range c.Config {
		out.Config[k] = append([]string(nil), v...)
	}
	out.Disks = map[string]string{}
	for k, v := range c.Disks {
		out.Disks[k] = v
	}
	out.Snapshots = append([]string(nil), c.Snapshots...)
	out.RolledBack = append([]string(nil), c.RolledBack...)
	out.notes = nil
	out.Firewall = url.Values{}
	for k, v := range c.Firewall {
		out.Firewall[k] = append([]string(nil), v...)
	}
	out.Rules = append([]Rule(nil), c.Rules...)
	return out, true
}

// Resources implements API.
func (f *Fake) Resources(_ context.Context, kind string) ([]Resource, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch kind {
	case "storage":
		return append([]Resource(nil), f.storages...), nil
	case "node":
		return append([]Resource{{ID: "node/" + f.node, Type: "node", Node: f.node, Status: "online",
			CPU: 0.2 + 0.1*fakeWave(time.Now().Unix(), 300, 0), MaxCPU: 32, Mem: 40 << 30, MaxMem: 128 << 30,
			Disk: 300 << 30, MaxDisk: 2 << 40, Uptime: 864000}}, f.more...), nil
	case "vm":
		out := make([]Resource, 0, len(f.containers))
		now := time.Now()
		for _, c := range f.containers {
			kind := "lxc"
			if c.VM {
				kind = "qemu"
			}
			r := Resource{ID: kind + "/" + strconv.Itoa(c.VMID), Type: kind, Node: c.Node, VMID: c.VMID, Name: c.Name, Status: c.Status, Tags: c.Config.Get("tags"), Pool: c.Pool, Template: Flag(c.Template)}
			r.MaxCPU, _ = strconv.ParseFloat(c.Config.Get("cores"), 64)
			memMiB, _ := strconv.ParseInt(c.Config.Get("memory"), 10, 64)
			diskGiB, _ := strconv.ParseInt(strings.TrimSuffix(c.disk(), "G"), 10, 64)
			r.MaxMem, r.MaxDisk = memMiB<<20, diskGiB<<30
			r.Disk = r.MaxDisk / 4
			if c.Status == "running" {
				// Live values move every few seconds, as a busy container's would; the
				// byte counters grow with the time since it started.
				t, up := now.Unix(), int64(now.Sub(c.started).Seconds())
				r.Uptime = up
				r.CPU = 0.05 + 0.5*fakeWave(t+int64(c.VMID), 40, 0)
				r.Mem = int64(float64(r.MaxMem) * (0.3 + 0.3*fakeWave(t+int64(c.VMID), 120, 1)))
				r.NetIn, r.NetOut = up*40_000, up*8_000
				r.DiskRead, r.DiskWrite = up*20_000, up*60_000
			}
			out = append(out, r)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].VMID < out[j].VMID })
		return out, nil
	}
	return nil, &Error{Kind: Invalid, Op: "GET /cluster/resources", Fields: map[string]string{"type": "unknown kind " + kind}}
}

// container finds a container on node. Call with mu held.
func (f *Fake) container(op, node string, vmid int) (*FakeContainer, error) {
	c, ok := f.containers[vmid]
	if !ok || node != c.Node {
		return nil, &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("Configuration file 'nodes/%s/lxc/%d.conf' does not exist", node, vmid)}
	}
	return c, nil
}

// startTask records a task that finishes after Delay. Call with mu held.
func (f *Fake) startTask(kind string, vmid int, failure string) string {
	f.seq++
	upid := fmt.Sprintf("UPID:%s:%08X:00000000:%08X:%s:%d:mock@pve!iglu:", f.node, f.seq, f.seq, kind, vmid)
	f.tasks[upid] = fakeTask{done: time.Now().Add(f.Delay), err: failure}
	return upid
}

// Clone implements API.
func (f *Fake) Clone(_ context.Context, req CloneRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := "POST clone"
	tpl, err := f.container(op, req.Node, req.Template)
	if err != nil {
		return "", err
	}
	if tpl.VM != req.VM {
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("Configuration file for %d does not exist: VM %t", req.Template, req.VM)}
	}
	if _, taken := f.containers[req.NewID]; taken {
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("CT %d already exists on node '%s'", req.NewID, f.node)}
	}
	from := tpl.Config
	switch {
	case req.Snapshot != "" && !slices.Contains(tpl.Snapshots, req.Snapshot):
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("snapshot '%s' does not exist", req.Snapshot)}
	case req.Snapshot != "" && tpl.VM && !f.SnapshotCopies:
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("Full clone feature is not supported for a snapshot of '%s:vm-%d-disk-0' (scsi0)", FakeStorage, req.Template)}
	case tpl.configs[req.Snapshot] != nil: // else one a test put there
		from = tpl.configs[req.Snapshot]
	case req.Snapshot == "" && tpl.Status == "running" && !tpl.VM:
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: "Full clone of a running container is only possible from a snapshot"}
	}
	for k := range from {
		if strings.HasPrefix(k, "mp") && strings.HasPrefix(from.Get(k), "/") {
			return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: "unable to clone mount point '" + k + "' (type bind)"}
		}
	}
	cfg := copyValues(from)
	if req.VM {
		cfg.Set("name", req.Hostname)
	} else {
		cfg.Set("hostname", req.Hostname)
	}
	ownCloudInit(cfg, req.NewID)
	cfg.Set("description", req.Description)
	disks := map[string]string{}
	for k, v := range tpl.Disks {
		disks[k] = v
		cfg.Del(k) // a snapshot's configuration names its disks
	}
	f.containers[req.NewID] = &FakeContainer{VMID: req.NewID, VM: tpl.VM, Node: tpl.Node, Name: req.Hostname, Pool: req.Pool, Status: "stopped", Config: cfg, Disks: disks}
	return f.startTask(tpl.task("clone"), req.Template, ""), nil
}

// MakeTemplate implements API.
func (f *Fake) MakeTemplate(_ context.Context, node string, vmid int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op, why := "POST template", ""
	c, err := f.container(op, node, vmid)
	switch {
	case err != nil:
		return "", err
	case c.Template:
		why = "you can't convert a template to a template"
	case len(c.Snapshots) > 0:
		why = "unable to create template, because CT contains snapshots"
	case c.Status == "running":
		why = "you can't convert a running CT to template"
	}
	if why != "" {
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: why}
	}
	c.Template = true
	return "", nil
}

// Configure implements API.
func (f *Fake) Configure(_ context.Context, node string, vmid int, values url.Values) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("PUT config", node, vmid)
	if err != nil {
		return err
	}
	// Like Proxmox for an API token: feature flags other than nesting are
	// root@pam's alone.
	for _, flag := range strings.Split(values.Get("features"), ",") {
		if name, _, _ := strings.Cut(flag, "="); flag != "" && name != "nesting" {
			return &Error{Kind: Denied, Op: "PUT config", Status: http.StatusForbidden, Message: "changing feature flags (except nesting) is only allowed for root@pam"}
		}
	}
	if slices.Contains(values["delete"], "features") && strings.Contains(c.Config.Get("features"), "keyctl=1") {
		return &Error{Kind: Denied, Op: "PUT config", Status: http.StatusForbidden, Message: "changing feature flags (except nesting) is only allowed for root@pam"}
	}
	for _, k := range append(slices.Collect(maps.Keys(values)), strings.Split(strings.Join(values["delete"], ","), ",")...) {
		if passed.MatchString(k) {
			return &Error{Kind: Denied, Op: "PUT config", Status: http.StatusForbidden, Message: "changing " + k + " is only allowed for root@pam"}
		}
	}
	for _, k := range []string{"hostname", "swap", "features", "unprivileged"} {
		if c.VM && values.Has(k) {
			return &Error{Kind: Invalid, Op: "PUT config", Status: http.StatusBadRequest, Fields: map[string]string{k: "property is not defined in schema and the schema does not allow additional properties"}}
		}
	}
	for k, v := range values {
		if k == "delete" {
			for _, gone := range strings.Split(strings.Join(v, ","), ",") {
				c.Config.Del(gone)
			}
			continue
		}
		c.Config[k] = append([]string(nil), v...)
	}
	return nil
}

// Config implements API.
func (f *Fake) Config(_ context.Context, node string, vmid int) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("GET config", node, vmid)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(c.Config))
	for k := range c.Config {
		out[k] = c.Config.Get(k)
	}
	for disk, size := range c.Disks {
		out[disk] = diskEntry(vmid, disk, size)
	}
	return out, nil
}

// diskEntry is a disk as pct.conf and qemu-server.conf list it: volume,size=….
func diskEntry(vmid int, disk, size string) string {
	if disk == "scsi0" {
		disk = "disk-0"
	}
	return "local:vm-" + strconv.Itoa(vmid) + "-" + disk + ",size=" + size
}

// ownCloudInit gives a new VM a drive for cloud-init of its own, as Proxmox
// does when it clones or restores one.
func ownCloudInit(cfg url.Values, vmid int) {
	if cfg.Has("ide2") {
		cfg.Set("ide2", FakeStorage+":vm-"+strconv.Itoa(vmid)+"-cloudinit,media=cdrom")
	}
}

// CopiesSnapshot implements API: not unless a test says so, as on ZFS.
func (f *Fake) CopiesSnapshot(_ context.Context, node string, vmid int, snapshot string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("GET feature", node, vmid)
	if err == nil && !slices.Contains(c.Snapshots, snapshot) {
		err = &Error{Kind: Failed, Op: "GET feature", Status: http.StatusInternalServerError, Message: "snapshot '" + snapshot + "' does not exist"}
	}
	return f.SnapshotCopies, err
}

// SnapshotConfig implements API.
func (f *Fake) SnapshotConfig(_ context.Context, node string, vmid int, snapshot string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("GET config", node, vmid)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(c.Snapshots, snapshot) {
		return nil, &Error{Kind: Failed, Op: "GET config", Status: http.StatusInternalServerError, Message: fmt.Sprintf("snapshot '%s' does not exist", snapshot)}
	}
	out := map[string]string{}
	for k, v := range c.configs[snapshot] {
		out[k] = v[0]
	}
	return out, nil
}

func copyValues(from url.Values) url.Values {
	to := make(url.Values, len(from))
	for k, v := range from {
		to[k] = slices.Clone(v)
	}
	return to
}

// Resize implements API.
func (f *Fake) Resize(_ context.Context, node string, vmid int, disk, size string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("PUT resize", node, vmid)
	if err != nil {
		return "", err
	}
	have, ok := c.Disks[disk]
	if !ok {
		return "", &Error{Kind: Invalid, Op: "PUT resize", Status: http.StatusBadRequest, Message: "disk '" + disk + "' does not exist"}
	}
	if gb(size) < gb(have) {
		return "", &Error{Kind: Failed, Op: "PUT resize", Status: http.StatusInternalServerError, Message: "shrinking disks is not supported"}
	}
	c.Disks[disk] = size
	return f.startTask("resize", vmid, ""), nil
}

// gb reads a size such as "20G".
func gb(size string) int {
	n, _ := strconv.Atoi(strings.TrimSuffix(size, "G"))
	return n
}

// Start implements API.
func (f *Fake) Start(_ context.Context, node string, vmid int) (string, error) {
	return f.setStatus("POST start", "start", node, vmid, "running")
}

// Running implements API.
func (f *Fake) Running(_ context.Context, node string, vmid int) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("GET status", node, vmid)
	return err == nil && c.Status == "running", err
}

// Shutdown implements API.
func (f *Fake) Shutdown(_ context.Context, node string, vmid int, _ time.Duration) (string, error) {
	return f.setStatus("POST shutdown", "shutdown", node, vmid, "stopped")
}

// Stop implements API.
func (f *Fake) Stop(_ context.Context, node string, vmid int) (string, error) {
	return f.setStatus("POST stop", "stop", node, vmid, "stopped")
}

func (f *Fake) setStatus(op, kind, node string, vmid int, status string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container(op, node, vmid)
	if err != nil {
		return "", err
	}
	if c.Template {
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: "you can't start a CT if it's a template"}
	}
	if status == "stopped" && c.Status == status && !c.VM {
		return "", nil
	}
	if status == "running" && c.Status != "running" {
		c.started = time.Now()
	}
	c.Status = status
	return f.startTask(c.task(kind), vmid, ""), nil
}

// Snapshot implements API.
func (f *Fake) Snapshot(_ context.Context, node string, vmid int, name, description string) (string, error) {
	return f.snapshot(node, vmid, name, description, false)
}

// SnapshotRAM implements API. Like Proxmox, it leaves the memory out for a
// stopped VM.
func (f *Fake) SnapshotRAM(_ context.Context, node string, vmid int, name, description string) (string, error) {
	return f.snapshot(node, vmid, name, description, true)
}

func (f *Fake) snapshot(node string, vmid int, name, description string, ram bool) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("POST snapshot", node, vmid)
	if err != nil {
		return "", err
	}
	if ram && !c.VM {
		return "", &Error{Kind: Invalid, Op: "POST snapshot", Status: http.StatusBadRequest, Fields: map[string]string{"vmstate": "property is not defined in schema"}}
	}
	for _, s := range c.Snapshots {
		if s == name {
			return "", &Error{Kind: Failed, Op: "POST snapshot", Status: http.StatusInternalServerError, Message: fmt.Sprintf("snapshot name '%s' already used", name)}
		}
	}
	if !configID.MatchString(name) || len(name) > 40 {
		return "", &Error{Kind: Failed, Op: "POST snapshot", Status: http.StatusBadRequest, Message: "snapname: invalid configuration ID '" + name + "'"}
	}
	if ram && c.Status == "running" && c.hasPCI() {
		return f.startTask("qmsnapshot", vmid, "cannot save the state of a VM with a passed-through device"), nil
	}
	c.Snapshots = append(c.Snapshots, name)
	if c.notes == nil {
		c.notes = map[string]Snapshot{}
	}
	c.notes[name] = Snapshot{Name: name, Description: description, RAM: ram && c.Status == "running", Time: time.Now().UTC().Truncate(time.Second)}
	if c.configs == nil {
		c.configs = map[string]url.Values{}
	}
	c.configs[name] = copyValues(c.Config)
	for disk, size := range c.Disks {
		c.configs[name].Set(disk, diskEntry(vmid, disk, size))
	}
	return f.startTask(c.task("snapshot"), vmid, ""), nil
}

// Rollback implements API.
func (f *Fake) Rollback(_ context.Context, node string, vmid int, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("POST rollback", node, vmid)
	if err != nil {
		return "", err
	}
	// As on ZFS, the storage Iglu recommends: only the most recent snapshot.
	switch i := slices.Index(c.Snapshots, name); {
	case i < 0:
		return "", &Error{Kind: Failed, Op: "POST rollback", Status: http.StatusInternalServerError, Message: fmt.Sprintf("can't rollback, snapshot '%s' does not exist", name)}
	case i < len(c.Snapshots)-1:
		return "", &Error{Kind: Failed, Op: "POST rollback", Status: http.StatusInternalServerError, Message: fmt.Sprintf("can't rollback, '%s' is not most recent snapshot", name)}
	}
	c.Status = "stopped"
	if c.notes[name].RAM {
		c.Status, c.started = "running", time.Now()
	}
	c.RolledBack = append(c.RolledBack, name)
	return f.startTask(c.task("rollback"), vmid, ""), nil
}

// Snapshots implements API.
func (f *Fake) Snapshots(_ context.Context, node string, vmid int) ([]Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("GET snapshot", node, vmid)
	if err != nil {
		return nil, err
	}
	out := make([]Snapshot, 0, len(c.Snapshots))
	for _, name := range c.Snapshots {
		s, ok := c.notes[name]
		if !ok {
			s = Snapshot{Name: name}
		}
		out = append(out, s)
	}
	return out, nil
}

// DeleteSnapshot implements API.
func (f *Fake) DeleteSnapshot(_ context.Context, node string, vmid int, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("DELETE snapshot", node, vmid)
	if err != nil {
		return "", err
	}
	i := slices.Index(c.Snapshots, name)
	if i < 0 {
		return "", &Error{Kind: Failed, Op: "DELETE snapshot", Status: http.StatusInternalServerError, Message: fmt.Sprintf("snapshot '%s' does not exist", name)}
	}
	c.Snapshots = slices.Delete(c.Snapshots, i, i+1)
	delete(c.notes, name)
	return f.startTask(c.task("delsnapshot"), vmid, ""), nil
}

// Delete implements API.
func (f *Fake) Delete(_ context.Context, node string, vmid int) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("DELETE", node, vmid)
	if err != nil {
		return "", err
	}
	if c.Status == "running" {
		return "", &Error{Kind: Failed, Op: "DELETE", Status: http.StatusInternalServerError, Message: fmt.Sprintf("CT %d is running - destroy failed", vmid)}
	}
	delete(f.containers, vmid)
	delete(f.ha, vmid) // purge=1 also drops its HA resource
	return f.startTask(c.task("destroy"), vmid, ""), nil
}

// Wait implements API.
func (f *Fake) Wait(ctx context.Context, upid string) error {
	f.mu.Lock()
	t, ok := f.tasks[upid]
	f.mu.Unlock()
	if !ok {
		return &Error{Kind: NotFound, Op: "task " + upid, Status: http.StatusNotFound}
	}
	select {
	case <-ctx.Done():
		return &Error{Kind: Unavailable, Op: "task " + upid, Err: ctx.Err()}
	case <-time.After(time.Until(t.done)):
	}
	if t.err != "" {
		return &Error{Kind: TaskFailed, Op: "task " + upid, Message: t.err}
	}
	return nil
}

// Addresses implements API: a running VM reports the address cloud-init gave
// it, and its own loopback.
func (f *Fake) Addresses(_ context.Context, node string, vmid int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("GET agent", node, vmid)
	if err != nil {
		return nil, err
	}
	if !c.VM || c.Status != "running" {
		return nil, &Error{Kind: Failed, Op: "GET agent", Status: http.StatusInternalServerError, Message: fmt.Sprintf("VM %d is not running", vmid)}
	}
	ip, _, _ := strings.Cut(strings.TrimPrefix(c.Config.Get("ipconfig0"), "ip="), "/")
	return []string{"127.0.0.1", cmp.Or(f.Address, ip)}, nil
}

// AllowAddress implements API.
func (f *Fake) AllowAddress(_ context.Context, node string, vmid int, ip string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("POST firewall/ipset", node, vmid)
	if err != nil {
		return err
	}
	c.Allowed = ip
	return nil
}

// FirewallOptions implements API.
func (f *Fake) FirewallOptions(_ context.Context, node string, vmid int, values url.Values) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("PUT firewall/options", node, vmid)
	if err != nil {
		return err
	}
	if c.Firewall == nil {
		c.Firewall = url.Values{}
	}
	for k, v := range values {
		c.Firewall[k] = append([]string(nil), v...)
	}
	return nil
}

// FirewallRules implements API.
func (f *Fake) FirewallRules(_ context.Context, node string, vmid int) ([]Rule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("GET firewall/rules", node, vmid)
	if err != nil {
		return nil, err
	}
	out := append([]Rule(nil), c.Rules...)
	for i := range out {
		out[i].Pos = i
	}
	return out, nil
}

// AddFirewallRule implements API. Like Proxmox, it puts the new rule first.
func (f *Fake) AddFirewallRule(_ context.Context, node string, vmid int, rule Rule) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("POST firewall/rules", node, vmid)
	if err != nil {
		return err
	}
	rule.Pos = 0
	c.Rules = append([]Rule{rule}, c.Rules...)
	return nil
}

// DeleteFirewallRule implements API.
func (f *Fake) DeleteFirewallRule(_ context.Context, node string, vmid int, pos int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("DELETE firewall/rules", node, vmid)
	if err != nil {
		return err
	}
	if pos < 0 || pos >= len(c.Rules) {
		return &Error{Kind: Failed, Op: "DELETE firewall/rules", Status: http.StatusInternalServerError, Message: fmt.Sprintf("no rule at position %d", pos)}
	}
	c.Rules = append(c.Rules[:pos], c.Rules[pos+1:]...)
	return nil
}

// fakeRRD is each timeframe's sample period and count, as Proxmox kept them
// before version 9: small enough for a quick demo page.
var fakeRRD = map[string][2]int64{"hour": {60, 60}, "day": {1800, 70}, "week": {10800, 70}}

// RRDData implements API with smooth made-up series that depend only on the
// container and the time, so two reads in a row agree (spec §30). A stopped
// container uses no CPU, memory or network; its disk stays.
func (f *Fake) RRDData(_ context.Context, node string, vmid int, timeframe string) ([]RRDPoint, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.container("GET rrddata", node, vmid)
	if err != nil {
		return nil, err
	}
	period, ok := fakeRRD[timeframe]
	if !ok {
		return nil, &Error{Kind: Invalid, Op: "GET rrddata", Fields: map[string]string{"timeframe": "value '" + timeframe + "' does not have a value in the enumeration 'hour, day, week, month, year'"}}
	}
	cores, _ := strconv.ParseFloat(c.Config.Get("cores"), 64)
	memMiB, _ := strconv.ParseFloat(c.Config.Get("memory"), 64)
	diskGiB, _ := strconv.ParseFloat(strings.TrimSuffix(c.disk(), "G"), 64)
	maxMem, maxDisk := memMiB*(1<<20), diskGiB*(1<<30)
	running := 0.0
	if c.Status == "running" {
		running = 1
	}
	step, count := period[0], period[1]
	end := step * (time.Now().Unix() / step)
	out := make([]RRDPoint, 0, count)
	for t := end - step*(count-1); t <= end; t += step {
		wave := func(every, phase float64) float64 { return (1 + math.Sin(float64(t)/every+float64(vmid)+phase)) / 2 }
		v := func(x float64) *float64 { return &x }
		out = append(out, RRDPoint{
			Time: t, CPU: v(running * (0.05 + 0.4*wave(900, 0)*wave(5400, 1))), MaxCPU: v(cores),
			Mem: v(running * maxMem * (0.3 + 0.3*wave(3600, 2))), MaxMem: v(maxMem),
			Disk: v(maxDisk * (0.25 + 0.02*wave(86400, 3))), MaxDisk: v(maxDisk),
			NetIn: v(running * 40e3 * wave(600, 4)), NetOut: v(running * 8e3 * wave(700, 5)),
			DiskRead: v(running * 20e3 * wave(1200, 6)), DiskWrite: v(running * 60e3 * wave(800, 7)),
		})
	}
	return out, nil
}

// fakeWave is a smooth value between 0 and 1 that repeats every 2π×every seconds.
func fakeWave(t int64, every, phase float64) float64 {
	return (1 + math.Sin(float64(t)/every+phase)) / 2
}

var _ API = (*Fake)(nil)
var _ API = (*Client)(nil)

// IPSet implements API. Every IPSet exists, empty until something is added.
func (f *Fake) IPSet(_ context.Context, name string) ([]IPSetEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]IPSetEntry(nil), f.ipsets[name]...), nil
}

// IPSets implements API.
func (f *Fake) IPSets(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(maps.Keys(f.ipsets)), nil
}

// CreateIPSet implements API. Like Proxmox, it refuses a set already there.
func (f *Fake) CreateIPSet(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.ipsets[name]; ok {
		return &Error{Kind: Failed, Op: "POST ipset", Status: http.StatusInternalServerError, Message: "IPSet " + name + " already exists"}
	}
	if f.ipsets == nil {
		f.ipsets = map[string][]IPSetEntry{}
	}
	f.ipsets[name] = []IPSetEntry{}
	return nil
}

// AddToIPSet implements API. Like Proxmox, it refuses an entry already there.
func (f *Fake) AddToIPSet(_ context.Context, name string, entry IPSetEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.ipsets[name] {
		if e.CIDR == entry.CIDR {
			return &Error{Kind: Failed, Op: "POST ipset", Status: http.StatusInternalServerError, Message: entry.CIDR + " is already in " + name}
		}
	}
	if f.ipsets == nil {
		f.ipsets = map[string][]IPSetEntry{}
	}
	f.ipsets[name] = append(f.ipsets[name], entry)
	return nil
}

// DeleteFromIPSet implements API.
func (f *Fake) DeleteFromIPSet(_ context.Context, name, cidr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := slices.IndexFunc(f.ipsets[name], func(e IPSetEntry) bool { return e.CIDR == cidr })
	if i < 0 {
		return &Error{Kind: NotFound, Op: "DELETE ipset", Status: http.StatusInternalServerError, Message: cidr + " is not in " + name}
	}
	f.ipsets[name] = slices.Delete(f.ipsets[name], i, i+1)
	return nil
}
