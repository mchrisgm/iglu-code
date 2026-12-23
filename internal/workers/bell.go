package workers

import "sync"

// Bell tells everyone who listens that something changed.
type Bell struct {
	mu   sync.Mutex
	next chan struct{}
}

// Ring wakes everyone who has asked Heard since the last ring.
func (b *Bell) Ring() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.next != nil {
		close(b.next)
		b.next = nil
	}
}

// Heard returns a channel that closes at the next ring. Ask before looking at
// what the bell is about, so a change while looking is not missed.
func (b *Bell) Heard() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.next == nil {
		b.next = make(chan struct{})
	}
	return b.next
}
