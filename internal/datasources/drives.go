package datasources

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// DriveFailed starts the reason an attached drive shows when its mount
// failed at the igloo's last start; the reconcile loop keeps it until the
// next start tries again.
const DriveFailed = "The drive could not be mounted at the last start: "

// DrivePending is the reason a drive attached while the igloo runs shows
// until its next start, when Proxmox adds its mount point (spec §8.5).
const DrivePending = "It appears in /mnt/drives when the igloo next starts."

// DriveUnavailable is the reason a bound drive shows while its file server
// does not answer the node's checks (spec §8.5).
const DriveUnavailable = "Drive unavailable: its file server is not answering. Files on it cannot be opened until it is back."

// DriveState is what the reconcile loop knows of an attached drive.
type DriveState struct {
	Bound       bool     // the container has its mount point
	Unavailable bool     // a host mount behind it is stale
	Names       []string // its folders under /mnt/drives
	// Suspend is set by Deliver for a bound drive outside its hours window,
	// which stays bound but closed (spec §8.4).
	Suspend bool
	// Problem is what a Windows igloo, which connects its drives itself, says
	// went wrong with it.
	Problem string
}

// IsDrive says whether a source type is a network drive the node mounts.
func IsDrive(typ string) bool { return typ == "smb" || typ == "nfs" }

// Drives mounts igloos' attached network drives on their Proxmox node
// through iglu-hostd and binds them into the containers (spec §8.5).
type Drives struct {
	Hosts  hostapi.Hosts
	Broker *Broker

	// prepared is when each host mount was last made or found for a start,
	// so the upkeep pass does not unmount it before its igloo is running.
	// In this instance's memory: a start on another one is seen by the
	// upkeep pass in the database, as an igloo that is starting.
	prepared sync.Map

	mu sync.Mutex
	// closed is, per igloo, which of its drive folders are known to be
	// closed; an igloo missing from it is not known (after a restart of
	// Iglu). toClose is what to close once a prepared igloo has started.
	// shortcut: in this instance's memory; another instance finds nothing
	// known and asks iglu-hostd, which answers the same either way.
	closed  map[string]map[string]bool
	toClose map[string][]string
}

// Prepared says when a host mount path was last mounted for a start.
func (d *Drives) Prepared(path string) time.Time {
	if t, ok := d.prepared.Load(path); ok {
		return t.(time.Time)
	}
	return time.Time{}
}

// DriveTarget is the igloo a start prepares drives for.
type DriveTarget struct {
	IglooID, Owner, Template string
	Settings                 map[string]json.RawMessage
	Node                     string
	VMID                     int
}

// mount is one host mount a drive needs and the folder it gets in the igloo.
type mount struct {
	req  hostapi.MountRequest
	bind hostapi.Bind
}

var subName = regexp.MustCompile(`[^a-z0-9]+`)

// mounts is every mount a drive needs: the use's subpaths, else the
// source's allowed subpaths, else the whole share, each with its own mount.
func mounts(iglooID string, src Source, use Use) []mount {
	d := hostapi.Drive{Source: src.Slug, Mode: map[string]string{"read": "ro", "read_write": "rw"}[use.Mode]}
	if use.AuthMode == "user_password" {
		d.Igloo = iglooID // the file server applies this person's rights (§8.5)
	}
	c := src.Config
	base, sep := "//"+strings.ReplaceAll(strings.TrimPrefix(c.UNC, `\\`), `\`, "/"), `\`
	req := hostapi.MountRequest{Type: src.Type, SMBVersion: c.MinDialect, Seal: c.Seal}
	if src.Type == "nfs" {
		base, sep = c.Server+":"+strings.TrimSuffix(c.Export, "/"), "/"
		req.SMBVersion, req.NFSVersion = "", c.NFSVersion
		for _, o := range c.Options {
			if v, ok := strings.CutPrefix(o, "sec="); ok {
				req.Sec = v
			}
		}
	} else {
		req.SMBVersion, req.NoDFS = cmpOr(req.SMBVersion, "3.1.1"), !c.DFS
	}
	paths := use.Subpaths
	if len(paths) == 0 {
		paths = c.SubpathsAllowed
	}
	if len(paths) == 0 {
		req.Drive, req.Remote = d, base
		return []mount{{req: req, bind: hostapi.Bind{Drive: d, Name: src.Slug}}}
	}
	var out []mount
	seen := map[string]bool{}
	for i, p := range paths {
		name := strings.Trim(subName.ReplaceAllString(strings.ToLower(p), "-"), "-")
		if len(name) > 40 {
			name = strings.Trim(name[:40], "-")
		}
		if name == "" || seen[name] {
			name = fmt.Sprintf("path-%d", i+1)
		}
		seen[name] = true
		sd := d
		sd.Sub = name
		r := req
		r.Drive = sd
		r.Remote = base + strings.ReplaceAll(strings.TrimSuffix(p, sep), sep, "/")
		out = append(out, mount{req: r, bind: hostapi.Bind{Drive: sd, Name: src.Slug + "/" + name}})
	}
	return out
}

// credentialFile is an SMB credentials file; a value holding a line break
// would add lines of its own, so it is refused.
func credentialFile(user, password, domain string) (string, error) {
	if strings.ContainsAny(user+password+domain, "\r\n\x00") {
		return "", errors.New("the sign-in holds a line break, which a credentials file cannot")
	}
	f := "username=" + user + "\npassword=" + password + "\n"
	if domain != "" {
		f += "domain=" + domain + "\n"
	}
	return f, nil
}

// Prepare mounts on the igloo's node what its attached drives need and
// binds them into the stopped container, before Proxmox starts it. A drive
// that cannot be mounted is left out, so the igloo still starts, and its
// attachment says why.
// shortcut: a drive whose access ends while the igloo runs stays bound until
// it stops; suspend_mount (6i, D-153) cuts it live.
func (d *Drives) Prepare(ctx context.Context, t DriveTarget) error {
	if d == nil {
		return nil
	}
	host, hostErr := d.Hosts.For(t.Node)
	ch, err := d.Broker.Checker.For(ctx, t.Owner, t.IglooID, t.Template, t.Settings)
	if err != nil {
		return err
	}
	attached, err := d.Broker.Checker.Access.Attachments(ctx, t.IglooID)
	if err != nil || ch.Igloo.Kind == entitlements.KindLinuxVM || ch.Igloo.Kind == entitlements.KindWindowsVM { // it has no mount points
		return err
	}
	binds := []hostapi.Bind{}
	var closing []string
	for _, at := range attached {
		src, use, no, err := d.Broker.Checker.Choose(ctx, ch, at.Source, at.Mode)
		if err != nil {
			return err
		}
		outside := false
		if status, _ := StatusOf(no); status == "outside_hours" && IsDrive(src.Type) {
			// Bound now and closed once started, so it opens with its window
			// without a restart (spec §8.4).
			open := ch
			open.Igloo.AnyHours = true
			if src, use, no, err = d.Broker.Checker.Choose(ctx, open, at.Source, at.Mode); err != nil {
				return err
			}
			outside = true
		}
		if no != nil || !IsDrive(src.Type) {
			continue
		}
		failed := hostErr
		var made []hostapi.Bind
		if failed == nil {
			made, failed = d.mount(ctx, host, t, src, use)
		}
		if failed != nil {
			slog.WarnContext(ctx, "a drive could not be mounted", "event", "data.drive_mount_failed", "igloo_id", t.IglooID, "source", src.Slug, "error", failed.Error())
			why := failed.Error()
			if p := (*Problem)(nil); errors.As(failed, &p) {
				why = p.Message
			}
			if err := d.Broker.Checker.Access.setStatus(ctx, t.IglooID, src.ID, "error", DriveFailed+why); err != nil {
				return err
			}
			continue
		}
		binds = append(binds, made...)
		if outside {
			for _, b := range made {
				closing = append(closing, b.Name)
			}
		}
	}
	if hostErr != nil {
		if len(binds) == 0 && errors.Is(hostErr, hostapi.ErrNoHelper) {
			return nil // no drives, and no helper to remove old mount points with
		}
		return hostErr
	}
	if _, err = host.Bind(ctx, hostapi.Binds{VMID: t.VMID, Binds: binds}); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed == nil {
		d.closed, d.toClose = map[string]map[string]bool{}, map[string][]string{}
	}
	d.closed[t.IglooID] = map[string]bool{} // a start opens every folder
	d.toClose[t.IglooID] = closing
	return nil
}

// Reach mounts on t.Node what the igloo's drives need, binding nothing, and
// fails if the node cannot reach one, so a move waits for a node that can
// (spec §15.3). A drive the person cannot use, or has no sign-in for, is not
// the node's fault: the start leaves it out and says why.
func (d *Drives) Reach(ctx context.Context, t DriveTarget) error {
	if d == nil {
		return nil
	}
	ch, err := d.Broker.Checker.For(ctx, t.Owner, t.IglooID, t.Template, t.Settings)
	if err != nil {
		return err
	}
	ch.Igloo.AnyHours = true // a closed window still binds the drive at a start
	attached, err := d.Broker.Checker.Access.Attachments(ctx, t.IglooID)
	if err != nil || ch.Igloo.Kind == entitlements.KindWindowsVM { // it connects them itself, wherever it is
		return err
	}
	for _, at := range attached {
		src, use, no, err := d.Broker.Checker.Choose(ctx, ch, at.Source, at.Mode)
		if err != nil {
			return err
		}
		if no != nil || !IsDrive(src.Type) {
			continue
		}
		host, err := d.Hosts.For(t.Node)
		if err != nil {
			return err
		}
		_, err = d.mount(ctx, host, t, src, use)
		if p := (*Problem)(nil); err != nil && !errors.As(err, &p) {
			return fmt.Errorf("%s cannot mount %s: %w", t.Node, src.Name, err)
		}
	}
	return nil
}

// Started closes the drives Prepare bound outside their hours window, once
// the container runs. A failure is left to the reconcile loop's next pass.
func (d *Drives) Started(ctx context.Context, node string, vmid int, iglooID string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	names := d.toClose[iglooID]
	delete(d.toClose, iglooID)
	d.mu.Unlock()
	if len(names) == 0 {
		return
	}
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	if err := d.Hold(ctx, node, vmid, iglooID, want); err != nil {
		slog.WarnContext(ctx, "a drive outside its hours could not be closed after the start", "event", "data.drive_hold_failed", "igloo_id", iglooID, "error", err.Error())
	}
}

// Hold closes or opens a running igloo's drive folders: want says, for each
// bound folder, whether it should be closed. Only what is not already known
// to be so is asked of iglu-hostd.
func (d *Drives) Hold(ctx context.Context, node string, vmid int, iglooID string, want map[string]bool) error {
	if d == nil || len(want) == 0 {
		return nil
	}
	d.mu.Lock()
	known, ok := d.closed[iglooID]
	var asks []string
	for name, closed := range want {
		if !ok || known[name] != closed {
			asks = append(asks, name)
		}
	}
	d.mu.Unlock()
	if len(asks) == 0 {
		return nil
	}
	host, err := d.Hosts.For(node)
	if err != nil {
		return err
	}
	done := map[string]bool{}
	var errs []error
	for _, name := range asks {
		h := hostapi.Hold{VMID: vmid, Name: name}
		var err error
		if want[name] {
			err = host.Suspend(ctx, h)
		} else {
			err = host.Resume(ctx, h)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
			continue
		}
		done[name] = want[name]
		slog.InfoContext(ctx, "a drive folder was closed or opened for its hours", "event", "data.drive_held", "igloo_id", iglooID, "name", name, "closed", want[name])
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed == nil {
		d.closed, d.toClose = map[string]map[string]bool{}, map[string][]string{}
	}
	if d.closed[iglooID] == nil {
		if len(errs) > 0 {
			return errors.Join(errs...) // still not known as a whole
		}
		d.closed[iglooID] = map[string]bool{}
	}
	for name, closed := range done {
		d.closed[iglooID][name] = closed
	}
	for name := range d.closed[iglooID] {
		if _, bound := want[name]; !bound {
			delete(d.closed[iglooID], name)
		}
	}
	return errors.Join(errs...)
}

// mount makes src's host mounts, with a credentials file each SMB mount
// reads once, and returns their binds.
func (d *Drives) mount(ctx context.Context, host hostapi.Host, t DriveTarget, src Source, use Use) ([]hostapi.Bind, error) {
	var file string
	if src.Type == "smb" {
		c, err := d.Broker.mountCredential(ctx, t, src, use)
		d.Broker.Log.answered(Requester{IglooID: t.IglooID, Owner: t.Owner}, src.Slug, "mount", c, err)
		if err != nil {
			return nil, err
		}
		if file, err = credentialFile(c.Username, c.Password, src.Config.Domain); err != nil {
			return nil, err
		}
	}
	var binds []hostapi.Bind
	for _, m := range mounts(t.IglooID, src, use) {
		if file != "" {
			id := make([]byte, 8)
			_, _ = rand.Read(id)
			m.req.Credential = "mount-" + hex.EncodeToString(id)
			if err := host.PutCredential(ctx, m.req.Credential, file); err != nil {
				return nil, err
			}
		}
		path, err := host.Mount(ctx, m.req)
		if err != nil {
			var he *hostapi.Error
			if errors.As(err, &he) {
				return nil, errors.New(he.Message)
			}
			return nil, err
		}
		d.prepared.Store(path, time.Now())
		binds = append(binds, m.bind)
	}
	return binds, nil
}

// Unbind takes the drives out of a stopped igloo's container, which Proxmox
// clones only without them. The next start binds them again.
func (d *Drives) Unbind(ctx context.Context, node string, vmid int) error {
	if d == nil {
		return nil
	}
	host, err := d.Hosts.For(node)
	if errors.Is(err, hostapi.ErrNoHelper) { // which is what bound them
		return nil
	}
	if err == nil {
		_, err = host.Bind(ctx, hostapi.Binds{VMID: vmid, Binds: []hostapi.Bind{}})
	}
	if err != nil {
		return fmt.Errorf("its network drives could not be disconnected: %w", err)
	}
	return nil
}

// Release unmounts the igloo's own drive mounts (user-password drives) on
// its node once it has stopped (spec §8.5). Shared mounts stay for others.
func (d *Drives) Release(ctx context.Context, node, iglooID string) error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	delete(d.closed, iglooID)
	delete(d.toClose, iglooID)
	d.mu.Unlock()
	host, err := d.Hosts.For(node)
	if errors.Is(err, hostapi.ErrNoHelper) {
		return nil
	}
	if err != nil {
		return err
	}
	have, err := host.ListMounts(ctx)
	if err != nil {
		return err
	}
	prefix := hostapi.DrivesRoot + "/igloo-" + iglooID + "/"
	var errs []error
	for _, m := range have {
		name, ok := strings.CutPrefix(m.Path, prefix)
		if !ok {
			continue
		}
		src, sub, _ := strings.Cut(name, "+")
		// The mode is not part of a per-igloo path; any valid one will do.
		errs = append(errs, host.Unmount(ctx, hostapi.Drive{Source: src, Sub: sub, Igloo: iglooID, Mode: "ro"}))
	}
	return errors.Join(errs...)
}

// mountCredential fetches the sign-in a drive mount uses and records the
// issuance like the broker's others, with the purpose mount (spec §8.7).
func (b *Broker) mountCredential(ctx context.Context, t DriveTarget, src Source, use Use) (Issue, error) {
	c := Issue{Source: src.Slug, Type: src.Type, Mode: use.Mode, AuthMode: use.AuthMode}
	var err error
	switch use.AuthMode {
	case "service":
		err = b.vaultValue(ctx, src, use.Mode, &c)
	case "user_password":
		if b.Credentials == nil {
			return c, &Problem{Code: "not_available", Message: "personal sign-ins are not available"}
		}
		c.Username, c.Password, err = b.Credentials.Secret(ctx, t.Owner, src.ID)
		var p *Problem
		if errors.As(err, &p) && p.Code == "not_found" {
			return c, &Problem{Code: "no_credential", Message: "set your sign-in for " + src.Name + " in Iglu, under Profile, Data credentials, then restart the igloo"}
		}
	default:
		return c, &Problem{Code: "not_available", Message: "a drive cannot sign in with " + use.AuthMode}
	}
	if err != nil {
		return c, err
	}
	var ig, sid, owner pgtype.UUID
	if err := errors.Join(ig.Scan(t.IglooID), sid.Scan(src.ID), owner.Scan(t.Owner)); err != nil {
		return c, err
	}
	if err := store.New(b.Checker.Access.pool).InsertDataIssue(ctx, store.InsertDataIssueParams{IglooID: ig, SourceID: sid, UserID: owner, AuthMode: use.AuthMode, Purpose: "mount"}); err != nil {
		return c, fmt.Errorf("datasources: drive credential: %w", err)
	}
	return c, nil
}
