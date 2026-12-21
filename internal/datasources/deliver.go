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
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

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
}

// Changed is an attachment whose status the reconcile loop changed.
type Changed struct {
	Source, Name string
	From, To     string
	Reason       string
}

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
// in error rather than opening anything.
func (d *Delivery) Deliver(ctx context.Context, iglooID, owner, template string, settings map[string]json.RawMessage) ([]Reach, []Changed, error) {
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
		src, _, no, err := d.Checker.Choose(ctx, ch, at.Source, at.Mode)
		if err != nil {
			return nil, nil, err
		}
		status, reason := StatusOf(no)
		var r Reach
		if status == "attached" {
			if r, err = d.reach(ctx, src, allowed); err != nil {
				status, reason = "error", err.Error()
			}
		}
		if status == "attached" {
			reach = append(reach, r)
		}
		if status != at.Status || reason != at.StatusReason {
			if src.ID == "" { // gone from the catalogue: it stays listed as expired
				if src, err = d.Checker.Catalog.Get(ctx, at.Source); err != nil {
					return nil, nil, err
				}
			}
			if err := d.Checker.Access.setStatus(ctx, iglooID, src.ID, status, reason); err != nil {
				return nil, nil, err
			}
			changed = append(changed, Changed{Source: at.Source, Name: src.Name, From: at.Status, To: status, Reason: reason})
		}
	}
	return reach, changed, nil
}

// reach resolves src's direct targets and checks every address against the
// allowed networks.
func (d *Delivery) reach(ctx context.Context, src Source, allowed []netip.Prefix) (Reach, error) {
	r := Reach{Slug: src.Slug}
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
			r.To = append(r.To, netip.AddrPortFrom(a, uint16(t.Port))) //nolint:gosec // G115: ports are checked to 1-65535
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

// Proxied lists the HTTPS targets of the igloo's attached sources as egress
// allowlist entries: the host, with its port when that is not 443. It goes
// by the status the reconcile loop last recorded, so an attachment that
// ended stops working within a pass.
func (c *Checker) Proxied(ctx context.Context, iglooID string) ([]string, error) {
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
			switch {
			case !src.Enabled || !t.Proxied:
			case t.Port == 443:
				out = append(out, t.Host)
			default:
				out = append(out, net.JoinHostPort(t.Host, strconv.Itoa(t.Port)))
			}
		}
	}
	return out, nil
}
