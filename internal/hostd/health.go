package hostd

import (
	"sync"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// ProbeTimeout is how long a drive may take to answer before it is stale.
const ProbeTimeout = 5 * time.Second

// Statfs asks the file system behind path for its size, which a network
// drive answers only while its server does.
func Statfs(path string) error {
	var st syscall.Statfs_t
	return syscall.Statfs(path, &st)
}

// probes runs one probe per path at a time: a drive whose server is gone can
// hang a call for minutes, and such a path stays stale until it returns
// rather than piling up more calls behind it.
type probes struct {
	mu      sync.Mutex
	pending map[string]bool
}

// stale marks each mount whose probe fails or takes longer than wait.
func (p *probes) stale(probe func(string) error, mounts []hostapi.Mount, wait time.Duration) {
	type answer struct {
		i   int
		err error
	}
	answers := make(chan answer, len(mounts))
	asked := 0
	p.mu.Lock()
	if p.pending == nil {
		p.pending = map[string]bool{}
	}
	for i, m := range mounts {
		if p.pending[m.Path] {
			mounts[i].Stale = true
			continue
		}
		p.pending[m.Path] = true
		asked++
		go func() {
			err := probe(m.Path)
			p.mu.Lock()
			delete(p.pending, m.Path)
			p.mu.Unlock()
			answers <- answer{i, err}
		}()
	}
	p.mu.Unlock()
	timeout := time.After(wait)
	answered := make([]bool, len(mounts))
	for range asked {
		select {
		case a := <-answers:
			answered[a.i] = true
			mounts[a.i].Stale = a.err != nil
		case <-timeout:
			for i := range mounts {
				if !answered[i] && !mounts[i].Stale {
					mounts[i].Stale = true
				}
			}
			return
		}
	}
}
