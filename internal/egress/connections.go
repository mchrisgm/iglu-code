package egress

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// maxDestinations caps the distinct destinations kept for one igloo between
// writes: a host name is the client's to choose, so an igloo asking for many
// must not fill the database. The rest are counted under an empty host.
const maxDestinations = 500

type destination struct {
	igloo, owner, host string
	port               int
	reason             string
}

// Connections counts the proxy's decisions until they are written to the
// connection log (spec §15.2).
type Connections struct {
	mu     sync.Mutex
	counts map[destination]int64
	kept   map[string]int // destinations held, by igloo
}

// Decided is a Proxy.Decided: reason is empty for an allowed connection.
func (c *Connections) Decided(ig Igloo, host string, port int, reason string) {
	// Postgres text takes neither NUL nor bad UTF-8, and one bad name would
	// lose the whole write.
	host = strings.ToValidUTF8(strings.ReplaceAll(host, "\x00", ""), "")
	host = strings.ToValidUTF8(host[:min(len(host), 253)], "")
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts, c.kept = map[destination]int64{}, map[string]int{}
	}
	d := destination{ig.ID, ig.Owner, host, port, reason}
	if _, held := c.counts[d]; !held {
		if c.kept[ig.ID] >= maxDestinations {
			d.host, d.port = "", 0
		} else {
			c.kept[ig.ID]++
		}
	}
	c.counts[d]++
}

// Write stores what was counted since the last call, in the minute it runs
// in; what the database refuses is lost rather than counted twice.
func (c *Connections) Write(q *store.Queries) func(context.Context) error {
	return func(ctx context.Context) error {
		c.mu.Lock()
		counts := c.counts
		c.counts, c.kept = nil, nil
		c.mu.Unlock()
		minute := pgtype.Timestamptz{Time: time.Now().UTC().Truncate(time.Minute), Valid: true}
		var p store.AddEgressDecisionsParams
		for d, n := range counts {
			var igloo, user pgtype.UUID
			if igloo.Scan(d.igloo) != nil || user.Scan(d.owner) != nil {
				continue
			}
			p.IglooIds, p.UserIds, p.Hosts = append(p.IglooIds, igloo), append(p.UserIds, user), append(p.Hosts, d.host)
			p.Ports, p.Reasons = append(p.Ports, int32(d.port)), append(p.Reasons, d.reason) //nolint:gosec // the proxy takes ports 1 to 65535 only
			p.Minutes, p.Counts = append(p.Minutes, minute), append(p.Counts, n)
		}
		if len(p.IglooIds) == 0 {
			return nil
		}
		if err := q.AddEgressDecisions(ctx, p); err != nil {
			return fmt.Errorf("egress: store the connection log: %w", err)
		}
		return nil
	}
}
