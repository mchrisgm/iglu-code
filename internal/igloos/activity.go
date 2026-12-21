package igloos

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"time"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// flowKey names one gateway counter: an igloo to a data service port.
type flowKey struct {
	igloo, target netip.Addr
	port          int
}

// countFlows reads the igloo gateway's data counters, once a pass, and
// records what each igloo sent to and got from its attached sources since
// the last read (spec §8.7). The first read after Iglu starts only sets
// where counting begins.
// shortcut: the gateway is asked through the iglu-hostd of nodes running
// igloos; a router VM gateway, or a gateway node running none, is not read.
func (r *Reconciler) countFlows(ctx context.Context, targets []store.ReconcileTargetsRow, now time.Time) {
	if r.Activity == nil || r.Hosts == nil {
		return
	}
	byIP := map[netip.Addr]store.ReconcileTargetsRow{}
	nodes := map[string]bool{}
	for _, t := range targets {
		if t.Ip != nil {
			byIP[*t.Ip] = t
		}
		nodes[t.Node] = true
	}
	seen := map[flowKey]hostapi.FlowCount{}
	complete := true
	for node := range nodes {
		host, err := r.Hosts.For(node)
		if errors.Is(err, hostapi.ErrNoHelper) {
			continue
		}
		var c hostapi.FlowCounts
		if err == nil {
			c, err = host.FlowCounts(ctx)
		}
		if err != nil {
			complete = false
			slog.WarnContext(ctx, "the gateway's data counters could not be read", "event", "data.flow_counts_failed", "node", node, "error", err.Error())
			continue
		}
		for _, f := range c.Flows {
			igloo, err1 := netip.ParseAddr(f.Igloo)
			target, err2 := netip.ParseAddr(f.Target)
			if err1 == nil && err2 == nil {
				seen[flowKey{igloo, target, f.Port}] = f
			}
		}
	}
	var traffic []datasources.Traffic
	for k, f := range seen {
		last, had := r.flows[k]
		if !r.flowsPrimed {
			continue
		}
		grown := func(cur, prev int64) int64 {
			if !had || cur < prev { // new, or forgotten and counted again from 0
				return cur
			}
			return cur - prev
		}
		conns, up, down := grown(f.Connections, last.Connections), grown(f.BytesUp, last.BytesUp), grown(f.BytesDown, last.BytesDown)
		t, ok := byIP[k.igloo]
		if !ok || conns+up+down == 0 {
			continue
		}
		reach, _ := r.dataTargets.Load(t.ID.String())
		m, _ := reach.(map[netip.AddrPort]string)
		slug := m[netip.AddrPortFrom(k.target, uint16(k.port))] //nolint:gosec // G115: nft ports are 0-65535
		if slug == "" {
			continue // no longer attached: its rule is gone with the pass
		}
		traffic = append(traffic, datasources.Traffic{Igloo: t.ID.String(), Owner: t.OwnerID.String(), Source: slug, Hour: now,
			Connections: conns, BytesUp: up, BytesDown: down})
	}
	if complete {
		r.flows, r.flowsPrimed = seen, true
	} else {
		if r.flows == nil {
			r.flows = map[flowKey]hostapi.FlowCount{}
		}
		for k, f := range seen {
			r.flows[k] = f
		}
	}
	if len(traffic) == 0 {
		return
	}
	if err := r.Activity.Record(ctx, traffic); err != nil {
		slog.ErrorContext(ctx, "data usage could not be recorded", "event", "data.usage_failed", "error", err.Error())
	}
}
