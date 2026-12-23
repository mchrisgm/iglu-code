package proxmox

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// fakeBackup is a backup the Fake holds: the container as it was.
type fakeBackup struct {
	Backup
	storage   string
	vm        bool
	config    url.Values
	disks     map[string]string
	protected bool
}

// BackupJobs implements API.
func (f *Fake) BackupJobs(_ context.Context) ([]BackupJob, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.runJobs()
	out := make([]BackupJob, 0, len(f.jobs))
	for _, id := range slices.Sorted(maps.Keys(f.jobs)) {
		out = append(out, BackupJob{ID: id, Comment: f.jobs[id].Get("comment")})
	}
	return out, nil
}

// Job returns the settings of one backup job, for tests.
func (f *Fake) Job(id string) (url.Values, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.jobs[id]
	return v, ok
}

// SetBackupJob implements API.
func (f *Fake) SetBackupJob(_ context.Context, id string, values url.Values, exists bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := "POST /cluster/backup"
	if _, ok := f.jobs[id]; ok != exists {
		return &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("backup job '%s' exists: %t", id, ok)}
	}
	f.jobs[id] = maps.Clone(values)
	f.runJobs()
	return nil
}

// runJobs gives each container a job names its first backup on the job's
// storage, as if the job had run once since it was made and a verify job after
// it, so mock mode has backups to show and restore. A container with the number
// of a deleted one is a new one. f.mu is held.
func (f *Fake) runJobs() {
	for _, id := range slices.Sorted(maps.Keys(f.jobs)) {
		storage := f.jobs[id].Get("storage")
		for _, part := range strings.Split(f.jobs[id].Get("vmid"), ",") {
			vmid, err := strconv.Atoi(part)
			if err != nil {
				continue
			}
			c, ok := f.containers[vmid]
			if !ok || c.backedUp[storage] {
				continue
			}
			at := time.Now().UTC() // after the container was made, as a real backup is
			f.backUp(c, storage, "", at)
			last := &f.backups[len(f.backups)-1]
			last.Verification, last.VerifiedAt = "ok", at
		}
	}
}

func (f *Fake) backUp(c *FakeContainer, storage, notes string, at time.Time) {
	if c.backedUp == nil {
		c.backedUp = map[string]bool{}
	}
	c.backedUp[storage] = true
	f.backups = append(f.backups, fakeBackup{
		Backup:  Backup{Volid: fmt.Sprintf("%s:backup/%s/%d/%s", storage, map[bool]string{false: "ct", true: "vm"}[c.VM], c.VMID, at.Format(time.RFC3339)), VMID: c.VMID, Time: at, Size: 2 << 30, Notes: notes},
		storage: storage, vm: c.VM, config: cloneValues(c.Config), disks: maps.Clone(c.Disks),
	})
}

// BackUp makes a backup of a container as if taken at that time, for tests.
func (f *Fake) BackUp(vmid int, storage string, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.backUp(f.containers[vmid], storage, "", at.UTC())
}

// Backup implements API: like vzdump, it stops a running container for a
// backup in stop mode and starts it again after.
func (f *Fake) Backup(_ context.Context, req BackupRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := "POST vzdump"
	c, err := f.container(op, req.Node, req.VMID)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(f.storages, func(r Resource) bool { return r.Storage == req.Storage && r.Node == req.Node }) {
		return "", &Error{Kind: Invalid, Op: op, Status: http.StatusBadRequest, Fields: map[string]string{"storage": "storage '" + req.Storage + "' does not exist"}}
	}
	f.backUp(c, req.Storage, req.Notes, time.Now().UTC())
	return f.startTask("vzdump", req.VMID, ""), nil
}

// AddBackupStorage adds a storage for backups, on every node when shared and
// on the first alone when not.
func (f *Fake) AddBackupStorage(name string, shared bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	nodes := []string{f.node}
	for _, n := range f.more {
		if shared {
			nodes = append(nodes, n.Node)
		}
	}
	for _, n := range nodes {
		f.storages = append(f.storages, Resource{ID: "storage/" + n + "/" + name, Type: "storage", Node: n, Storage: name, PluginType: "pbs", MaxDisk: 8 << 40, Disk: 1 << 40, Shared: Flag(shared)})
	}
}

// Protect sets or clears a backup's protected flag, for tests.
func (f *Fake) Protect(volid string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.backups {
		if f.backups[i].Volid == volid {
			f.backups[i].protected = on
		}
	}
}

// Verify records what a verify job found of a backup, for tests.
func (f *Fake) Verify(volid, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.backups {
		if f.backups[i].Volid == volid {
			f.backups[i].Verification, f.backups[i].VerifiedAt = state, time.Now().UTC()
		}
	}
}

// DeleteBackup implements API: it is done at once, so there is no task, and a
// protected backup is refused.
func (f *Fake) DeleteBackup(_ context.Context, node, storage, volid string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := "DELETE content"
	i := slices.IndexFunc(f.backups, func(b fakeBackup) bool { return b.Volid == volid && b.storage == storage })
	if i < 0 || !f.online(node) {
		return "", &Error{Kind: NotFound, Op: op, Status: http.StatusNotFound}
	}
	if f.backups[i].protected {
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: "can't remove protected volume " + volid}
	}
	f.backups = slices.Delete(f.backups, i, i+1)
	return "", nil
}

// DeleteBackupJob implements API.
func (f *Fake) DeleteBackupJob(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.jobs[id]; !ok {
		return &Error{Kind: NotFound, Op: "DELETE /cluster/backup/" + id, Status: http.StatusNotFound}
	}
	delete(f.jobs, id)
	return nil
}

// Backups implements API.
func (f *Fake) Backups(_ context.Context, node, storage string, vmid int) ([]Backup, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.online(node) {
		return nil, &Error{Kind: NotFound, Op: "GET content", Status: http.StatusNotFound}
	}
	var out []Backup
	for _, b := range f.backups {
		if (vmid == 0 || b.VMID == vmid) && b.storage == storage {
			out = append(out, b.Backup)
		}
	}
	return out, nil
}

// Restore implements API: like pct restore, it refuses an existing id
// without force, and a running container even with it.
func (f *Fake) Restore(_ context.Context, req RestoreRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	op := "POST restore"
	i := slices.IndexFunc(f.backups, func(b fakeBackup) bool { return b.Volid == req.Volid })
	if i < 0 || !f.online(req.Node) {
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: "unable to parse volume ID '" + req.Volid + "'"}
	}
	was, exists := f.containers[req.VMID]
	switch {
	case exists && !req.Force:
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("CT %d already exists on node '%s'", req.VMID, f.node)}
	case exists && was.Node != req.Node:
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("CT %d is on node '%s'", req.VMID, was.Node)}
	case exists && was.Status == "running":
		return "", &Error{Kind: Failed, Op: op, Status: http.StatusInternalServerError, Message: fmt.Sprintf("CT %d is running", req.VMID)}
	}
	b := f.backups[i]
	name := "hostname"
	if b.vm {
		name = "name"
	}
	f.containers[req.VMID] = &FakeContainer{VMID: req.VMID, VM: b.vm, Node: req.Node, Name: b.config.Get(name), Pool: req.Pool, Status: "stopped", Config: cloneValues(b.config), Disks: maps.Clone(b.disks)}
	ownCloudInit(f.containers[req.VMID].Config, req.VMID)
	return f.startTask(f.containers[req.VMID].task("restore"), req.VMID, ""), nil
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vs := range v {
		out[k] = append([]string(nil), vs...)
	}
	return out
}
