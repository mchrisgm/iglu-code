// Package servers lets two or more Iglu servers share one database (spec
// §15.3, "Iglu server high availability"): one of them leads and does what
// must be done once, and each knows of the others.
package servers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/live"
	"github.com/mchrisgm/iglu-code/internal/store"
	"github.com/mchrisgm/iglu-code/internal/workers"
)

const (
	// Lease is how long a leader that went silent still leads for Postgres,
	// which then ends its session and with it its lock (spec §15.3).
	Lease = 15 * time.Second
	// beatEvery is how often a server shows that it runs, and a leader that it
	// still leads. A leader gives up after two of these, before its lease ends.
	beatEvery = 5 * time.Second
)

// leaderKey names the advisory lock the leader holds.
const leaderKey int64 = 0x69676c756c656164 // "iglulead"

// Report is what a server alone knows and the others show.
type Report struct {
	Workers []workers.Worker `json:"workers,omitempty"`
	// Sessions are the workspaces people have open through it, by igloo id.
	Sessions map[string][]live.Session `json:"sessions,omitempty"`
	// OpenData counts the connections igloos have open to data sources through
	// its egress proxy, by igloo id and the source's slug.
	OpenData map[string]map[string]int `json:"open_data,omitempty"`
	// Denied is how many requests its egress proxy has refused since it started.
	Denied float64 `json:"denied,omitempty"`
	// Folders are the marks of the folders the servers must share, by purpose.
	Folders map[string]string `json:"folders,omitempty"`
}

// Instance is one running Iglu server.
type Instance struct {
	ID, Host, Version string
	StartedAt, SeenAt time.Time
	// Leads is set for the one that does what must be done once.
	Leads bool
	// Here is set for the server that answers.
	Here bool
	// Lost is set for one that went silent without saying that it stops.
	Lost   bool
	Report Report
}

// Server is this server among those that share the database.
type Server struct {
	ID, Host, Version string
	// Report tells the others what only this server knows; nil tells nothing.
	Report func() Report
	// Follower never leads: the demo's second server, which only beats.
	Follower bool

	pool    *pgxpool.Pool
	started time.Time
	every   time.Duration // beatEvery; tests are quicker
	lease   time.Duration

	conn *pgx.Conn // holds the leader's lock; used by Run only

	mu      sync.Mutex
	term    context.Context // while this server leads; nil otherwise
	end     context.CancelFunc
	changed chan struct{}     // closed when leading begins or ends
	known   []Instance        // as of the last beat
	folders map[string]string // as of the last check
}

// New returns this server, which joins the others once it runs.
func New(pool *pgxpool.Pool, version string) *Server {
	host, err := os.Hostname()
	if err != nil {
		host = "unknown"
	}
	return &Server{ID: uuid.NewString(), Host: host, Version: version, pool: pool, started: time.Now(),
		every: beatEvery, lease: Lease, changed: make(chan struct{})}
}

// Term returns a context that lasts while this server leads, or nil while it
// does not, and a channel that closes when that changes.
func (s *Server) Term() (term context.Context, changed <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.term, s.changed
}

// Wake has the leader run one of its background workers now, for a change
// made here. Should it get lost, the worker's next turn finds the change.
func (s *Server) Wake(ctx context.Context, name string) {
	if _, err := s.pool.Exec(ctx, "SELECT pg_notify('iglu_changes', 'worker:' || $1::text)", name); err != nil && ctx.Err() == nil {
		slog.WarnContext(ctx, "the leading server was not woken", "event", "servers.wake_failed", "worker", name, "error", err.Error())
	}
}

// Run beats, and leads when no other server does, until ctx ends. It then
// gives up leading at once, so another server takes over within one beat.
func (s *Server) Run(ctx context.Context) {
	defer s.leave(context.WithoutCancel(ctx))
	tick := time.NewTicker(s.every)
	defer tick.Stop()
	failing := false
	for {
		err := s.turn(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil && !failing {
			slog.ErrorContext(ctx, "this server cannot reach the others through the database; it does not lead until it can", "event", "servers.unreachable", "error", err.Error())
		}
		failing = err != nil
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// turn takes or keeps the lead, then beats, within the time to the next one.
func (s *Server) turn(ctx context.Context) error {
	within, cancel := context.WithTimeout(ctx, s.every)
	defer cancel()
	leads, err := s.hold(within)
	if err != nil {
		s.hangUp()
	}
	s.lead(ctx, leads)
	return errors.Join(err, s.beat(within, leads))
}

// hold asks for the leader's lock, or whether this server still has it, on a
// connection of its own: the lock lasts as long as that session.
func (s *Server) hold(ctx context.Context) (leads bool, err error) {
	if s.Follower {
		return false, nil
	}
	if s.conn == nil {
		if s.conn, err = pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig.Copy()); err != nil {
			return false, fmt.Errorf("servers: %w", err)
		}
		if _, err := s.conn.Exec(ctx, "SELECT set_config('idle_session_timeout', $1, false)", fmt.Sprint(s.lease.Milliseconds())); err != nil {
			return false, fmt.Errorf("servers: the lease: %w", err)
		}
	}
	if term, _ := s.Term(); term != nil {
		// The session still lives, so it still holds the lock; but a primary
		// that became a replica no longer speaks for the database.
		var replica bool
		if err := s.conn.QueryRow(ctx, "SELECT pg_is_in_recovery()").Scan(&replica); err != nil || replica {
			return false, errors.Join(errors.New("servers: the lead is lost"), err)
		}
		return true, nil
	}
	if err := s.conn.QueryRow(ctx, "SELECT NOT pg_is_in_recovery() AND pg_try_advisory_lock($1)", leaderKey).Scan(&leads); err != nil {
		return false, fmt.Errorf("servers: %w", err)
	}
	return leads, nil
}

// lead begins or ends leading. ctx is the server's own.
func (s *Server) lead(ctx context.Context, leads bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if leads == (s.term != nil) {
		return
	}
	if leads {
		s.term, s.end = context.WithCancel(ctx)
		slog.InfoContext(ctx, "this server leads: it runs the work that is done once", "event", "servers.leading", "server_id", s.ID)
	} else {
		s.end()
		s.term, s.end = nil, nil
		slog.InfoContext(ctx, "this server no longer leads", "event", "servers.not_leading", "server_id", s.ID)
	}
	close(s.changed)
	s.changed = make(chan struct{})
}

// beat tells the others, and reads what they told.
func (s *Server) beat(ctx context.Context, leads bool) error {
	var id pgtype.UUID
	if err := id.Scan(s.ID); err != nil {
		return err
	}
	told := []byte("{}")
	if s.Report != nil {
		report := s.Report()
		s.mu.Lock()
		report.Folders = s.folders
		s.mu.Unlock()
		var err error
		if told, err = json.Marshal(report); err != nil {
			return err
		}
	}
	q := store.New(s.pool)
	if err := q.BeatServer(ctx, store.BeatServerParams{ID: id, Host: s.Host, Version: s.Version,
		StartedAt: pgtype.Timestamptz{Time: s.started, Valid: true}, Leads: leads, ReportJson: told}); err != nil {
		return fmt.Errorf("servers: %w", err)
	}
	if leads {
		if err := q.ForgetLostServers(ctx); err != nil {
			return fmt.Errorf("servers: %w", err)
		}
	}
	list, err := s.List(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.known = list
	return nil
}

// List reads the servers of the last day, the longest running first.
func (s *Server) List(ctx context.Context) ([]Instance, error) {
	rows, err := store.New(s.pool).Servers(ctx)
	if err != nil {
		return nil, fmt.Errorf("servers: %w", err)
	}
	out := make([]Instance, len(rows))
	for i, r := range rows {
		out[i] = Instance{ID: r.ID.String(), Host: r.Host, Version: r.Version, StartedAt: r.StartedAt.Time, SeenAt: r.SeenAt.Time,
			Here: r.ID.String() == s.ID, Lost: r.SilentSeconds > s.lease.Seconds()}
		out[i].Leads = r.Leads && !out[i].Lost
		if err := json.Unmarshal(r.ReportJson, &out[i].Report); err != nil {
			return nil, fmt.Errorf("servers: a report: %w", err)
		}
	}
	return out, nil
}

// Known returns the servers that ran at the last beat, without asking.
func (s *Server) Known() []Instance {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Instance
	for _, i := range s.known {
		if !i.Lost {
			out = append(out, i)
		}
	}
	return out
}

// OpenData are the igloo's open connections to data sources through every
// server, by the source's slug. own are this server's.
func (s *Server) OpenData(own map[string]map[string]int, igloo string) map[string]int {
	out := map[string]int{}
	maps.Copy(out, own[igloo])
	for _, o := range s.Others() {
		for slug, n := range o.OpenData[igloo] {
			out[slug] += n
		}
	}
	return out
}

// Workers are own, this server's background workers, with the leader's word
// on those that stand by here because their work is done there.
func (s *Server) Workers(own []workers.Worker) []workers.Worker {
	for _, i := range s.Known() {
		if !i.Leads || i.Here {
			continue
		}
		for n, w := range own {
			if at := slices.IndexFunc(i.Report.Workers, func(o workers.Worker) bool { return o.Name == w.Name && !o.Standby }); w.Standby && at >= 0 {
				own[n] = i.Report.Workers[at]
			}
		}
	}
	return own
}

// Others are the reports of the other servers that run.
func (s *Server) Others() []Report {
	var out []Report
	for _, i := range s.Known() {
		if !i.Here {
			out = append(out, i.Report)
		}
	}
	return out
}

// leave stops leading and takes this server off the list.
func (s *Server) leave(ctx context.Context) {
	s.lead(ctx, false)
	s.hangUp()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var id pgtype.UUID
	_ = id.Scan(s.ID)
	if err := store.New(s.pool).ForgetServer(ctx, id); err != nil {
		slog.WarnContext(ctx, "this server is shown as lost until tomorrow: its leaving was not recorded", "event", "servers.leave_failed", "error", err.Error())
	}
}

func (s *Server) hangUp() {
	if s.conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = s.conn.Close(ctx)
	s.conn = nil
}
