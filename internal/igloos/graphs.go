package igloos

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// graphTTL is how long a container's statistics are reused (spec §19.3:
// proxied and cached 60 s), so a page left open costs Proxmox one call a
// minute however many people look.
const graphTTL = time.Minute

// Graphs is an igloo's statistics over one timeframe (spec §19.3).
type Graphs struct {
	// StorageOnly is set for a saved igloo: its container is stopped and
	// only its disk means anything.
	StorageOnly bool
	Points      []proxmox.RRDPoint
}

// withContainer are the statuses in which an igloo has a container whose
// statistics mean something. Before cloning there is none; an archived
// igloo's was removed.
var withContainer = []string{"starting", "configuring", "cloning", "running", "stopping", "stopped",
	"saving", "saved", "restoring", "moving", "quarantined", "error", "deleting"}

// Graphs reads an igloo's CPU, memory, disk and network over timeframe
// (hour, day or week) from Proxmox, reusing a read for a minute. An igloo
// without a container has no points.
func (s *Service) Graphs(ctx context.Context, ig Igloo, timeframe string) (Graphs, error) {
	if !ig.Vmid.Valid || ig.Node == "" || !slices.Contains(withContainer, ig.Status) {
		return Graphs{StorageOnly: ig.Status == "archived", Points: []proxmox.RRDPoint{}}, nil
	}
	points, _, err := s.graphs.get(graphKey{ig.Node, int(ig.Vmid.Int32), timeframe}, s.Now(), graphTTL, func() ([]proxmox.RRDPoint, error) {
		return s.pve.RRDData(ctx, ig.Node, int(ig.Vmid.Int32), timeframe)
	})
	if err != nil {
		return Graphs{}, err
	}
	if ig.Status != "saved" {
		return Graphs{Points: points}, nil
	}
	storage := make([]proxmox.RRDPoint, len(points))
	for i, p := range points {
		storage[i] = proxmox.RRDPoint{Time: p.Time, Disk: p.Disk, MaxDisk: p.MaxDisk}
	}
	return Graphs{StorageOnly: true, Points: storage}, nil
}

type graphKey struct {
	node      string
	vmid      int
	timeframe string
}

// expiring keeps each key's last read for ttl. Readers share the values, so
// nobody may change one.
type expiring[K comparable, V any] struct {
	mu      sync.Mutex
	entries map[K]expiringEntry[V]
}

type expiringEntry[V any] struct {
	at    time.Time
	value V
}

func (c *expiring[K, V]) get(k K, now time.Time, ttl time.Duration, read func() (V, error)) (V, time.Time, error) {
	c.mu.Lock()
	e, ok := c.entries[k]
	c.mu.Unlock()
	if ok && now.Sub(e.at) < ttl {
		return e.value, e.at, nil
	}
	// shortcut: two readers that miss at once both read; add singleflight if pages ever open in bursts.
	v, err := read()
	if err != nil {
		var zero V
		return zero, time.Time{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[K]expiringEntry[V]{}
	}
	// Drop what has gone stale, so what nobody looks at any more does not
	// stay in memory.
	for key, old := range c.entries {
		if now.Sub(old.at) >= ttl {
			delete(c.entries, key)
		}
	}
	c.entries[k] = expiringEntry[V]{at: now, value: v}
	return v, now, nil
}
