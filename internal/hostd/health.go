package hostd

import (
	"sync"
	"syscall"
	"time"

	"github.com/mchrisgm/iglu-code/internal/hostapi"
)

// ProbeTimeout is how long a drive may take to answer before it is stale.
const ProbeTimeout = 5 * time.Second

// Statfs asks the file system behind path for the bytes free to an
// unprivileged writer, which a network drive answers only while its server
// does.
func Statfs(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil //nolint:gosec // G115: a block size is positive
}

// probes runs one probe per path at a time: a drive whose server is gone can
// hang a call for minutes, and such a path stays stale until it returns
// rather than piling up more calls behind it.
type probes struct {
	mu      sync.Mutex
	pending map[string]bool
}

// stale marks each mount whose probe fails or takes longer than wait.
func (p *probes) stale(probe func(string) (uint64, error), mounts []hostapi.Mount, wait time.Duration) {
	type answer struct {
		i    int
		free uint64
		err  error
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
			free, err := probe(m.Path)
			p.mu.Lock()
			delete(p.pending, m.Path)
			p.mu.Unlock()
			answers <- answer{i, free, err}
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
			if a.err == nil {
				mounts[a.i].FreeBytes = &a.free
			}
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
