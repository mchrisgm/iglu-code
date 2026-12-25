// Package hostapi is the contract between Iglu and iglu-hostd, the helper on
// each Proxmox node (spec §8.5): the fixed actions it serves over mutual TLS,
// what they take and answer, and the client Iglu calls them with. Both sides
// import it, so the two cannot drift apart.
package hostapi

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

// Port is where iglu-hostd listens, on the management network only (spec §2).
const Port = 8790

// DrivesRoot is the only tree iglu-hostd mounts under or reports on (§8.5).
const DrivesRoot = "/srv/iglu/drives"

// MaxCredential is the largest credential file Iglu may push.
const MaxCredential = 4096

// Mount is one mount under DrivesRoot, as list_mounts reports it.
type Mount struct {
	Path     string `json:"path"`
	Source   string `json:"source"`
	FSType   string `json:"fstype"`
	ReadOnly bool   `json:"read_only"`
	// Stale says the drive's server did not answer a check in time (§8.5).
	Stale bool `json:"stale,omitempty"`
	// FreeBytes is the space left on the drive, when it answered (§8.4).
	FreeBytes *uint64 `json:"free_bytes,omitempty"`
}

// Mounts is the answer to list_mounts.
type Mounts struct {
	Mounts []Mount `json:"mounts"`
}

// Credential is put_credential: a mount credentials file (for example SMB's
// username=, password=, domain= lines) kept on tmpfs for the mount that
// needs it. Drop it as soon as that mount is made (§8.5).
type Credential struct {
	ID      string `json:"id"`
	Content string `json:"content"`
}

// CredentialRef is drop_credential.
type CredentialRef struct {
	ID string `json:"id"`
}

var credentialID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// ValidCredentialID reports whether id may name a credential file: lower
// case letters, digits and hyphens, so it can never leave the directory.
func ValidCredentialID(id string) bool { return credentialID.MatchString(id) }

// Drive names one host mount (spec §8.5). Service auth shares one mount per
// source, mode and subpath at shared/<source>/<mode>; user-password auth
// gives each igloo its own at igloo-<igloo>/<source>, so the file server
// applies that user's rights. iglu-hostd works the path out; Iglu never
// sends one.
type Drive struct {
	Source string `json:"source"`
	// Igloo is empty for a shared mount.
	Igloo string `json:"igloo,omitempty"`
	// Mode is ro or rw.
	Mode string `json:"mode"`
	// Sub names a narrower path of the share (§8.1 subpaths) with its own
	// mount: lower-case letters, digits and hyphens. Empty is the whole share.
	Sub string `json:"sub,omitempty"`
}

// DriveMount is where drives appear inside an igloo (spec §8.5).
const DriveMount = "/mnt/drives"

// Bind is one drive bound into a container at DriveMount/<Name>.
type Bind struct {
	Drive
	// Name is the folder under /mnt/drives: the source slug, then /<sub> for
	// a subpath.
	Name string `json:"name"`
}

// Binds is bind_drives: the drive mount points a container should have.
// iglu-hostd adds the missing ones and removes the other mount points under
// /mnt/drives; it leaves every other mount point alone. Proxmox applies them
// at the container's next start.
type Binds struct {
	VMID  int    `json:"vmid"`
	Binds []Bind `json:"binds"`
}

// Bound is the answer to bind_drives.
type Bound struct {
	Changed bool `json:"changed"`
}

var bindName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}(/[a-z0-9][a-z0-9-]{0,63})?$`)

// Check says what cannot be used in b, if anything.
func (b Bind) Check() error {
	switch {
	case !bindName.MatchString(b.Name):
		return errors.New("the name must be the source, or source/subpath, in lower-case letters, digits and hyphens")
	case strings.Split(b.Name, "/")[0] != b.Source:
		return errors.New("the name must start with the drive's source")
	}
	_, err := b.Path()
	return err
}

// Docker is set_docker: whether a container has the feature flags docker
// needs, nesting=1 and keyctl=1 (spec §12.2). Proxmox lets only root@pam
// change keyctl, and applies both at the container's next start.
type Docker struct {
	VMID int  `json:"vmid"`
	On   bool `json:"on"`
}

// Hold is suspend_mount and resume_mount: one drive mount point of a running
// container, closed outside its hours window and opened again (spec §8.4).
type Hold struct {
	VMID int    `json:"vmid"`
	Name string `json:"name"`
}

// Check says what cannot be used in h, if anything.
func (h Hold) Check() error {
	switch {
	case h.VMID < 100 || h.VMID > 999999999:
		return errors.New("the vmid must be a Proxmox container id")
	case !bindName.MatchString(h.Name):
		return errors.New("the name must be the source, or source/subpath, in lower-case letters, digits and hyphens")
	}
	return nil
}

// View is view_files: one folder of a stopped container's /home/dev, or with
// Read the start of one file, for security's viewer (spec §15.2).
type View struct {
	VMID int    `json:"vmid"`
	Path string `json:"path"`
	Read bool   `json:"read,omitempty"`
}

// Check says what cannot be used in v, if anything.
func (v View) Check() error {
	if v.VMID < 100 || v.VMID > 999999999 {
		return errors.New("the vmid must be a Proxmox container id")
	}
	return nil
}

// Viewed is view_files' answer: one of the two.
type Viewed struct {
	Listing *agentapi.Listing     `json:"listing,omitempty"`
	File    *agentapi.FileContent `json:"file,omitempty"`
}

// ScanTimeout bounds one scan_template, which runs a scanner and syft.
const ScanTimeout = 30 * time.Minute

// ScanRequest is scan_template: a team template's container (spec §12.16), or
// the list of parts of one that is a virtual machine. The node never mounts a
// disk whose file system a person could have made.
type ScanRequest struct {
	VMID int             `json:"vmid"`
	SBOM json.RawMessage `json:"sbom,omitempty"`
}

// Check says what cannot be used in r, if anything.
func (r ScanRequest) Check() error { return View{VMID: r.VMID}.Check() }

// TemplatePackage is one installed package.
type TemplatePackage = agentapi.Installed

// TemplateScan is scan_template's answer. Report is trivy's or grype's own
// JSON and SBOM is syft's CycloneDX, each empty when the node could not make
// it; Problem then says why there is no Report.
type TemplateScan struct {
	Scanner string            `json:"scanner"`
	Report  json.RawMessage   `json:"report,omitempty"`
	Problem string            `json:"problem,omitempty"`
	SBOM    json.RawMessage   `json:"sbom,omitempty"`
	Dpkg    []TemplatePackage `json:"dpkg"`
	Pip     []TemplatePackage `json:"pip"`
}

// Adopt is adopt_guest: the node's iglu-hostd takes over a container whose
// node has failed, by moving its configuration in /etc/pve to its own node
// (spec §15.3; Proxmox's manual recovery for guests on shared storage).
type Adopt struct {
	VMID int    `json:"vmid"`
	From string `json:"from"`
}

// Check says what cannot be used in a, if anything.
func (a Adopt) Check() error {
	switch {
	case a.VMID < 100 || a.VMID > 999999999:
		return errors.New("the vmid must be a Proxmox container id")
	case !nodeName.MatchString(a.From):
		return errors.New("from must be a Proxmox node name")
	}
	return nil
}

// FlowCount is what the igloo gateway counted from one igloo to one data
// service port (spec §8.7). The counts only grow, until the gateway forgets
// a flow idle for three hours and starts it again from zero.
type FlowCount struct {
	Igloo       string `json:"igloo_ip"`
	Target      string `json:"target_ip"`
	Port        int    `json:"port"`
	Connections int64  `json:"connections"`
	BytesUp     int64  `json:"bytes_up"`
	BytesDown   int64  `json:"bytes_down"`
}

// FlowCounts is the answer to flow_counts. Gateway is false on a node that
// does not route igloos (no iglu_gateway counters), which counts nothing.
type FlowCounts struct {
	Gateway bool        `json:"gateway"`
	Flows   []FlowCount `json:"flows"`
}

// SavePoints is what one container's snapshots take on the node's disk (spec
// §5.8): what deleting them all would free.
type SavePoints struct {
	VMID  int   `json:"vmid"`
	Bytes int64 `json:"bytes"`
}

// Services is set_services: what the gateway's iglu_services set holds from
// now on, each an IPv4 address or network (spec §7.2).
type Services struct {
	Elements []string `json:"elements"`
}

// MaxServices is the most elements set_services takes.
const MaxServices = 4096

// ServicesSet is set_services' answer. Gateway is false on a node that does
// not route igloos, which changes nothing.
type ServicesSet struct {
	Gateway bool `json:"gateway"`
}

// MountRequest is mount_source.
type MountRequest struct {
	Drive
	// Type is smb or nfs.
	Type string `json:"type"`
	// Remote is //server/share[/subpath] for smb, server:/export[/subpath]
	// for nfs.
	Remote string `json:"remote"`
	// Credential names the put_credential file an smb mount reads. It is
	// dropped once the mount has been tried, whatever the result.
	Credential string `json:"credential,omitempty"`
	// SMBVersion is the vers= option: 3.1.1 unless the source allows older.
	SMBVersion string `json:"smb_version,omitempty"`
	// Seal asks for SMB encryption.
	Seal bool `json:"seal,omitempty"`
	// NoDFS stops an SMB mount following DFS referrals.
	NoDFS bool `json:"no_dfs,omitempty"`
	// NFSVersion is 4.1 or 4.2, and Sec is sys or krb5; nfs only.
	NFSVersion string `json:"nfs_version,omitempty"`
	Sec        string `json:"sec,omitempty"`
}

// Flows is conntrack_flush: the established flows from an igloo to a target
// that a removed firewall rule no longer allows (spec §8.6). Protocol and
// Port narrow it to one service; both empty means every flow to Target.
// With Target empty too it is every flow the igloo started, for a network
// cut (spec §15.1).
type Flows struct {
	Igloo  string `json:"igloo_ip"`
	Target string `json:"target_ip,omitempty"`
	// Protocol is tcp or udp, and is needed with Port.
	Protocol string `json:"protocol,omitempty"`
	Port     int    `json:"port,omitempty"`
}

// Mounted is the answer to mount_source.
type Mounted struct {
	Path string `json:"path"`
}

var (
	slug  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	igloo = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

// Path is where the drive is mounted on the node, or an error saying which
// field cannot be used.
func (d Drive) Path() (string, error) {
	switch {
	case !slug.MatchString(d.Source):
		return "", errors.New("the source must be lower-case letters, digits and hyphens")
	case d.Mode != "ro" && d.Mode != "rw":
		return "", errors.New("the mode must be ro or rw")
	case d.Sub != "" && !slug.MatchString(d.Sub):
		return "", errors.New("the subpath name must be lower-case letters, digits and hyphens")
	}
	sub := ""
	if d.Sub != "" {
		sub = "+" + d.Sub // + is in no slug, so the path splits back
	}
	switch {
	case d.Igloo == "":
		return DrivesRoot + "/shared/" + d.Source + "/" + d.Mode + sub, nil
	case !igloo.MatchString(d.Igloo):
		return "", errors.New("the igloo must be its id")
	}
	return DrivesRoot + "/igloo-" + d.Igloo + "/" + d.Source + sub, nil
}

// DriveAt is the drive mounted at path, the reverse of Drive.Path; false
// for a path that no drive has. A per-igloo path holds no mode, so ro is
// given, which unmount_source does not mind.
func DriveAt(path string) (Drive, bool) {
	rest, ok := strings.CutPrefix(path, DrivesRoot+"/")
	if !ok {
		return Drive{}, false
	}
	parts := strings.Split(rest, "/")
	var d Drive
	switch {
	case len(parts) == 3 && parts[0] == "shared":
		d.Source = parts[1]
		d.Mode, d.Sub, _ = strings.Cut(parts[2], "+")
	case len(parts) == 2 && strings.HasPrefix(parts[0], "igloo-"):
		d.Igloo, d.Mode = strings.TrimPrefix(parts[0], "igloo-"), "ro"
		d.Source, d.Sub, _ = strings.Cut(parts[1], "+")
	default:
		return Drive{}, false
	}
	if p, err := d.Path(); err != nil || p != path {
		return Drive{}, false
	}
	return d, true
}

// Error is a refusal from iglu-hostd.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string {
	return fmt.Sprintf("iglu-hostd refused: %d %s", e.Status, e.Message)
}

// EncryptionCheck is storage_encryption_check: the Proxmox storages to look
// at besides the node's drive folder (spec §18).
type EncryptionCheck struct {
	Storages []string `json:"storages"`
}

var storageID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,99}$`)

// Check says what cannot be used in c, if anything.
func (c EncryptionCheck) Check() error {
	if len(c.Storages) > 20 {
		return errors.New("at most 20 storages can be checked at once")
	}
	for _, id := range c.Storages {
		if !storageID.MatchString(id) {
			return errors.New("each storage must be the name of a Proxmox storage")
		}
	}
	return nil
}

// Encryption is what scripts/check-storage-encryption.sh found of one storage
// or folder. Detail says what it looked at, or why it is not encrypted.
type Encryption struct {
	Encrypted  bool   `json:"encrypted"`
	Cipher     string `json:"cipher"`
	KeysLoaded bool   `json:"keys_loaded"`
	Detail     string `json:"detail"`
}

// EncryptedStorage is one Proxmox storage in an EncryptionReport.
type EncryptedStorage struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Encryption
}

// EncryptedPath is one folder in an EncryptionReport. Marker is what Iglu
// wrote into it, if it is one of Iglu's.
type EncryptedPath struct {
	Path   string `json:"path"`
	Marker string `json:"marker"`
	Encryption
}

// EncryptionReport is what scripts/check-storage-encryption.sh prints, from
// storage_encryption_check or by hand.
type EncryptionReport struct {
	Version   int                `json:"version"`
	Node      string             `json:"node"`
	CheckedAt time.Time          `json:"checked_at"`
	Storages  []EncryptedStorage `json:"storages"`
	Paths     []EncryptedPath    `json:"paths"`
}

// Client calls one node's iglu-hostd.
type Client struct {
	base string
	http *http.Client
}

// NewClient returns a client for the iglu-hostd at addr (host:port). It
// presents cert and trusts only ca for the node's certificate.
func NewClient(addr string, ca *x509.CertPool, cert tls.Certificate) *Client {
	return &Client{
		base: "https://" + addr,
		http: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: ca, Certificates: []tls.Certificate{cert},
		}}},
	}
}

// ListMounts reports the mounts under DrivesRoot.
func (c *Client) ListMounts(ctx context.Context) ([]Mount, error) {
	var m Mounts
	err := c.call(ctx, "list_mounts", struct{}{}, &m)
	return m.Mounts, err
}

// PutCredential stores a credentials file on the node's tmpfs.
func (c *Client) PutCredential(ctx context.Context, id, content string) error {
	return c.call(ctx, "put_credential", Credential{ID: id, Content: content}, nil)
}

// DropCredential removes a credentials file; one already gone is fine.
func (c *Client) DropCredential(ctx context.Context, id string) error {
	return c.call(ctx, "drop_credential", CredentialRef{ID: id}, nil)
}

// Mount mounts a drive on the node and says where.
func (c *Client) Mount(ctx context.Context, m MountRequest) (string, error) {
	var out Mounted
	err := c.call(ctx, "mount_source", m, &out)
	return out.Path, err
}

// Unmount unmounts a drive; one not mounted is fine.
func (c *Client) Unmount(ctx context.Context, d Drive) error {
	return c.call(ctx, "unmount_source", d, nil)
}

// Bind sets the drive mount points of a container and says whether any changed.
func (c *Client) Bind(ctx context.Context, b Binds) (bool, error) {
	var out Bound
	err := c.call(ctx, "bind_drives", b, &out)
	return out.Changed, err
}

// SetDocker gives a container the feature flags docker needs, or takes them
// away; one that has what is asked is fine.
func (c *Client) SetDocker(ctx context.Context, d Docker) error {
	return c.call(ctx, "set_docker", d, nil)
}

// Suspend closes a drive mount point in a running container; one already
// closed is fine.
func (c *Client) Suspend(ctx context.Context, h Hold) error {
	return c.call(ctx, "suspend_mount", h, nil)
}

// AdoptGuest takes over a container from a failed node (spec §15.3); one
// already on this node is fine.
func (c *Client) AdoptGuest(ctx context.Context, a Adopt) error {
	return c.call(ctx, "adopt_guest", a, nil)
}

// Resume opens a closed drive mount point again; one that is open is fine.
func (c *Client) Resume(ctx context.Context, h Hold) error {
	return c.call(ctx, "resume_mount", h, nil)
}

// FlowCounts reads the gateway's data traffic counters.
func (c *Client) FlowCounts(ctx context.Context) (FlowCounts, error) {
	var out FlowCounts
	err := c.call(ctx, "flow_counts", struct{}{}, &out)
	return out, err
}

// SavePointSizes lists the node's containers that have snapshots; none on a
// node without ZFS.
func (c *Client) SavePointSizes(ctx context.Context) ([]SavePoints, error) {
	var out []SavePoints
	err := c.call(ctx, "save_point_sizes", struct{}{}, &out)
	return out, err
}

// SetServices replaces the elements of the gateway's iglu_services set.
func (c *Client) SetServices(ctx context.Context, s Services) (ServicesSet, error) {
	var out ServicesSet
	err := c.call(ctx, "set_services", s, &out)
	return out, err
}

// CheckEncryption says whether the node's storage is encrypted at rest.
func (c *Client) CheckEncryption(ctx context.Context, e EncryptionCheck) (EncryptionReport, error) {
	var out EncryptionReport
	err := c.call(ctx, "storage_encryption_check", e, &out)
	return out, err
}

// ViewFiles reads a stopped container's home.
func (c *Client) ViewFiles(ctx context.Context, v View) (Viewed, error) {
	var out Viewed
	err := c.call(ctx, "view_files", v, &out)
	return out, err
}

// ScanTemplate scans a team template's files. It takes minutes.
func (c *Client) ScanTemplate(ctx context.Context, r ScanRequest) (TemplateScan, error) {
	long := *c.http
	long.Timeout = ScanTimeout
	var out TemplateScan
	// A report describes each of a few thousand findings at length.
	err := (&Client{base: c.base, http: &long}).callUpTo(ctx, 256<<20, "scan_template", r, &out)
	return out, err
}

// FlushFlows ends established flows from an igloo to a target; none to end
// is fine.
func (c *Client) FlushFlows(ctx context.Context, f Flows) error {
	return c.call(ctx, "conntrack_flush", f, nil)
}

// mostAnswer bounds an answer: the longest is a folder of 2,000 entries.
const mostAnswer = 8 << 20

func (c *Client) call(ctx context.Context, action string, in, out any) error {
	return c.callUpTo(ctx, mostAnswer, action, in, out)
}

// callUpTo is call for an answer of at most most bytes.
func (c *Client) callUpTo(ctx context.Context, most int64, action string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/"+action, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return send(c.http, req, most, out)
}

func send(hc *http.Client, req *http.Request, most int64, out any) error {
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return &Error{Status: resp.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, most)).Decode(out)
}
