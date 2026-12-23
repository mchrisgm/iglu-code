package proxmox

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// BackupJob is one vzdump job of the cluster's backup schedule
// (/cluster/backup). Iglu reads back only the id and the comment, where it
// keeps a digest of what it asked for.
type BackupJob struct {
	ID      string `json:"id"`
	Comment string `json:"comment"`
}

// Backup is one backup of a guest on a backup storage.
type Backup struct {
	// Volid names the backup on its storage, such as
	// "pbs:backup/ct/20001/2026-12-17T02:14:00Z".
	Volid string
	VMID  int
	Time  time.Time
	Size  int64
	Notes string
	// Verification is what a Proxmox Backup Server verify job last found:
	// "ok", "failed", or empty when none has looked (and on other storage).
	Verification string
	// VerifiedAt is when that verify task began, zero when there was none.
	VerifiedAt time.Time
}

// BackupRequest backs one guest up to Storage with zstd compression.
type BackupRequest struct {
	Node, Storage string
	VMID          int
	// Mode is stop, suspend or snapshot.
	Mode string
	// Exclude are paths left out, from the guest's root.
	Exclude []string
	// Notes is one line kept with the backup, which Backup.Notes reads back.
	Notes string
}

// RestoreRequest restores a guest's backup onto VMID (spec §15.3), a
// container or a VM as Volid says. With Force an existing stopped guest of
// that id is replaced; with Unique the restored one gets a new MAC address.
type RestoreRequest struct {
	Node, Volid, Storage, Pool string
	VMID                       int
	Force, Unique              bool
}

// BackupJobs implements API.
func (c *Client) BackupJobs(ctx context.Context) ([]BackupJob, error) {
	var out []BackupJob
	return out, c.call(ctx, http.MethodGet, "/cluster/backup", nil, &out)
}

// SetBackupJob implements API: it creates the job, or replaces the settings
// of the one that exists.
func (c *Client) SetBackupJob(ctx context.Context, id string, values url.Values, exists bool) error {
	form := url.Values{}
	for k, v := range values {
		form[k] = v
	}
	if exists {
		return c.call(ctx, http.MethodPut, "/cluster/backup/"+url.PathEscape(id), form, nil)
	}
	form.Set("id", id)
	return c.call(ctx, http.MethodPost, "/cluster/backup", form, nil)
}

// DeleteBackupJob implements API.
func (c *Client) DeleteBackupJob(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodDelete, "/cluster/backup/"+url.PathEscape(id), nil, nil)
}

// Backups implements API.
func (c *Client) Backups(ctx context.Context, node, storage string, vmid int) ([]Backup, error) {
	var listed []struct {
		Volid string `json:"volid"`
		VMID  int    `json:"vmid"`
		Ctime int64  `json:"ctime"`
		Size  int64  `json:"size"`
		Notes string `json:"notes"`
		// Only Proxmox Backup Server storage sends it.
		Verification struct {
			State string `json:"state"`
			UPID  string `json:"upid"`
		} `json:"verification"`
	}
	path := "/nodes/" + url.PathEscape(node) + "/storage/" + url.PathEscape(storage) + "/content"
	query := url.Values{"content": {"backup"}}
	if vmid != 0 { // 0 asks for every guest's
		query.Set("vmid", strconv.Itoa(vmid))
	}
	if err := c.call(ctx, http.MethodGet, path, query, &listed); err != nil {
		return nil, err
	}
	out := make([]Backup, 0, len(listed))
	for _, l := range listed {
		out = append(out, Backup{Volid: l.Volid, VMID: l.VMID, Time: time.Unix(l.Ctime, 0).UTC(), Size: l.Size, Notes: l.Notes, Verification: l.Verification.State, VerifiedAt: began(l.Verification.UPID)})
	}
	return out, nil
}

// began is when a task began, which its id says:
// UPID:node:pid:pstart:task:starttime:type:id:user: on a Proxmox Backup Server,
// with the time in hexadecimal seconds. It is zero for anything else.
func began(upid string) time.Time {
	parts := strings.Split(upid, ":")
	if len(parts) < 9 || parts[0] != "UPID" {
		return time.Time{}
	}
	sec, err := strconv.ParseInt(parts[5], 16, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

// DeleteBackup implements API.
func (c *Client) DeleteBackup(ctx context.Context, node, storage, volid string) (string, error) {
	return c.task(ctx, http.MethodDelete, "/nodes/"+url.PathEscape(node)+"/storage/"+url.PathEscape(storage)+"/content/"+url.PathEscape(volid), nil)
}

// Backup implements API. remove=0 keeps the storage's own retention from
// deleting the guest's other backups, which would need more rights too.
func (c *Client) Backup(ctx context.Context, req BackupRequest) (string, error) {
	form := url.Values{
		"vmid": {strconv.Itoa(req.VMID)}, "storage": {req.Storage}, "mode": {req.Mode}, "compress": {"zstd"}, "remove": {"0"},
		"exclude-path": req.Exclude,
	}
	if req.Notes != "" {
		form.Set("notes-template", req.Notes)
	}
	return c.task(ctx, http.MethodPost, "/nodes/"+url.PathEscape(req.Node)+"/vzdump", form)
}

// VMBackup tells a VM's backup from a container's by its volume:
// "pbs:backup/vm/200/…" on a Proxmox Backup Server, and
// "nfs:backup/vzdump-qemu-200-….vma.zst" anywhere else.
func VMBackup(volid string) bool {
	return strings.Contains(volid, "/vm/") || strings.Contains(volid, "vzdump-qemu-")
}

// Restore implements API.
func (c *Client) Restore(ctx context.Context, req RestoreRequest) (string, error) {
	form := url.Values{"vmid": {strconv.Itoa(req.VMID)}, "ostemplate": {req.Volid}, "restore": {"1"}}
	kind, vm := "/lxc", VMBackup(req.Volid)
	if vm {
		form, kind = url.Values{"vmid": {strconv.Itoa(req.VMID)}, "archive": {req.Volid}}, "/qemu"
	}
	for k, v := range map[string]string{"storage": req.Storage, "pool": req.Pool} {
		if v != "" {
			form.Set(k, v)
		}
	}
	if req.Force {
		form.Set("force", "1")
	}
	if req.Unique {
		form.Set("unique", "1")
	}
	upid, err := c.task(ctx, http.MethodPost, "/nodes/"+url.PathEscape(req.Node)+kind, form)
	if err == nil {
		c.setVM(req.VMID, vm)
	}
	return upid, err
}
