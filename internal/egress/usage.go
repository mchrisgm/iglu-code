package egress

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mchrisgm/iglu-code/internal/metrics"
)

// UsageRow is what one igloo's allowed connections to one host carried in a
// minute (§7.5), for metering (§14) and anomaly detection (§17).
type UsageRow struct {
	Igloo, Owner, Host string
	Minute             time.Time
	Connections        int64
	BytesUp, BytesDown int64
}

// Usage counts the allowed connections as they run. Counting is atomic on
// the data path; Take collects and resets, about once a minute.
type Usage struct {
	mu    sync.Mutex
	flows map[*flow]struct{}
}

type flow struct {
	igloo, owner, host string
	opened, closed     atomic.Bool
	up, down           atomic.Int64
}

func (u *Usage) open(ig Igloo, host string) *flow {
	f := &flow{igloo: ig.ID, owner: ig.Owner, host: host}
	f.opened.Store(true)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.flows == nil {
		u.flows = map[*flow]struct{}{}
	}
	u.flows[f] = struct{}{}
	return f
}

func (f *flow) close() { f.closed.Store(true) }

// Take returns what was counted since the last Take, summed per igloo and
// host, and forgets the connections that have closed.
// shortcut: the minute is the one Take runs in, so a minute's bytes can land in the next; fine for metering, finer slices if §17 needs them.
func (u *Usage) Take(now time.Time) []UsageRow {
	minute := now.UTC().Truncate(time.Minute)
	type key struct{ igloo, host string }
	sums := map[key]*UsageRow{}
	var order []key
	u.mu.Lock()
	for f := range u.flows {
		closed := f.closed.Load() // before the counters, so a closed flow's last bytes are in them
		var conns int64
		if f.opened.Swap(false) {
			conns = 1
		}
		up, down := f.up.Swap(0), f.down.Swap(0)
		if closed {
			delete(u.flows, f)
		}
		if conns == 0 && up == 0 && down == 0 {
			continue
		}
		k := key{f.igloo, f.host}
		row := sums[k]
		if row == nil {
			row = &UsageRow{Igloo: f.igloo, Owner: f.owner, Host: f.host, Minute: minute}
			sums[k] = row
			order = append(order, k)
		}
		row.Connections += conns
		row.BytesUp += up
		row.BytesDown += down
	}
	u.mu.Unlock()
	out := make([]UsageRow, len(order))
	for i, k := range order {
		out[i] = *sums[k]
	}
	return out
}

// Flush takes what was counted and hands it to write; what write refuses is
// lost rather than counted twice.
func (u *Usage) Flush(write func(context.Context, []UsageRow) error) func(context.Context) error {
	return func(ctx context.Context) error {
		rows := u.Take(time.Now())
		if len(rows) == 0 {
			return nil
		}
		return write(ctx, rows)
	}
}

// counted is an upstream connection that counts what passes: writes go up
// to the destination, reads come down from it.
type counted struct {
	net.Conn
	f    *flow
	once sync.Once
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.f.down.Add(int64(n))
	metrics.EgressBytesIn.Add(float64(n))
	return n, err
}

func (c *counted) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.f.up.Add(int64(n))
	metrics.EgressBytesOut.Add(float64(n))
	return n, err
}

func (c *counted) Close() error {
	c.once.Do(c.f.close)
	return c.Conn.Close()
}

// CloseWrite keeps half-closing working through the wrapper.
func (c *counted) CloseWrite() error {
	if tc, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return tc.CloseWrite()
	}
	return nil
}
