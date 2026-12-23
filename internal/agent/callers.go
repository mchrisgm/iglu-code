package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"
)

// Callers are the addresses calls are accepted from: Iglu's own, which the
// agent is started with, and those of its servers, which Iglu names (spec
// §15.3): each server calls from an address of its own.
type Callers struct {
	Iglu netip.Addr
	// Ask gets the servers' addresses from Iglu; nil asks nobody.
	Ask func(ctx context.Context) ([]netip.Addr, error)

	mu      sync.RWMutex
	servers []netip.Addr

	asking sync.Mutex
	asked  time.Time
}

const (
	// askEvery bounds how often a call from an unknown address asks Iglu.
	askEvery   = 10 * time.Second
	askTimeout = 3 * time.Second
)

// Has says whether a is an address of Iglu's. An unknown one asks Iglu first,
// because a server may have been added since.
func (c *Callers) Has(a netip.Addr) bool {
	a = a.Unmap()
	if c.known(a) {
		return true
	}
	if c.Ask == nil || a.IsLoopback() {
		return false
	}
	c.asking.Lock()
	if time.Since(c.asked) >= askEvery {
		c.refresh()
	}
	c.asking.Unlock()
	return c.known(a)
}

func (c *Callers) known(a netip.Addr) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return a == c.Iglu.Unmap() || slices.Contains(c.servers, a)
}

// Refresh asks Iglu again, so a server that was removed is forgotten.
func (c *Callers) Refresh() {
	c.asking.Lock()
	defer c.asking.Unlock()
	c.refresh()
}

// refresh keeps the addresses it has when Iglu cannot be asked.
func (c *Callers) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), askTimeout)
	defer cancel()
	got, err := c.Ask(ctx)
	c.asked = time.Now()
	if err != nil {
		slog.Warn("Iglu's servers are not known", "event", "agent.servers_unknown", "error", err.Error())
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.servers = got
}

// AskServers asks the internal listener for the addresses Iglu's servers call
// from. It sends no token: the agent of a restore drill's copy holds none
// that works, and Iglu must reach that one too. hc verifies the listener's
// certificate against Iglu's internal CA, so nobody else can answer.
func AskServers(iglu string, hc *http.Client) func(ctx context.Context) ([]netip.Addr, error) {
	return func(ctx context.Context) ([]netip.Addr, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, iglu+"/internal/servers", nil)
		if err != nil {
			return nil, err
		}
		resp, err := hc.Do(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("asking Iglu for its servers: %s", resp.Status)
		}
		var got struct {
			Addresses []netip.Addr `json:"addresses"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&got); err != nil {
			return nil, err
		}
		for i, a := range got.Addresses {
			got.Addresses[i] = a.Unmap()
		}
		return got.Addresses, nil
	}
}
