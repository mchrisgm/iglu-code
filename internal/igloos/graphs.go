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
	"saving", "saved", "restoring", "quarantined", "error", "deleting"}

// Graphs reads an igloo's CPU, memory, disk and network over timeframe
// (hour, day or week) from Proxmox, reusing a read for a minute. An igloo
// without a container has no points.
func (s *Service) Graphs(ctx context.Context, ig Igloo, timeframe string) (Graphs, error) {
	if !ig.Vmid.Valid || ig.Node == "" || !slices.Contains(withContainer, ig.Status) {
		return Graphs{Points: []proxmox.RRDPoint{}}, nil
	}
	points, err := s.graphs.get(graphKey{ig.Node, int(ig.Vmid.Int32), timeframe}, s.Now(), func() ([]proxmox.RRDPoint, error) {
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

type graphEntry struct {
	at     time.Time
	points []proxmox.RRDPoint
}

// graphCache keeps each container's last read for graphTTL. Readers share
// the slices, so nobody may change one.
type graphCache struct {
	mu      sync.Mutex
	entries map[graphKey]graphEntry
}

func (c *graphCache) get(k graphKey, now time.Time, read func() ([]proxmox.RRDPoint, error)) ([]proxmox.RRDPoint, error) {
	c.mu.Lock()
	e, ok := c.entries[k]
	c.mu.Unlock()
	if ok && now.Sub(e.at) < graphTTL {
		return e.points, nil
	}
	// shortcut: two readers that miss at once both ask Proxmox; add singleflight if pages ever open in bursts.
	points, err := read()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[graphKey]graphEntry{}
	}
	// Drop what has gone stale, so containers nobody looks at any more do
	// not stay in memory.
	for key, old := range c.entries {
		if now.Sub(old.at) >= graphTTL {
			delete(c.entries, key)
		}
	}
	c.entries[k] = graphEntry{at: now, points: points}
	return points, nil
}
