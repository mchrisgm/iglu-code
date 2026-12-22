package igloos

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// flowKey names one gateway counter: on a node, an igloo to a data service
// port.
type flowKey struct {
	node          string
	igloo, target netip.Addr
	port          int
}

// countFlows reads the igloo gateways' data counters, once a pass, and
// records what each igloo sent to and got from its attached sources since
// the last read (spec §8.7). The last read is kept in the database, with the
// usage it led to, so every Iglu instance counts on from the same place and
// a restart loses nothing. A node not read this pass (no igloo runs there)
// keeps its record: the gateway keeps its counters too.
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
	var read []string // the nodes that answered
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
			slog.WarnContext(ctx, "the gateway's data counters could not be read", "event", "data.flow_counts_failed", "node", node, "error", err.Error())
			continue
		}
		read = append(read, node)
		for _, f := range c.Flows {
			igloo, err1 := netip.ParseAddr(f.Igloo)
			target, err2 := netip.ParseAddr(f.Target)
			if err1 == nil && err2 == nil {
				seen[flowKey{node, igloo, target, f.Port}] = f
			}
		}
	}
	if len(read) == 0 {
		return
	}
	var traffic []datasources.Traffic
	err := pgx.BeginFunc(ctx, r.svc.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		rows, err := q.DataFlowReads(ctx)
		if err != nil {
			return err
		}
		last := map[flowKey]store.DataFlowRead{}
		for _, row := range rows {
			last[flowKey{row.Node, row.IglooIp, row.TargetIp, int(row.Port)}] = row
		}
		// shortcut: with nothing on record, a server's first read only sets
		// where counting begins, since the counters may be older than Iglu's
		// record of them (an upgrade); a first flow that began while the
		// server was down then loses what it sent before this read.
		begins := !r.flowsPrimed && len(rows) == 0
		var reads store.AddDataFlowReadsParams
		for k, f := range seen {
			reads.Nodes, reads.IglooIps, reads.TargetIps = append(reads.Nodes, k.node), append(reads.IglooIps, k.igloo), append(reads.TargetIps, k.target)
			reads.Ports = append(reads.Ports, int32(k.port)) //nolint:gosec // G115: nft ports are 0-65535
			reads.Connections, reads.BytesUp, reads.BytesDown = append(reads.Connections, f.Connections), append(reads.BytesUp, f.BytesUp), append(reads.BytesDown, f.BytesDown)
			prev, had := last[k]
			grown := func(cur, prev int64) int64 {
				if !had || cur < prev { // new, or forgotten and counted again from 0
					return cur
				}
				return cur - prev
			}
			conns, up, down := grown(f.Connections, prev.Connections), grown(f.BytesUp, prev.BytesUp), grown(f.BytesDown, prev.BytesDown)
			t, ok := byIP[k.igloo]
			if begins || !ok || conns+up+down == 0 {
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
		if err := q.DeleteDataFlowReads(ctx, read); err != nil {
			return err
		}
		if err := q.AddDataFlowReads(ctx, reads); err != nil {
			return err
		}
		return r.Activity.RecordIn(ctx, tx, traffic)
	})
	if err != nil {
		slog.ErrorContext(ctx, "data usage could not be recorded", "event", "data.usage_failed", "error", err.Error())
		return
	}
	r.flowsPrimed = true
	r.Activity.Log.Direct(traffic)
}
