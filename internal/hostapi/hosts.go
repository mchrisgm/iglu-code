package hostapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/agentapi"

	"github.com/mchrisgm/iglu-code/internal/release"
)

// Host is one node's iglu-hostd as Iglu uses it. *Client is the real one;
// Fake stands in for it in mock mode (spec §30).
type Host interface {
	ListMounts(ctx context.Context) ([]Mount, error)
	PutCredential(ctx context.Context, id, content string) error
	DropCredential(ctx context.Context, id string) error
	Mount(ctx context.Context, m MountRequest) (string, error)
	Unmount(ctx context.Context, d Drive) error
	FlushFlows(ctx context.Context, f Flows) error
	Bind(ctx context.Context, b Binds) (bool, error)
	SetDocker(ctx context.Context, d Docker) error
	Suspend(ctx context.Context, h Hold) error
	Resume(ctx context.Context, h Hold) error
	FlowCounts(ctx context.Context) (FlowCounts, error)
	SavePointSizes(ctx context.Context) ([]SavePoints, error)
	SetServices(ctx context.Context, s Services) (ServicesSet, error)
	AdoptGuest(ctx context.Context, a Adopt) error
	ViewFiles(ctx context.Context, v View) (Viewed, error)
	CheckEncryption(ctx context.Context, c EncryptionCheck) (EncryptionReport, error)
	GPUs(ctx context.Context) (GPUs, error)
	SetMIG(ctx context.Context, m MIG) error
	SetGPUs(ctx context.Context, g GuestGPUs) error
	Version(ctx context.Context) (string, error)
	Update(ctx context.Context, f release.File, program io.Reader) error
	ScanTemplate(ctx context.Context, r ScanRequest) (TemplateScan, error)
}

// ErrNoHelper says a node has no iglu-hostd configured.
var ErrNoHelper = errors.New("no iglu-hostd is configured for this node")

// Hosts finds a node's iglu-hostd by its Proxmox node name.
type Hosts func(node string) (Host, error)

// For is h(node), and ErrNoHelper when h is nil (no helpers configured).
func (h Hosts) For(node string) (Host, error) {
	if h == nil {
		return nil, ErrNoHelper
	}
	return h(node)
}

var nodeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)

// ParseNodes reads IGLU_HOSTD_NODES: node=address pairs separated by commas,
// such as pve1=10.0.10.11. The address is the node's management IP, the one
// its certificate names, so a host name is refused.
func ParseNodes(spec string) (map[string]string, error) {
	nodes := map[string]string{}
	for _, pair := range strings.Split(spec, ",") {
		if pair = strings.TrimSpace(pair); pair == "" {
			continue
		}
		name, addr, ok := strings.Cut(pair, "=")
		ip := net.ParseIP(strings.Trim(addr, "[]"))
		switch {
		case !ok || !nodeName.MatchString(name):
			return nil, fmt.Errorf("%q is not node=address", pair)
		case ip == nil:
			return nil, fmt.Errorf("%q: the address must be the node's management IP", pair)
		case nodes[name] != "":
			return nil, fmt.Errorf("node %s is listed twice", name)
		}
		nodes[name] = net.JoinHostPort(ip.String(), strconv.Itoa(Port))
	}
	return nodes, nil
}

// LoadTLS reads Iglu's client certificate and the hostd CA from files.
func LoadTLS(caFile, certFile, keyFile string) (*x509.CertPool, *tls.Certificate, error) {
	pem, err := os.ReadFile(caFile) //nolint:gosec // G304: a path from Iglu's own configuration
	if err != nil {
		return nil, nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, nil, errors.New("no certificate in " + caFile)
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, nil, err
	}
	return pool, &cert, nil
}

// Dial returns Hosts for the listed nodes, one client each, made once. wrap,
// when set, goes around each client's transport, as the server does to count
// failures.
func Dial(nodes map[string]string, ca *x509.CertPool, cert *tls.Certificate, wrap func(http.RoundTripper) http.RoundTripper) Hosts {
	clients := map[string]Host{}
	for name, addr := range nodes {
		var c tls.Certificate
		if cert != nil {
			c = *cert
		}
		client := NewClient(addr, ca, c)
		if wrap != nil {
			client.http.Transport = wrap(client.http.Transport)
		}
		clients[name] = client
	}
	return func(node string) (Host, error) {
		if h, ok := clients[node]; ok {
			return h, nil
		}
		return nil, fmt.Errorf("%w: %s", ErrNoHelper, node)
	}
}

// Fake is an in-memory iglu-hostd for mock mode and tests: it checks requests
// the way the helper does and keeps mounts, but mounts nothing.
type Fake struct {
	mu      sync.Mutex
	mounts  map[string]Mount
	creds   map[string]string
	flushed []Flows
	binds   map[int][]Bind
	held    map[int]map[string]bool
	flows   FlowCounts
	// services is what set_services last gave each node.
	services map[string][]string
	// OnBind, if set, hears each container's binds as they change, as
	// Proxmox would record them.
	OnBind func(vmid int, binds []Bind)
	// OnDocker, if set, carries out each set_docker, as pct would.
	OnDocker func(d Docker) error
	// Adopted lists adoptions as "vmid:from>to"; OnAdopt, if set, carries
	// each one out, as pmxcfs would.
	Adopted []string
	OnAdopt func(node string, a Adopt) error
	// Snapshots, if set, answers SavePointSizes.
	Snapshots func(node string) []SavePoints
	// Scan, if set, answers ScanTemplate; nil finds a small Debian without
	// any vulnerability.
	Scan func(vmid int) (TemplateScan, error)
	// SBOMs are the lists of parts that ScanTemplate was given.
	SBOMs []json.RawMessage
	// Unencrypted names storages and folders the encryption check finds open.
	Unencrypted []string
	// Versions are the versions of the nodes' iglu-hostd, by node; Update
	// changes them.
	Versions map[string]string
	// Cards are the graphics cards of each node; SetMIG changes them. OnGPUs,
	// if set, carries out each set_gpus, as pct and qm would.
	Cards     map[string]GPUs
	OnGPUs    func(node string, g GuestGPUs) error
	guestGPUs map[int][]GPURef
}

// NewFake returns an empty Fake.
func NewFake() *Fake {
	return &Fake{mounts: map[string]Mount{}, creds: map[string]string{}, binds: map[int][]Bind{}, held: map[int]map[string]bool{}}
}

// Hosts serves the same Fake for every node, knowing which node it answers for.
func (f *Fake) Hosts() Hosts { return func(node string) (Host, error) { return fakeOn{f, node}, nil } }

// ListMounts implements Host.
func (f *Fake) ListMounts(context.Context) ([]Mount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Mount, 0, len(f.mounts))
	for _, m := range f.mounts {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b Mount) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

// PutCredential implements Host.
func (f *Fake) PutCredential(_ context.Context, id, content string) error {
	if !ValidCredentialID(id) || len(content) > MaxCredential {
		return &Error{Status: 400, Message: "bad credential"}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.creds[id] = content
	return nil
}

// DropCredential implements Host.
func (f *Fake) DropCredential(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.creds, id)
	return nil
}

// Mount implements Host. Like the helper, it drops the credential once tried.
func (f *Fake) Mount(_ context.Context, m MountRequest) (string, error) {
	path, err := m.Path()
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.creds, m.Credential)
	if err != nil {
		return "", &Error{Status: 400, Message: err.Error()}
	}
	if m.Type != "smb" && m.Type != "nfs" {
		return "", &Error{Status: 400, Message: "the type must be smb or nfs"}
	}
	if _, ok := f.mounts[path]; !ok {
		f.mounts[path] = Mount{Path: path, Source: m.Remote, FSType: map[string]string{"smb": "cifs", "nfs": "nfs4"}[m.Type], ReadOnly: m.Mode == "ro", FreeBytes: new(uint64(512 << 30))}
	}
	return path, nil
}

// Unmount implements Host.
func (f *Fake) Unmount(_ context.Context, d Drive) error {
	path, err := d.Path()
	if err != nil {
		return &Error{Status: 400, Message: err.Error()}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.mounts, path)
	return nil
}

// FlushFlows implements Host.
func (f *Fake) FlushFlows(_ context.Context, fl Flows) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.flushed = append(f.flushed, fl)
	return nil
}

// Bind implements Host: like the helper, it binds only mounted drives.
func (f *Fake) Bind(_ context.Context, b Binds) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range b.Binds {
		if err := x.Check(); err != nil {
			return false, &Error{Status: 400, Message: err.Error()}
		}
		if p, _ := x.Path(); f.mounts[p].Path == "" {
			return false, &Error{Status: 409, Message: x.Name + " is not mounted"}
		}
	}
	delete(f.held, b.VMID) // binds are set before a start, which opens every drive
	changed := !slices.Equal(f.binds[b.VMID], b.Binds)
	f.binds[b.VMID] = slices.Clone(b.Binds)
	if changed && f.OnBind != nil {
		f.OnBind(b.VMID, slices.Clone(b.Binds))
	}
	return changed, nil
}

// SetDocker implements Host.
func (f *Fake) SetDocker(_ context.Context, d Docker) error {
	if f.OnDocker == nil {
		return nil
	}
	return f.OnDocker(d)
}

// Suspend implements Host. The mount point must be bound.
func (f *Fake) Suspend(_ context.Context, h Hold) error { return f.hold(h, true) }

// Resume implements Host.
func (f *Fake) Resume(_ context.Context, h Hold) error { return f.hold(h, false) }

func (f *Fake) hold(h Hold, closed bool) error {
	if err := h.Check(); err != nil {
		return &Error{Status: 400, Message: err.Error()}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.ContainsFunc(f.binds[h.VMID], func(b Bind) bool { return b.Name == h.Name }) {
		return &Error{Status: 409, Message: h.Name + " is not bound"}
	}
	if f.held[h.VMID] == nil {
		f.held[h.VMID] = map[string]bool{}
	}
	f.held[h.VMID][h.Name] = closed
	return nil
}

// adopt records the adoption and hands it to OnAdopt, which in mock
// mode moves the container in the Proxmox fake. node is the adopting node.
func (f *Fake) adopt(node string, a Adopt) error {
	if err := a.Check(); err != nil {
		return err
	}
	if a.From == node {
		return errors.New("a node cannot adopt its own container")
	}
	f.mu.Lock()
	f.Adopted = append(f.Adopted, fmt.Sprintf("%d:%s>%s", a.VMID, a.From, node))
	on := f.OnAdopt
	f.mu.Unlock()
	if on != nil {
		return on(node, a)
	}
	return nil
}

// AdoptGuest on the Fake itself, outside Hosts, adopts onto FakeNode.
func (f *Fake) AdoptGuest(_ context.Context, a Adopt) error { return f.adopt(FakeNode, a) }

// FakeNode is the node a bare Fake answers for.
const FakeNode = "pve-mock"

// fakeOn is the Fake answering for one node.
type fakeOn struct {
	*Fake
	node string
}

func (n fakeOn) AdoptGuest(_ context.Context, a Adopt) error { return n.adopt(n.node, a) }

func (n fakeOn) SavePointSizes(context.Context) ([]SavePoints, error) {
	return n.savePoints(n.node), nil
}

// SavePointSizes on the Fake itself, outside Hosts, answers for FakeNode.
func (f *Fake) SavePointSizes(context.Context) ([]SavePoints, error) {
	return f.savePoints(FakeNode), nil
}

func (f *Fake) savePoints(node string) []SavePoints {
	if f.Snapshots == nil {
		return nil
	}
	return f.Snapshots(node)
}

func (n fakeOn) Version(context.Context) (string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.Versions[n.node], nil
}

// Version on the Fake itself, outside Hosts, answers for FakeNode.
func (f *Fake) Version(ctx context.Context) (string, error) { return fakeOn{f, FakeNode}.Version(ctx) }

func (n fakeOn) Update(_ context.Context, r release.File, _ io.Reader) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.Versions == nil {
		n.Versions = map[string]string{}
	}
	n.Versions[n.node] = r.Version
	return nil
}

// Update on the Fake itself, outside Hosts, updates FakeNode.
func (f *Fake) Update(ctx context.Context, r release.File, program io.Reader) error {
	return fakeOn{f, FakeNode}.Update(ctx, r, program)
}

func (n fakeOn) CheckEncryption(_ context.Context, c EncryptionCheck) (EncryptionReport, error) {
	return n.checkEncryption(n.node, c)
}

// CheckEncryption on the Fake itself, outside Hosts, answers for FakeNode.
func (f *Fake) CheckEncryption(_ context.Context, c EncryptionCheck) (EncryptionReport, error) {
	return f.checkEncryption(FakeNode, c)
}

// checkEncryption finds ZFS with native encryption everywhere, but for what
// Unencrypted names.
func (f *Fake) checkEncryption(node string, c EncryptionCheck) (EncryptionReport, error) {
	if err := c.Check(); err != nil {
		return EncryptionReport{}, &Error{Status: 400, Message: err.Error()}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	found := func(name, dataset string) Encryption {
		if slices.Contains(f.Unencrypted, name) {
			return Encryption{Detail: "ZFS dataset " + dataset + " is not encrypted"}
		}
		return Encryption{Encrypted: true, Cipher: "aes-256-gcm", KeysLoaded: true, Detail: "ZFS dataset " + dataset}
	}
	r := EncryptionReport{Version: 1, Node: node, CheckedAt: time.Now().UTC().Truncate(time.Second),
		Paths: []EncryptedPath{{Path: DrivesRoot, Encryption: found(DrivesRoot, "rpool/iglu/drives")}}}
	for _, id := range c.Storages {
		s := EncryptedStorage{ID: id, Type: "zfspool", Encryption: found(id, "rpool/iglu/"+id)}
		if strings.HasPrefix(id, "pbs") {
			s.Type, s.Detail = "pbs", "client-side encryption"
		}
		r.Storages = append(r.Storages, s)
	}
	return r, nil
}

// ScanTemplate answers at once with Scan's report.
func (f *Fake) ScanTemplate(_ context.Context, r ScanRequest) (TemplateScan, error) {
	if err := r.Check(); err != nil {
		return TemplateScan{}, &Error{Status: 400, Message: err.Error()}
	}
	f.mu.Lock()
	scan := f.Scan
	if r.SBOM != nil {
		f.SBOMs = append(f.SBOMs, r.SBOM)
	}
	f.mu.Unlock()
	out, err := TemplateScan{Scanner: "trivy", Report: json.RawMessage(`{"SchemaVersion":2,"Results":[]}`),
		Dpkg: []TemplatePackage{{Name: "bash", Version: "5.2.15-2+b7", Arch: "amd64"}}, Pip: []TemplatePackage{}}, error(nil)
	if scan != nil {
		out, err = scan(r.VMID)
	}
	if r.SBOM != nil { // there is no disk to list
		out.Dpkg, out.Pip, out.SBOM = nil, nil, nil
	}
	return out, err
}

// ViewFiles shows a made-up home, as mock mode's agent does.
func (f *Fake) ViewFiles(_ context.Context, v View) (Viewed, error) {
	if err := v.Check(); err != nil {
		return Viewed{}, &Error{Status: 400, Message: err.Error()}
	}
	const text = "echo read from the stopped disk\n"
	entry := agentapi.FileEntry{Name: ".bash_history", Kind: "file", Size: int64(len(text))}
	switch {
	case !v.Read:
		return Viewed{Listing: &agentapi.Listing{Path: ".", Entries: []agentapi.FileEntry{entry}}}, nil
	case v.Path == entry.Name:
		return Viewed{File: &agentapi.FileContent{Path: entry.Name, Size: entry.Size, Text: text}}, nil
	}
	return Viewed{}, &Error{Status: 404, Message: "there is no such file or folder"}
}

// FlowCounts implements Host: what SetFlows last set.
func (f *Fake) FlowCounts(context.Context) (FlowCounts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return FlowCounts{Gateway: f.flows.Gateway, Flows: slices.Clone(f.flows.Flows)}, nil
}

// Services lists what set_services last gave a node's gateway.
func (f *Fake) Services(node string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.services[node])
}

// SetServices implements Host for the node the Fake answers as.
func (f fakeOn) SetServices(_ context.Context, s Services) (ServicesSet, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.services == nil {
		f.services = map[string][]string{}
	}
	f.services[f.node] = slices.Clone(s.Elements)
	return ServicesSet{Gateway: true}, nil
}

// SetFlows sets the gateway counters FlowCounts reports.
func (f *Fake) SetFlows(c FlowCounts) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.flows = c
}

// Suspended lists a container's closed drive mount points.
func (f *Fake) Suspended(vmid int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for name, closed := range f.held[vmid] {
		if closed {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// Bound lists a container's drive binds.
func (f *Fake) Bound(vmid int) []Bind {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.binds[vmid])
}

// Credentials counts the credential files still held.
func (f *Fake) Credentials() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.creds)
}

// Flushed lists the flows ended so far.
func (f *Fake) Flushed() []Flows {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.flushed)
}
