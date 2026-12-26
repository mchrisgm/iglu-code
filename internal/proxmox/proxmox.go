// Package proxmox is Iglu's only way to the Proxmox VE API (spec §12.1).
// Everything else uses the API interface, so no other package builds Proxmox
// URLs, and mock mode swaps in the Fake.
//
// The calls were checked against the Proxmox VE 9 API schema
// (pve-docs/api-viewer/apidoc.js) and the API wiki page; see D-117.
package proxmox

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// API is what Iglu asks of Proxmox. Calls that start a Proxmox task return its
// UPID; Wait follows one to its end.
type API interface {
	// Resources lists cluster resources of one kind: vm, storage or node.
	Resources(ctx context.Context, kind string) ([]Resource, error)
	// Clone full-clones a container or a VM into a new one: a template, or an
	// igloo. A container must be stopped or have a snapshot to copy, and
	// Proxmox refuses one that binds a folder of its node.
	Clone(ctx context.Context, req CloneRequest) (string, error)
	// The calls below take a guest by its id, whether it is a container or a
	// virtual machine (VM, spec §12.18): the client finds out which.

	// Configure changes a guest's configuration. Proxmox applies it at once,
	// or for a VM's hardware at its next start, and starts no task.
	Configure(ctx context.Context, node string, vmid int, values url.Values) error
	// Config reads a guest's current configuration, each value as text.
	Config(ctx context.Context, node string, vmid int) (map[string]string, error)
	// CopiesSnapshot says whether a VM can be cloned from one of its snapshots:
	// LVM-thin and Ceph copy one, ZFS only the disk as it is.
	CopiesSnapshot(ctx context.Context, node string, vmid int, snapshot string) (bool, error)
	// SnapshotConfig reads the configuration a guest had at a snapshot.
	SnapshotConfig(ctx context.Context, node string, vmid int, snapshot string) (map[string]string, error)
	// Resize grows a guest's disk (rootfs, mpN or scsi0) to size, such as "20G".
	Resize(ctx context.Context, node string, vmid int, disk, size string) (string, error)
	Start(ctx context.Context, node string, vmid int) (string, error)
	// Running tells whether a guest runs now. Resources may be ten seconds
	// behind, so whoever acts on a guest being off asks this.
	Running(ctx context.Context, node string, vmid int) (bool, error)
	// Shutdown asks the guest to shut down, and stops it after timeout. For a
	// container that is off already it starts no task, and neither does Stop.
	Shutdown(ctx context.Context, node string, vmid int, timeout time.Duration) (string, error)
	// Stop stops the guest at once, without a clean shutdown, and ends
	// any shutdown task still running for it.
	Stop(ctx context.Context, node string, vmid int) (string, error)
	Snapshot(ctx context.Context, node string, vmid int, name, description string) (string, error)
	// SnapshotRAM takes a snapshot of a running VM with its memory, so its
	// programs run on after a rollback (spec §12.18). Containers have none.
	SnapshotRAM(ctx context.Context, node string, vmid int, name, description string) (string, error)
	// Rollback returns a guest to a snapshot, stopping it first if it runs; a
	// VM returned to a snapshot with its memory runs afterwards. On ZFS only
	// the most recent snapshot can be rolled back to.
	Rollback(ctx context.Context, node string, vmid int, name string) (string, error)
	// Snapshots lists a guest's snapshots, oldest first.
	Snapshots(ctx context.Context, node string, vmid int) ([]Snapshot, error)
	DeleteSnapshot(ctx context.Context, node string, vmid int, name string) (string, error)
	// MakeTemplate turns a stopped container without snapshots into a
	// template, for good. The task id is empty when Proxmox did it at once.
	MakeTemplate(ctx context.Context, node string, vmid int) (string, error)
	// Delete destroys a stopped guest and removes it from every job.
	Delete(ctx context.Context, node string, vmid int) (string, error)
	// Wait returns once the task has ended, with an error if it failed.
	Wait(ctx context.Context, upid string) error

	// Addresses are the network addresses a running VM's guest agent reports.
	Addresses(ctx context.Context, node string, vmid int) ([]string, error)

	// FirewallOptions changes a guest's firewall options (enable,
	// ipfilter, policy_in, policy_out and so on).
	FirewallOptions(ctx context.Context, node string, vmid int, values url.Values) error
	// AllowAddress makes ip the one address a VM's network card may use. For a
	// container Proxmox takes it from the configuration.
	AllowAddress(ctx context.Context, node string, vmid int, ip string) error
	// FirewallRules lists a guest's firewall rules in order.
	FirewallRules(ctx context.Context, node string, vmid int) ([]Rule, error)
	AddFirewallRule(ctx context.Context, node string, vmid int, rule Rule) error
	DeleteFirewallRule(ctx context.Context, node string, vmid int, pos int) error
	// IPSet lists a cluster IPSet's entries, such as iglu_services (§7.2).
	IPSet(ctx context.Context, name string) ([]IPSetEntry, error)
	AddToIPSet(ctx context.Context, name string, entry IPSetEntry) error
	// IPSets names the cluster IPSets; CreateIPSet makes an empty one.
	IPSets(ctx context.Context) ([]string, error)
	CreateIPSet(ctx context.Context, name string) error
	DeleteFromIPSet(ctx context.Context, name, cidr string) error

	// RRDData reads a guest's statistics over a timeframe (hour, day or
	// week), averaged over each sample's period, oldest first.
	RRDData(ctx context.Context, node string, vmid int, timeframe string) ([]RRDPoint, error)

	// BackupJobs lists the cluster's vzdump jobs (spec §15.3).
	BackupJobs(ctx context.Context) ([]BackupJob, error)
	// SetBackupJob creates a vzdump job, or replaces an existing one's settings.
	SetBackupJob(ctx context.Context, id string, values url.Values, exists bool) error
	DeleteBackupJob(ctx context.Context, id string) error
	// Backups lists a guest's backups on a backup storage, as node sees it.
	Backups(ctx context.Context, node, storage string, vmid int) ([]Backup, error)
	// DeleteBackup removes one backup volume. The task id is empty when
	// Proxmox did it at once.
	DeleteBackup(ctx context.Context, node, storage, volid string) (string, error)
	// Backup makes one backup of a guest now, a task: vzdump. It prunes nothing.
	Backup(ctx context.Context, req BackupRequest) (string, error)
	// Restore restores a guest's backup, a task.
	Restore(ctx context.Context, req RestoreRequest) (string, error)
	// Migrate moves a guest to another node; it returns the task.
	Migrate(ctx context.Context, req MigrateRequest) (string, error)

	// HAResources lists the guests under the Proxmox HA manager.
	HAResources(ctx context.Context) ([]HAResource, error)
	// AddHAResource puts a guest under the HA manager, requested
	// started or stopped.
	AddHAResource(ctx context.Context, vmid int, state string) error
	DeleteHAResource(ctx context.Context, vmid int) error
}

// Timeframes are the RRDData timeframes Iglu asks for (spec §19.3).
var Timeframes = []string{"hour", "day", "week"}

// RRDPoint is one sample of a container's statistics. A nil value is a gap:
// Proxmox leaves out what it did not record.
type RRDPoint struct {
	// Time is the start of the sample, in Unix seconds.
	Time int64 `json:"time"`
	// CPU is the share of the container's cores in use, 0 to 1; MaxCPU is
	// how many cores it has.
	CPU    *float64 `json:"cpu"`
	MaxCPU *float64 `json:"maxcpu"`
	// Mem, MaxMem, Disk and MaxDisk are bytes.
	Mem     *float64 `json:"mem"`
	MaxMem  *float64 `json:"maxmem"`
	Disk    *float64 `json:"disk"`
	MaxDisk *float64 `json:"maxdisk"`
	// NetIn, NetOut, DiskRead and DiskWrite are bytes per second.
	NetIn     *float64 `json:"netin"`
	NetOut    *float64 `json:"netout"`
	DiskRead  *float64 `json:"diskread"`
	DiskWrite *float64 `json:"diskwrite"`
}

// Snapshot is one snapshot of a guest.
type Snapshot struct {
	Name        string
	Description string
	// RAM is set on a VM's snapshot that holds its memory.
	RAM bool
	// Time is when it was taken; zero if Proxmox did not say.
	Time time.Time
}

// IPSetEntry is one address or network in a cluster IPSet.
type IPSetEntry struct {
	CIDR    string `json:"cidr"`
	Comment string `json:"comment,omitempty"`
	// NoMatch is 1 on an entry that excludes its addresses from the set.
	NoMatch int `json:"nomatch,omitempty"`
}

// Rule is one firewall rule of a guest. Empty fields match anything.
type Rule struct {
	Pos     int    `json:"pos"`
	Type    string `json:"type"`   // in or out
	Action  string `json:"action"` // ACCEPT, DROP or REJECT
	Proto   string `json:"proto,omitempty"`
	Source  string `json:"source,omitempty"`
	Dest    string `json:"dest,omitempty"`
	Dport   string `json:"dport,omitempty"`
	Comment string `json:"comment,omitempty"`
	Enable  int    `json:"enable,omitempty"`
}

// form is the rule as POST parameters, without its position.
func (r Rule) form() url.Values {
	v := url.Values{"type": {r.Type}, "action": {r.Action}, "enable": {strconv.Itoa(r.Enable)}}
	for k, val := range map[string]string{"proto": r.Proto, "source": r.Source, "dest": r.Dest, "dport": r.Dport, "comment": r.Comment} {
		if val != "" {
			v.Set(k, val)
		}
	}
	return v
}

// Resource is one entry of /cluster/resources.
type Resource struct {
	ID string `json:"id"`
	// Type is lxc for a container and qemu for a VM.
	Type   string `json:"type"`
	Node   string `json:"node,omitempty"`
	VMID   int    `json:"vmid,omitempty"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status,omitempty"`
	// Tags is the guest's tags separated by semicolons, as Proxmox gives them.
	Tags string `json:"tags,omitempty"`
	Pool string `json:"pool,omitempty"`
	// Storage and PluginType describe a storage: its id and its kind.
	Storage    string `json:"storage,omitempty"`
	PluginType string `json:"plugintype,omitempty"`
	// The usage of a node or guest. CPU is the share of MaxCPU in use; Disk
	// and MaxDisk are a guest's root disk (a storage's own size for a
	// storage). NetIn, NetOut, DiskRead and DiskWrite count bytes since the
	// guest started, so a rate needs two samples. Verified against
	// pve-manager PVE/API2/Cluster.pm, the resources method's returns.
	CPU       float64 `json:"cpu,omitempty"`
	MaxCPU    float64 `json:"maxcpu,omitempty"`
	Mem       int64   `json:"mem,omitempty"`
	MaxMem    int64   `json:"maxmem,omitempty"`
	Disk      int64   `json:"disk,omitempty"`
	MaxDisk   int64   `json:"maxdisk,omitempty"`
	NetIn     int64   `json:"netin,omitempty"`
	NetOut    int64   `json:"netout,omitempty"`
	DiskRead  int64   `json:"diskread,omitempty"`
	DiskWrite int64   `json:"diskwrite,omitempty"`
	Uptime    int64   `json:"uptime,omitempty"`
	// Template marks a guest that is a template; Shared a storage every
	// node reaches (spec §15.3, placement).
	Template Flag `json:"template,omitempty"`
	Shared   Flag `json:"shared,omitempty"`
}

// Flag is a Proxmox boolean, which the API sends as 0 or 1 (or true or false).
type Flag bool

// UnmarshalJSON implements json.Unmarshaler.
func (b *Flag) UnmarshalJSON(raw []byte) error {
	*b = string(raw) == "1" || string(raw) == "true"
	return nil
}

// CloneRequest is a full clone of a template into a pool.
type CloneRequest struct {
	Node     string
	Template int
	// VM says that Template is a virtual machine.
	VM bool
	// Snapshot is the snapshot of Template to copy; empty is its disk now.
	Snapshot string
	NewID    int
	Hostname string
	Pool     string
	// Storage is the target storage; empty keeps the template's.
	Storage     string
	Description string
}

// MigrateRequest moves a guest to another node (pct migrate or qm migrate,
// spec §15.3). A container is stopped: Iglu stops and starts it itself
// around the move (D-248). Online moves a running VM without a stop, with
// its local disks.
type MigrateRequest struct {
	Node   string
	VMID   int
	Target string
	Online bool
}

// Kind says what went wrong, so callers can act without reading messages.
type Kind int

const (
	// Unavailable means Proxmox could not be reached, or kept failing, after the
	// retries.
	Unavailable Kind = iota + 1
	// Denied means the API token is wrong or lacks a privilege.
	Denied
	// NotFound means no such node, container, storage or task.
	NotFound
	// Invalid means Proxmox refused a parameter; Fields says which.
	Invalid
	// Failed means Proxmox refused the call for another reason, such as a lock
	// or an id already taken.
	Failed
	// TaskFailed means a task ended without success.
	TaskFailed
)

// Error is every error this package returns.
type Error struct {
	Kind   Kind
	Op     string
	Status int // the HTTP status, when Proxmox answered
	// Message is Proxmox's own wording, or the task's exit status.
	Message string
	Fields  map[string]string
	Err     error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("proxmox " + e.Op + ": ")
	switch {
	case e.Message != "":
		b.WriteString(e.Message)
	case e.Err != nil:
		b.WriteString(e.Err.Error())
	default:
		b.WriteString(http.StatusText(e.Status))
	}
	for k, v := range e.Fields {
		fmt.Fprintf(&b, "; %s: %s", k, v)
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Err }

// Config is how to reach Proxmox.
type Config struct {
	// URL is the API's address, such as https://pve1.firm.example:8006.
	URL string
	// TokenID is <user>@<realm>!<token name>; Secret is its value.
	TokenID, Secret string
	VerifyTLS       bool
	// CAFile, if set, is a PEM bundle trusted for Proxmox's certificate
	// instead of the system roots.
	CAFile string
	// CA is the same as text, for the certificate that the first start trusted
	// (home spec §45.3). CAFile wins.
	CA string
}

const (
	callTimeout = 10 * time.Second
	taskTimeout = 10 * time.Minute
	// maxOutage is how long Wait looks past a Proxmox that does not answer.
	// Its tasks go on while its web service or another node restarts.
	maxOutage = 2 * time.Minute
	tries     = 3
)

// Client talks to the Proxmox API over HTTPS with an API token.
type Client struct {
	base string
	auth string
	http *http.Client
	tls  *tls.Config
	// backoff is the wait before the second try, doubled before the third;
	// poll is the wait between task status checks; outage is maxOutage. Tests
	// shorten them.
	backoff, poll, outage time.Duration
	// vms are the VMs Proxmox last listed; every other guest is a container.
	mu  sync.Mutex
	vms map[int]bool
}

// New returns a client. It does not contact Proxmox.
func New(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("proxmox: the API address must be an https URL such as https://pve1.firm.example:8006")
	}
	if cfg.TokenID == "" || cfg.Secret == "" {
		return nil, errors.New("proxmox: an API token id and secret are needed")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if !cfg.VerifyTLS {
		tlsConfig.InsecureSkipVerify = true //nolint:gosec // the admin turned off cluster.pve_verify_tls, a four-eyes setting (D-117)
	}
	pem := []byte(cfg.CA)
	if cfg.CAFile != "" {
		if pem, err = os.ReadFile(cfg.CAFile); err != nil {
			return nil, fmt.Errorf("proxmox: reading the CA bundle: %w", err)
		}
	}
	if cfg.CAFile != "" || cfg.CA != "" {
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("proxmox: the CA bundle holds no PEM certificate")
		}
		tlsConfig.RootCAs = roots
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsConfig
	return &Client{
		base:    strings.TrimRight(u.String(), "/") + "/api2/json",
		auth:    "PVEAPIToken=" + cfg.TokenID + "=" + cfg.Secret,
		tls:     tlsConfig,
		http:    &http.Client{Timeout: callTimeout, Transport: metrics.Transport{Next: transport, System: metrics.To(metrics.Proxmox)}},
		backoff: 500 * time.Millisecond,
		poll:    time.Second,
		outage:  maxOutage,
	}, nil
}

// lxc is the path of one container, and qemu of one VM: Proxmox has the same
// calls under both.
func lxc(node string, vmid int) string {
	return "/nodes/" + url.PathEscape(node) + "/lxc/" + strconv.Itoa(vmid)
}

func qemu(node string, vmid int) string {
	return "/nodes/" + url.PathEscape(node) + "/qemu/" + strconv.Itoa(vmid)
}

// isVM tells whether Proxmox last listed the guest as a VM; setVM records it
// for one Iglu makes.
func (c *Client) isVM(vmid int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.vms[vmid]
}

func (c *Client) setVM(vmid int, vm bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.vms == nil {
		c.vms = map[int]bool{}
	}
	c.vms[vmid] = vm
}

// missing tells a call about a guest that has no configuration of that kind.
func missing(err error) bool {
	var pe *Error
	return errors.As(err, &pe) && strings.HasPrefix(pe.Message, "Configuration file ") && strings.Contains(pe.Message, "does not exist")
}

// guest makes a call under a guest's path. One Proxmox does not have as the
// kind Iglu took it for, such as a VM that another server made, is looked up
// and tried once more: the first call did nothing.
func (c *Client) guest(ctx context.Context, method, node string, vmid int, sub string, params url.Values, out any) error {
	path := map[bool]func(string, int) string{false: lxc, true: qemu}
	vm := c.isVM(vmid)
	err := c.call(ctx, method, path[vm](node, vmid)+sub, params, out)
	if !missing(err) {
		return err
	}
	if _, lookup := c.Resources(ctx, "vm"); lookup != nil || c.isVM(vmid) == vm {
		return err
	}
	return c.call(ctx, method, path[!vm](node, vmid)+sub, params, out)
}

// guestTask is guest for a call that answers with a UPID.
func (c *Client) guestTask(ctx context.Context, method, node string, vmid int, sub string, form url.Values) (string, error) {
	var upid string
	if err := c.guest(ctx, method, node, vmid, sub, form, &upid); err != nil {
		return "", err
	}
	return upid, nil
}

// Resources implements API.
func (c *Client) Resources(ctx context.Context, kind string) ([]Resource, error) {
	var out []Resource
	if err := c.call(ctx, http.MethodGet, "/cluster/resources", url.Values{"type": {kind}}, &out); err != nil {
		return nil, err
	}
	if kind == "vm" {
		vms := map[int]bool{}
		for _, r := range out {
			if r.Type == "qemu" {
				vms[r.VMID] = true
			}
		}
		c.mu.Lock()
		c.vms = vms
		c.mu.Unlock()
	}
	return out, nil
}

// Clone implements API.
func (c *Client) Clone(ctx context.Context, req CloneRequest) (string, error) {
	form := url.Values{"newid": {strconv.Itoa(req.NewID)}, "full": {"1"}}
	for k, v := range map[string]string{"pool": req.Pool, "storage": req.Storage, "description": req.Description, "snapname": req.Snapshot} {
		if v != "" {
			form.Set(k, v)
		}
	}
	path, name := lxc(req.Node, req.Template), "hostname"
	if req.VM {
		path, name = qemu(req.Node, req.Template), "name"
	}
	form.Set(name, req.Hostname)
	upid, err := c.task(ctx, http.MethodPost, path+"/clone", form)
	if err == nil {
		c.setVM(req.NewID, req.VM)
	}
	return upid, err
}

// Migrate implements API: POST /nodes/{node}/{lxc|qemu}/{vmid}/migrate.
func (c *Client) Migrate(ctx context.Context, req MigrateRequest) (string, error) {
	form := url.Values{"target": {req.Target}}
	if req.Online {
		form.Set("online", "1")
		form.Set("with-local-disks", "1")
	}
	return c.guestTask(ctx, http.MethodPost, req.Node, req.VMID, "/migrate", form)
}

// MakeTemplate implements API: POST /nodes/{node}/{lxc|qemu}/{vmid}/template.
func (c *Client) MakeTemplate(ctx context.Context, node string, vmid int) (string, error) {
	return c.guestTask(ctx, http.MethodPost, node, vmid, "/template", nil)
}

// Configure implements API.
func (c *Client) Configure(ctx context.Context, node string, vmid int, values url.Values) error {
	return c.guest(ctx, http.MethodPut, node, vmid, "/config", values, nil)
}

// Config implements API.
func (c *Client) Config(ctx context.Context, node string, vmid int) (map[string]string, error) {
	return c.config(ctx, node, vmid, "/config")
}

// CopiesSnapshot implements API: GET /nodes/{node}/qemu/{vmid}/feature.
func (c *Client) CopiesSnapshot(ctx context.Context, node string, vmid int, snapshot string) (bool, error) {
	var out struct {
		HasFeature Flag `json:"hasFeature"`
	}
	err := c.guest(ctx, http.MethodGet, node, vmid, "/feature?"+url.Values{"feature": {"copy"}, "snapname": {snapshot}}.Encode(), nil, &out)
	return bool(out.HasFeature), err
}

// SnapshotConfig implements API.
func (c *Client) SnapshotConfig(ctx context.Context, node string, vmid int, snapshot string) (map[string]string, error) {
	return c.config(ctx, node, vmid, "/config?snapshot="+url.QueryEscape(snapshot))
}

func (c *Client) config(ctx context.Context, node string, vmid int, path string) (map[string]string, error) {
	var raw map[string]any
	if err := c.guest(ctx, http.MethodGet, node, vmid, path, nil, &raw); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = fmt.Sprint(v)
	}
	return out, nil
}

// Resize implements API.
func (c *Client) Resize(ctx context.Context, node string, vmid int, disk, size string) (string, error) {
	return c.guestTask(ctx, http.MethodPut, node, vmid, "/resize", url.Values{"disk": {disk}, "size": {size}})
}

// Start implements API.
func (c *Client) Start(ctx context.Context, node string, vmid int) (string, error) {
	return c.guestTask(ctx, http.MethodPost, node, vmid, "/status/start", nil)
}

// Running implements API.
func (c *Client) Running(ctx context.Context, node string, vmid int) (bool, error) {
	var st struct{ Status string }
	err := c.guest(ctx, http.MethodGet, node, vmid, "/status/current", nil, &st)
	return st.Status == "running", err
}

// Shutdown implements API.
func (c *Client) Shutdown(ctx context.Context, node string, vmid int, timeout time.Duration) (string, error) {
	form := url.Values{"timeout": {strconv.Itoa(int(timeout.Seconds()))}, "forceStop": {"1"}}
	return c.off(ctx, node, vmid, "/status/shutdown", form)
}

// off starts a task that leaves the guest off. Proxmox refuses it for a
// container that is off, and lists such a one as running for up to 10 seconds.
func (c *Client) off(ctx context.Context, node string, vmid int, sub string, form url.Values) (string, error) {
	upid, err := c.guestTask(ctx, http.MethodPost, node, vmid, sub, form)
	if e := (*Error)(nil); errors.As(err, &e) && strings.TrimSpace(e.Message) == fmt.Sprintf("CT %d not running", vmid) {
		return "", nil
	}
	return upid, err
}

// Stop implements API: POST status/stop, with overrule-shutdown so a
// shutdown under way does not hold it up.
func (c *Client) Stop(ctx context.Context, node string, vmid int) (string, error) {
	return c.off(ctx, node, vmid, "/status/stop", url.Values{"overrule-shutdown": {"1"}})
}

// Snapshot implements API.
func (c *Client) Snapshot(ctx context.Context, node string, vmid int, name, description string) (string, error) {
	return c.guestTask(ctx, http.MethodPost, node, vmid, "/snapshot", url.Values{"snapname": {name}, "description": {description}})
}

// SnapshotRAM implements API. Only a VM's snapshot takes vmstate.
func (c *Client) SnapshotRAM(ctx context.Context, node string, vmid int, name, description string) (string, error) {
	return c.guestTask(ctx, http.MethodPost, node, vmid, "/snapshot", url.Values{"snapname": {name}, "description": {description}, "vmstate": {"1"}})
}

// Rollback implements API.
func (c *Client) Rollback(ctx context.Context, node string, vmid int, name string) (string, error) {
	return c.guestTask(ctx, http.MethodPost, node, vmid, "/snapshot/"+url.PathEscape(name)+"/rollback", nil)
}

// Snapshots implements API. Proxmox lists them as a tree, each naming its
// parent, with the pseudo-snapshot "current" for the running state; the
// order is the chain from the oldest to current's parent, then any off it.
func (c *Client) Snapshots(ctx context.Context, node string, vmid int) ([]Snapshot, error) {
	var listed []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Parent      string `json:"parent"`
		SnapTime    int64  `json:"snaptime"`
		VMState     Flag   `json:"vmstate"`
	}
	if err := c.guest(ctx, http.MethodGet, node, vmid, "/snapshot", nil, &listed); err != nil {
		return nil, err
	}
	parent := map[string]string{}
	byName := map[string]Snapshot{}
	for _, l := range listed {
		parent[l.Name] = l.Parent
		if l.Name == "current" {
			continue
		}
		s := Snapshot{Name: l.Name, Description: l.Description, RAM: bool(l.VMState)}
		if l.SnapTime > 0 {
			s.Time = time.Unix(l.SnapTime, 0).UTC()
		}
		byName[l.Name] = s
	}
	var chain []Snapshot
	for name := parent["current"]; name != ""; name = parent[name] {
		s, ok := byName[name]
		if !ok {
			break
		}
		chain = append([]Snapshot{s}, chain...)
		delete(byName, name)
	}
	rest := make([]Snapshot, 0, len(byName))
	for _, s := range byName {
		rest = append(rest, s)
	}
	sort.Slice(rest, func(i, j int) bool {
		return rest[i].Time.Before(rest[j].Time) || rest[i].Time.Equal(rest[j].Time) && rest[i].Name < rest[j].Name
	})
	return append(chain, rest...), nil
}

// DeleteSnapshot implements API.
func (c *Client) DeleteSnapshot(ctx context.Context, node string, vmid int, name string) (string, error) {
	return c.guestTask(ctx, http.MethodDelete, node, vmid, "/snapshot/"+url.PathEscape(name), nil)
}

// Delete implements API.
func (c *Client) Delete(ctx context.Context, node string, vmid int) (string, error) {
	return c.guestTask(ctx, http.MethodDelete, node, vmid, "", url.Values{"purge": {"1"}})
}

// Wait polls the task until it stops, for at most ten minutes, also while
// Proxmox does not answer for a moment.
func (c *Client) Wait(ctx context.Context, upid string) error {
	node, err := nodeOf(upid)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, taskTimeout)
	defer cancel()
	path := "/nodes/" + url.PathEscape(node) + "/tasks/" + url.PathEscape(upid) + "/status"
	// A task that ends with warnings is done, but Proxmox also only warns when it
	// deletes a guest and a disk of it stays.
	deletes := strings.HasSuffix(strings.Split(upid, ":")[5], "destroy")
	err = c.until(ctx, upid, "still running after the wait", func() (bool, error) {
		var st struct{ Status, ExitStatus string }
		err := c.call(ctx, http.MethodGet, path, nil, &st)
		if err == nil && st.Status == "stopped" && st.ExitStatus != "OK" && (deletes || !strings.HasPrefix(st.ExitStatus, "WARNINGS: ")) {
			err = &Error{Kind: TaskFailed, Op: "task " + upid, Message: st.ExitStatus}
		}
		return st.Status == "stopped", err
	})
	if err != nil {
		return err
	}
	return c.settle(ctx, upid)
}

// until asks done every poll until it says yes or ctx ends, which reads as
// late. No answer from Proxmox ends it only after c.outage.
func (c *Client) until(ctx context.Context, upid, late string, done func() (bool, error)) error {
	answered := time.Now()
	for {
		ok, err := done()
		pe, _ := errors.AsType[*Error](err)
		lost := pe != nil && pe.Kind == Unavailable
		if ok || err != nil && !lost {
			return err
		}
		if !lost {
			answered = time.Now()
		} else if time.Since(answered) > c.outage {
			// Not wrapped: a call that timed out is no task still running.
			return &Error{Kind: Unavailable, Op: "task " + upid, Message: "no answer from Proxmox: " + err.Error()}
		}
		select {
		case <-ctx.Done():
			return &Error{Kind: Unavailable, Op: "task " + upid, Message: late, Err: ctx.Err()}
		case <-time.After(c.poll):
		}
	}
}

// settle waits, after an HA request's task, until the HA manager has done
// what it was asked: Proxmox hands a start, stop or migration of an
// HA-managed guest to ha-manager and ends the task (hastart, hastop,
// hamigrate) once the request is queued, while callers expect it done.
// Verified in pve-container PVE/API2/LXC.pm (spec §15.3, D-252).
func (c *Client) settle(ctx context.Context, upid string) error {
	parts := strings.Split(upid, ":")
	kind, from := parts[5], parts[1]
	vmid, err := strconv.Atoi(parts[6])
	want := map[string]string{"hastart": "running", "hastop": "stopped"}[kind]
	if err != nil || (want == "" && kind != "hamigrate") {
		return nil
	}
	return c.until(ctx, upid, "the HA manager has not finished "+kind, func() (bool, error) { return c.settled(ctx, from, vmid, want) })
}

// settled tells whether the guest is in state want on node, or, with no
// state, has left node (a migration requested from it).
func (c *Client) settled(ctx context.Context, node string, vmid int, want string) (bool, error) {
	if want != "" {
		running, err := c.Running(ctx, node, vmid)
		return err == nil && running == (want == "running"), err
	}
	guests, err := c.Resources(ctx, "vm")
	for _, g := range guests {
		if g.VMID == vmid {
			return g.Node != node, err
		}
	}
	return false, err
}

// Addresses implements API: the QEMU guest agent's network-get-interfaces.
func (c *Client) Addresses(ctx context.Context, node string, vmid int) ([]string, error) {
	var got struct {
		Result []struct {
			Name      string `json:"name"`
			Addresses []struct {
				Address string `json:"ip-address"`
			} `json:"ip-addresses"`
		} `json:"result"`
	}
	if err := c.guest(ctx, http.MethodGet, node, vmid, "/agent/network-get-interfaces", nil, &got); err != nil {
		return nil, err
	}
	var out []string
	for _, iface := range got.Result {
		for _, a := range iface.Addresses {
			out = append(out, a.Address)
		}
	}
	return out, nil
}

// ipFilter is the IPSet of the addresses a guest's first network card may
// send from. Proxmox fills it from a container's configuration, but for a VM
// it holds only what is put in it (pve-firewall, "Standard IP set
// ipfilter-net*").
const ipFilter = "ipfilter-net0"

// AllowAddress implements API.
func (c *Client) AllowAddress(ctx context.Context, node string, vmid int, ip string) error {
	var sets []struct {
		Name string `json:"name"`
	}
	if err := c.guest(ctx, http.MethodGet, node, vmid, "/firewall/ipset", nil, &sets); err != nil {
		return err
	}
	made := false
	for _, set := range sets {
		made = made || set.Name == ipFilter
	}
	var have []IPSetEntry
	var err error
	if made {
		err = c.guest(ctx, http.MethodGet, node, vmid, "/firewall/ipset/"+ipFilter, nil, &have)
	} else {
		err = c.guest(ctx, http.MethodPost, node, vmid, "/firewall/ipset", url.Values{"name": {ipFilter}}, nil)
	}
	if err != nil {
		return err
	}
	found := false
	for _, e := range have {
		if e.CIDR == ip && e.NoMatch == 0 {
			found = true
		} else if err := c.guest(ctx, http.MethodDelete, node, vmid, "/firewall/ipset/"+ipFilter+"/"+url.PathEscape(e.CIDR), nil, nil); err != nil {
			return err
		}
	}
	if found {
		return nil
	}
	return c.guest(ctx, http.MethodPost, node, vmid, "/firewall/ipset/"+ipFilter, url.Values{"cidr": {ip}}, nil)
}

// FirewallOptions implements API.
func (c *Client) FirewallOptions(ctx context.Context, node string, vmid int, values url.Values) error {
	return c.guest(ctx, http.MethodPut, node, vmid, "/firewall/options", values, nil)
}

// FirewallRules implements API.
func (c *Client) FirewallRules(ctx context.Context, node string, vmid int) ([]Rule, error) {
	var out []Rule
	err := c.guest(ctx, http.MethodGet, node, vmid, "/firewall/rules", nil, &out)
	return out, err
}

// AddFirewallRule implements API.
func (c *Client) AddFirewallRule(ctx context.Context, node string, vmid int, rule Rule) error {
	return c.guest(ctx, http.MethodPost, node, vmid, "/firewall/rules", rule.form(), nil)
}

// DeleteFirewallRule implements API.
func (c *Client) DeleteFirewallRule(ctx context.Context, node string, vmid int, pos int) error {
	return c.guest(ctx, http.MethodDelete, node, vmid, "/firewall/rules/"+strconv.Itoa(pos), nil, nil)
}

// IPSet implements API.
func (c *Client) IPSet(ctx context.Context, name string) ([]IPSetEntry, error) {
	var out []IPSetEntry
	err := c.call(ctx, http.MethodGet, "/cluster/firewall/ipset/"+url.PathEscape(name), nil, &out)
	return out, err
}

// IPSets implements API.
func (c *Client) IPSets(ctx context.Context) ([]string, error) {
	var got []struct {
		Name string `json:"name"`
	}
	if err := c.call(ctx, http.MethodGet, "/cluster/firewall/ipset", nil, &got); err != nil {
		return nil, err
	}
	out := make([]string, len(got))
	for i, s := range got {
		out[i] = s.Name
	}
	return out, nil
}

// CreateIPSet implements API.
func (c *Client) CreateIPSet(ctx context.Context, name string) error {
	return c.call(ctx, http.MethodPost, "/cluster/firewall/ipset", url.Values{"name": {name}}, nil)
}

// AddToIPSet implements API.
func (c *Client) AddToIPSet(ctx context.Context, name string, entry IPSetEntry) error {
	form := url.Values{"cidr": {entry.CIDR}}
	if entry.Comment != "" {
		form.Set("comment", entry.Comment)
	}
	return c.call(ctx, http.MethodPost, "/cluster/firewall/ipset/"+url.PathEscape(name), form, nil)
}

// DeleteFromIPSet implements API.
func (c *Client) DeleteFromIPSet(ctx context.Context, name, cidr string) error {
	return c.call(ctx, http.MethodDelete, "/cluster/firewall/ipset/"+url.PathEscape(name)+"/"+url.PathEscape(cidr), nil, nil)
}

// RRDData implements API.
func (c *Client) RRDData(ctx context.Context, node string, vmid int, timeframe string) ([]RRDPoint, error) {
	var out []RRDPoint
	err := c.guest(ctx, http.MethodGet, node, vmid, "/rrddata", url.Values{"timeframe": {timeframe}, "cf": {"AVERAGE"}}, &out)
	return out, err
}

// nodeOf reads the node from a UPID (UPID:<node>:<pid>:...).
func nodeOf(upid string) (string, error) {
	parts := strings.Split(upid, ":")
	if len(parts) < 8 || parts[0] != "UPID" || parts[1] == "" {
		return "", &Error{Kind: Invalid, Op: "task", Message: fmt.Sprintf("%q is not a task id", upid)}
	}
	return parts[1], nil
}

// task makes a call that answers with a UPID.
func (c *Client) task(ctx context.Context, method, path string, form url.Values) (string, error) {
	var upid string
	if err := c.call(ctx, method, path, form, &upid); err != nil {
		return "", err
	}
	return upid, nil
}

// call sends one request, retrying failures that cannot have changed
// anything twice more: a refused connection always, and a 5xx answer or a
// lost connection only for GET, PUT and DELETE. A POST that may have reached
// Proxmox is not repeated, so a clone or start never runs twice (D-117).
func (c *Client) call(ctx context.Context, method, path string, params url.Values, out any) error {
	op := method + " " + path
	var lastErr error
	wait := c.backoff
	for try := 1; try <= tries; try++ {
		if try > 1 {
			select {
			case <-ctx.Done():
				return &Error{Kind: Unavailable, Op: op, Err: ctx.Err()}
			case <-time.After(wait):
			}
			wait *= 2
		}
		retry, err := c.once(ctx, method, path, params, out)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retry {
			break
		}
	}
	return lastErr
}

func (c *Client) once(ctx context.Context, method, path string, params url.Values, out any) (retry bool, err error) {
	op := method + " " + path
	target := c.base + path
	var body io.Reader
	if method == http.MethodGet || method == http.MethodDelete {
		if len(params) > 0 {
			target += "?" + params.Encode()
		}
	} else {
		body = strings.NewReader(params.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return false, &Error{Kind: Invalid, Op: op, Err: err}
	}
	req.Header.Set("Authorization", c.auth)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var dial *net.OpError
		refused := errors.As(err, &dial) && dial.Op == "dial"
		return ctx.Err() == nil && (refused || method != http.MethodPost), &Error{Kind: Unavailable, Op: op, Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return method != http.MethodPost, &Error{Kind: Unavailable, Op: op, Err: err}
	}
	var envelope struct {
		Data    json.RawMessage   `json:"data"`
		Message string            `json:"message"`
		Errors  map[string]string `json:"errors"`
	}
	_ = json.Unmarshal(raw, &envelope) // an error page is not JSON; the status still says what happened
	if resp.StatusCode >= 300 {
		e := &Error{Op: op, Status: resp.StatusCode, Message: strings.TrimSpace(envelope.Message), Fields: envelope.Errors}
		if e.Message == "" {
			// Proxmox puts its reason in the status line.
			e.Message = strings.TrimSpace(strings.TrimPrefix(resp.Status, strconv.Itoa(resp.StatusCode)))
		}
		switch {
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			e.Kind = Denied
		case resp.StatusCode == http.StatusNotFound:
			e.Kind = NotFound
		case resp.StatusCode == http.StatusBadRequest:
			e.Kind = Invalid
		case resp.StatusCode >= 500 && method != http.MethodPost:
			e.Kind = Unavailable
			return true, e
		default:
			e.Kind = Failed
		}
		return false, e
	}
	if out == nil {
		return false, nil
	}
	if err := json.Unmarshal(bytes.TrimSpace(envelope.Data), out); err != nil {
		return false, &Error{Kind: Failed, Op: op, Message: "unexpected answer", Err: err}
	}
	return false, nil
}

// snapshotKinds are the storage plugins that hold snapshots and clones, as
// save points need (spec §12.1).
var snapshotKinds = map[string]bool{"zfspool": true, "lvmthin": true, "rbd": true}

// CheckStorage refuses a storage that cannot hold save points.
func CheckStorage(ctx context.Context, api API, storage string) error {
	all, err := api.Resources(ctx, "storage")
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.Storage != storage {
			continue
		}
		if !snapshotKinds[r.PluginType] {
			return fmt.Errorf("storage %q is of type %q, which cannot hold save points; use ZFS (zfspool), LVM-thin (lvmthin) or Ceph RBD (rbd)", storage, r.PluginType)
		}
		return nil
	}
	return fmt.Errorf("storage %q does not exist in the Proxmox cluster", storage)
}

// ParseVMIDRange reads cluster.pve_vmid_range, written first-last.
func ParseVMIDRange(s string) (first, last int, err error) {
	a, b, ok := strings.Cut(s, "-")
	first, err1 := strconv.Atoi(a)
	last, err2 := strconv.Atoi(b)
	if !ok || err1 != nil || err2 != nil || first < 100 || last > 999999999 || first > last {
		return 0, 0, fmt.Errorf("%q is not a VM id range such as 20000-29999 (ids run from 100, first not above last)", s)
	}
	return first, last, nil
}

// IsVM tells from a guest's configuration whether it is a virtual machine: a
// container always has a rootfs, and a VM never.
func IsVM(config map[string]string) bool {
	_, container := config["rootfs"]
	return !container
}

// SystemDisk is the disk a guest starts from: scsi0 in the VM templates Iglu
// builds, and rootfs in a container.
func SystemDisk(vm bool) string {
	if vm {
		return "scsi0"
	}
	return "rootfs"
}

// Tagged lists the guest ids that carry a tag (spec §15.1: an emergency
// stop by tag).
func Tagged(ctx context.Context, api API, tag string) ([]int32, error) {
	all, err := api.Resources(ctx, "vm")
	if err != nil {
		return nil, err
	}
	var out []int32
	for _, r := range all {
		if slices.Contains(strings.Split(r.Tags, ";"), tag) {
			out = append(out, int32(r.VMID)) //nolint:gosec // Proxmox ids are below 1e9
		}
	}
	return out, nil
}
