package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Relay hands the leading server's samples to the consoles open on the
// others (spec §15.3), so Proxmox is asked once however many servers run.
// The sample travels through a table, only while such a console is open, and
// a database notice says that there is a new one or, to the leader's
// live-relay worker, that one is wanted.
type Relay struct {
	// Leads says whether this server is the one that samples.
	Leads func() bool
	q     *store.Queries

	mu    sync.Mutex
	count int64         // of samples announced
	news  chan struct{} // closed at each
}

// NewRelay returns the relay through q's database.
func NewRelay(q *store.Queries, leads func() bool) *Relay {
	return &Relay{Leads: leads, q: q, news: make(chan struct{})}
}

// Heard is a notice that there is a new sample.
func (r *Relay) Heard() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.count++
	close(r.news)
	r.news = make(chan struct{})
}

func (r *Relay) announced() (int64, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count, r.news
}

// Publish is the leader's part, every Every: while a console is open on
// another server it samples for it.
func (s *Sampler) Publish(ctx context.Context) error {
	r := s.src.Relay
	if wanted, err := r.q.LiveWanted(ctx); err != nil || !wanted {
		return err
	}
	var p store.RelayLiveParams
	snap, err := s.Fresh(ctx)
	if err != nil {
		p.Failure = err.Error()
	} else if p.Snapshot, err = json.Marshal(snap); err != nil {
		return fmt.Errorf("live: %w", err)
	}
	if err := r.q.RelayLive(ctx, p); err != nil {
		return fmt.Errorf("live: relay: %w", err)
	}
	return nil
}

// waitForLeader is how long a console waits for the leader's first sample.
const waitForLeader = 10 * time.Second

// fromLeader is Fresh on a server that does not lead.
func (s *Sampler) fromLeader(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), waitForLeader) // the answer is everyone's
	defer cancel()
	for {
		count, news := s.src.Relay.announced()
		if now := s.src.Now(); count == s.relayed && now.Sub(s.relayedAt) < Every {
			return s.snapshot, s.failed
		}
		row, err := s.src.Relay.q.WantLive(ctx)
		if err != nil {
			return Snapshot{}, fmt.Errorf("live: relay: %w", err)
		}
		if row.Failure != "waiting" {
			s.relayed, s.relayedAt = count, s.src.Now()
			s.snapshot, s.failed = Snapshot{}, nil
			if row.Failure != "" {
				s.failed = errors.New(row.Failure)
			} else if err := json.Unmarshal(row.Snapshot, &s.snapshot); err != nil {
				s.failed = fmt.Errorf("live: relay: %w", err)
			}
			// Should this server lead next, its sparklines go on from here.
			s.last, s.history = map[int]counters{}, s.snapshot.History
			if s.history == nil {
				s.history = map[string]History{}
			}
			return s.snapshot, s.failed
		}
		select {
		case <-ctx.Done():
			return Snapshot{}, errors.New("live: the leading server sent no sample; another may be taking over")
		case <-news:
		case <-time.After(time.Second): // a notice can be lost
		}
	}
}
