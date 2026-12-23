package datasources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ResolveEvery is how long a resolved data source name is used before it is
// resolved again (spec §8.1: every 5 minutes).
const ResolveEvery = 5 * time.Minute

// Reach is what an igloo may connect to for one attached source: addresses
// for firewall rules, and host:port entries for the egress proxy (§8.6).
type Reach struct {
	Slug    string
	To      []netip.AddrPort
	Proxied []Target
	// File is the source as the igloo's connection files describe it.
	File agentapi.DataSource
}

// Changed is an attachment whose status the reconcile loop changed.
type Changed struct {
	Source, Name string
	From, To     string
	Reason       string
	// Closes, set on an attachment that stays attached, is the day (in
	// IGLU_DISPLAY_TZ) whose hours window ends within HoursWarning.
	Closes string
}

// HoursWarning is how long before an hours window ends its users are told
// (spec §8.4).
const HoursWarning = 15 * time.Minute

// Delivery re-checks an igloo's attachments for the reconcile loop and works
// out what each one that still stands may reach.
type Delivery struct {
	Checker *Checker
	// Allowed returns DATA_ALLOWED_CIDRS as it is now.
	Allowed func() []netip.Prefix
	// Resolve looks a name up; net.DefaultResolver when nil.
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)

	mu    sync.Mutex
	names map[string]resolved
}

type resolved struct {
	addrs []netip.Addr
	err   error
	at    time.Time
}

// Deliver checks each of the igloo's attachments now, records any status
// that changed, and returns what the attached ones may reach. A name that
// does not resolve, or resolves outside DATA_ALLOWED_CIDRS, puts its source
// in error rather than opening anything. Drives are the node's to reach
// (§8.5), so they open no igloo rule, except for a virtual machine; drives says which the container has
// mount points for (one it lacks arrives at the next start) and which have
// stopped answering.
func (d *Delivery) Deliver(ctx context.Context, iglooID, owner, template string, settings map[string]json.RawMessage, drives map[string]DriveState) ([]Reach, []Changed, error) {
	attached, err := d.Checker.Access.Attachments(ctx, iglooID)
	if err != nil || len(attached) == 0 {
		return nil, nil, err
	}
	ch, err := d.Checker.For(ctx, owner, iglooID, template, settings)
	if err != nil {
		return nil, nil, err
	}
	allowed := d.Allowed()
	var reach []Reach
	var changed []Changed
	for _, at := range attached {
		src, use, no, err := d.Checker.Choose(ctx, ch, at.Source, at.Mode)
		if err != nil {
			return nil, nil, err
		}
		status, reason := StatusOf(no)
		if src.ID == "" { // disabled or gone: its type still says whether a drive is bound
			if src, err = d.Checker.Catalog.Get(ctx, at.Source); err != nil {
				return nil, nil, err
			}
		}
		var r Reach
		if status == "attached" {
			if r, err = d.reach(ctx, src, allowed, ch.Igloo.Kind); err != nil {
				status, reason = "error", err.Error()
			} else if r.File = fileOf(src, use, ch.Igloo.Kind); r.File.Problem() != "" {
				status, reason = "error", "Its settings cannot be written to the igloo: "+r.File.Problem()
			}
		}
		if status == "attached" && IsDrive(src.Type) {
			switch st := drives[src.Slug]; {
			case entitlements.IsVM(ch.Igloo.Kind): // still attached, or it would not be tried again
				reason = st.Problem
				if drives == nil { // its agent did not answer
					reason = at.StatusReason
				}
			case !st.Bound && at.Status == "error" && strings.HasPrefix(at.StatusReason, DriveFailed):
				status, reason = at.Status, at.StatusReason
			case !st.Bound:
				reason = DrivePending
			case st.Unavailable:
				status, reason = "error", DriveUnavailable
			}
		}
		// A drive the person may not use now is closed now, not at the next
		// stop, whatever the reason (§5.9, §8.1).
		if no != nil && IsDrive(src.Type) && drives != nil {
			if st := drives[src.Slug]; st.Bound {
				st.Suspend = true
				drives[src.Slug] = st
			}
		}
		if status == "attached" {
			reach = append(reach, r)
			if day, err := d.closesSoon(ctx, ch, at); err != nil {
				return nil, nil, err
			} else if day != "" {
				changed = append(changed, Changed{Source: at.Source, Name: src.Name, From: status, To: status, Closes: day})
			}
		}
		if status != at.Status || reason != at.StatusReason {
			if err := d.Checker.Access.setStatus(ctx, iglooID, src.ID, status, reason); err != nil {
				return nil, nil, err
			}
			changed = append(changed, Changed{Source: at.Source, Name: src.Name, From: at.Status, To: status, Reason: reason})
		}
	}
	return reach, changed, nil
}

// closesSoon says, for an attachment whose rules have an hours window,
// which day's window ends within HoursWarning: empty if none does.
// shortcut: the day of the time HoursWarning ahead names the warning, so a
// window ending in the last quarter hour before midnight can warn twice.
func (d *Delivery) closesSoon(ctx context.Context, ch Check, at Attachment) (string, error) {
	timed := slices.ContainsFunc(ch.Options[at.Source], func(o Option) bool {
		return slices.ContainsFunc(o.All, func(c Conditions) bool { return c.Hours != "" })
	})
	if !timed {
		return "", nil
	}
	later := ch
	later.Igloo.Now = ch.Igloo.Now.Add(HoursWarning)
	_, _, no, err := d.Checker.Choose(ctx, later, at.Source, at.Mode)
	if status, _ := StatusOf(no); err != nil || status != "outside_hours" {
		return "", err
	}
	return later.Igloo.Now.Format("2006-01-02"), nil
}

// reach resolves src's direct targets and checks every address against the
// allowed networks.
func (d *Delivery) reach(ctx context.Context, src Source, allowed []netip.Prefix, kind string) (Reach, error) {
	r := Reach{Slug: src.Slug}
	drive := IsDrive(src.Type) && !entitlements.IsVM(kind) // the node's to reach
	for _, t := range src.Targets {
		if t.Proxied {
			r.Proxied = append(r.Proxied, t)
			continue
		}
		addrs, err := d.lookup(ctx, t.Host)
		if err != nil {
			return Reach{}, fmt.Errorf("%s could not be resolved, so it cannot be reached. Check the source's host name", t.Host)
		}
		for _, a := range addrs {
			a = a.Unmap()
			if !slices.ContainsFunc(allowed, func(p netip.Prefix) bool { return p.Contains(a) }) {
				return Reach{}, fmt.Errorf("%s resolves to %s, outside the networks data sources may be in", t.Host, a)
			}
			if !drive {
				r.To = append(r.To, netip.AddrPortFrom(a, uint16(t.Port))) //nolint:gosec // G115: ports are checked to 1-65535
			}
		}
	}
	return r, nil
}

// lookup resolves host, using an answer for ResolveEvery.
func (d *Delivery) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	now := time.Now()
	d.mu.Lock()
	r, ok := d.names[host]
	d.mu.Unlock()
	if ok && now.Sub(r.at) < ResolveEvery {
		return r.addrs, r.err
	}
	resolve := d.Resolve
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	addrs, err := resolve(ctx, host)
	if err == nil && len(addrs) == 0 {
		err = errors.New("no addresses")
	}
	// shortcut: the cache only grows with the catalogue's host names, which are few.
	d.mu.Lock()
	if d.names == nil {
		d.names = map[string]resolved{}
	}
	d.names[host] = resolved{addrs: addrs, err: err, at: now}
	d.mu.Unlock()
	return addrs, err
}

// fileOf is what the igloo's files say about src used as use: connection
// settings only, never a secret.
func fileOf(src Source, use Use, kind string) agentapi.DataSource {
	c := src.Config
	f := agentapi.DataSource{Slug: src.Slug, Name: src.Name, Type: src.Type, Environment: src.Environment, Classification: src.Classification,
		Mode: use.Mode, AuthMode: use.AuthMode, Host: c.Host, Port: c.Port, Database: c.Database, URLs: c.BaseURLs}
	set := map[string]string{}
	put := func(k, v string) {
		if v != "" {
			set[k] = v
		}
	}
	flag := func(k string, v bool) {
		if v {
			set[k] = "true"
		}
	}
	switch src.Type {
	case "mssql":
		put("encrypt", c.Encrypt)
		flag("trust_server_certificate", c.TrustServerCert)
		flag("read_only_intent", c.ReadOnlyIntent)
		flag("azure_sql", c.AzureSQL)
	case "postgres":
		put("sslmode", c.SSLMode)
		put("target_session_attrs", c.TargetSessionAttrs)
	case "mysql":
		put("tls_mode", c.TLSMode)
	case "oracle":
		f.Database = c.ServiceName
	case "odbc_generic":
		for k, v := range c.DSN {
			put(k, v)
		}
		put("driver", c.Driver)
	case "smb": // a drive that the host mounts (§8.5), as nfs: the files only name them
		if kind == entitlements.KindWindowsVM { // it connects the drive itself, and gets slashes for what the files cannot carry
			paths := use.Subpaths
			if len(paths) == 0 {
				paths = c.SubpathsAllowed
			}
			put("unc", strings.ReplaceAll(c.UNC, `\`, "/"))
			put("domain", c.Domain)
			put("paths", strings.ReplaceAll(strings.Join(paths, "|"), `\`, "/"))
			flag("seal", c.Seal)
		}
		if kind == entitlements.KindLinuxVM { // its agent mounts what the node mounts for a container
			put("domain", c.Domain)
			for _, m := range mounts("", src, use) {
				f.Shares = append(f.Shares, agentapi.DriveShare{Sub: m.req.Sub, Remote: m.req.Remote, Version: m.req.SMBVersion, Seal: m.req.Seal, NoDFS: m.req.NoDFS})
			}
		}
	}
	for k, v := range map[string]string{"account": c.Account, "warehouse": c.Warehouse, "catalog": c.Catalog, "schema": c.Schema,
		"http_path": c.HTTPPath, "container": c.Container, "prefix": c.Prefix, "endpoint": c.Endpoint, "bucket": c.Bucket,
		"region": c.Region, "header": c.Header} {
		put(k, v)
	}
	if len(set) > 0 {
		f.Settings = set
	}
	return f
}

func (a *Access) setStatus(ctx context.Context, iglooID, sourceID, status, reason string) error {
	p := store.SetDataAttachmentStatusParams{Status: status, StatusReason: reason}
	var ig, src pgtype.UUID
	if err := errors.Join(ig.Scan(iglooID), src.Scan(sourceID)); err != nil {
		return err
	}
	p.IglooID, p.SourceID = ig, src
	if err := store.New(a.pool).SetDataAttachmentStatus(ctx, p); err != nil {
		return fmt.Errorf("datasources: attachment status: %w", err)
	}
	return nil
}

// Proxied gives the HTTPS targets of the igloo's attached sources as egress
// allowlist entries: the host, with its port when that is not 443, each with
// its source's slug (the first one's, when sources share a target). It goes
// by the status the reconcile loop last recorded, so an attachment that
// ended stops working within a pass.
func (c *Checker) Proxied(ctx context.Context, iglooID string) (map[string]string, error) {
	targets, err := c.proxied(ctx, iglooID)
	out := make(map[string]string, len(targets))
	for _, t := range targets {
		if _, ok := out[t.entry]; !ok {
			out[t.entry] = t.slug
		}
	}
	return out, err
}

// Direct lists the hosts of the igloo's attached sources that it reaches
// without the egress proxy, for its no_proxy (spec §7.5). Drives are the
// node's to reach. It goes by the last recorded status, as Proxied does.
func (c *Checker) Direct(ctx context.Context, iglooID string) ([]string, error) {
	attached, err := c.Access.Attachments(ctx, iglooID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, at := range attached {
		if at.Status != "attached" {
			continue
		}
		src, err := c.Catalog.Get(ctx, at.Source)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, t := range src.Targets {
			if src.Enabled && !t.Proxied && !IsDrive(src.Type) {
				out = append(out, t.Host)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// CABundles are the CA bundles of the igloo's attached sources, which its
// trust store needs for their TLS (spec §8.1).
func (c *Checker) CABundles(ctx context.Context, iglooID string) ([]string, error) {
	attached, err := c.Access.Attachments(ctx, iglooID)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, at := range attached {
		if at.Status != "attached" {
			continue
		}
		src, err := c.Catalog.Get(ctx, at.Source)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if src.Enabled && src.Config.CABundle != "" {
			out = append(out, src.Config.CABundle)
		}
	}
	return out, nil
}

// proxiedTarget is one allowlist entry of an attached source.
type proxiedTarget struct{ entry, host, slug string }

func (c *Checker) proxied(ctx context.Context, iglooID string) ([]proxiedTarget, error) {
	attached, err := c.Access.Attachments(ctx, iglooID)
	if err != nil {
		return nil, err
	}
	var out []proxiedTarget
	for _, at := range attached {
		if at.Status != "attached" {
			continue
		}
		src, err := c.Catalog.Get(ctx, at.Source)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, t := range src.Targets {
			switch {
			case !src.Enabled || !t.Proxied:
			case t.Port == 443:
				out = append(out, proxiedTarget{t.Host, t.Host, src.Slug})
			default:
				out = append(out, proxiedTarget{net.JoinHostPort(t.Host, strconv.Itoa(t.Port)), t.Host, src.Slug})
			}
		}
	}
	return out, nil
}
