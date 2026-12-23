package upgrade

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/servers"
	"github.com/mchrisgm/iglu-code/internal/status"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// How long a new server has to become ready, and how long it has to stay so
// (spec §15.4).
const (
	within = 5 * time.Minute
	steady = 2 * time.Minute
)

// lockKey names the advisory lock that has one server upgraded at a time.
const lockKey int64 = 0x69676c757570 // "igluup"

// Upgrade moves the Iglu server on this host to another release, or back.
type Upgrade struct {
	Pool    *pgxpool.Pool
	Host    Host
	Version string // the release to move to
	// Notice is how long before people are told, when no other server stays.
	Notice time.Duration
	// Backup takes a base backup of the database; nil takes none, and then
	// asks for no configuration bundle either.
	Backup func(ctx context.Context, name string) error
	Audit  *audit.Log
	Say    func(format string, a ...any)

	every, steady, within, bundle time.Duration // tests are quicker
}

// times fills in how long things take, unless a test did.
func (u *Upgrade) times() {
	if u.every == 0 {
		u.every, u.steady, u.within, u.bundle = 5*time.Second, steady, within, 3*time.Minute
	}
}

// alone holds the lock for as long as f takes, so that no other server is
// upgraded meanwhile: people would have none left.
func (u *Upgrade) alone(ctx context.Context, f func() error) error {
	conn, err := u.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", lockKey).Scan(&got); err != nil {
		return err
	}
	if !got {
		return errors.New("another Iglu server is being upgraded now. Wait until it is done")
	}
	defer func() { _, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", lockKey) }()
	return f()
}

// Run upgrades this server, after r was checked and somebody agreed. A new
// server that is not ready in time is taken back, and Run returns why.
func (u *Upgrade) Run(ctx context.Context, r Report) error {
	u.times()
	return u.alone(ctx, func() error {
		from, err := u.before(ctx)
		if err != nil {
			return err
		}
		// One that is stopped is not in the report, and may have to go back too.
		if problems := r.breaks(Server{u.Host.Name, from}); len(problems) > 0 {
			return errors.New(strings.Join(problems, " "))
		}
		id, err := store.New(u.Pool).BeginUpgrade(ctx, store.BeginUpgradeParams{Host: u.Host.Name, FromVersion: from, Version: u.Version})
		if err != nil {
			return err
		}
		state, err := u.run(ctx, r, id)
		detail := ""
		if err != nil {
			detail = err.Error()
		}
		u.end(ctx, id, state, "server.upgrade", from, u.Version, detail)
		return err
	})
}

// before is the release that the server on this host runs, or ran last, and
// that has to be there to go back to.
func (u *Upgrade) before(ctx context.Context) (string, error) {
	last, err := store.New(u.Pool).LastUpgrade(ctx, u.Host.Name)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if last.State == "running" || last.State == "failed" {
		return "", fmt.Errorf("the upgrade of %s to %s was cut off or could not go back, so another one would lose the release that worked. Run iglu-admin upgrade rollback first", u.Host.Name, last.Version)
	}
	all, err := servers.New(u.Pool, "").List(ctx)
	if err != nil {
		return "", err
	}
	for _, s := range slices.Backward(all) { // also one that went silent
		if s.Host == u.Host.Name {
			return s.Version, nil
		}
	}
	switch last.State {
	case "done":
		return last.Version, nil
	case "rolled_back":
		return last.FromVersion, nil
	}
	return "", fmt.Errorf("no Iglu server on %s has said which release it is, so there would be none to go back to. Start it first", u.Host.Name)
}

// run is an upgrade up to its state in the database; preparing and called_off
// are the states in which nothing on this host was changed.
func (u *Upgrade) run(ctx context.Context, r Report, id int64) (state string, err error) {
	begin := time.Now()
	done := func(string) {}
	if r.Alone(u.Host.Name) && u.Notice > 0 {
		begin = begin.Add(u.Notice)
		if done, err = u.tell(ctx, begin); err != nil {
			return "called_off", err
		}
	}
	// The first server to get the release changes the database for all.
	if !slices.ContainsFunc(r.Servers, func(s Server) bool { return s.Version == u.Version }) {
		if err := u.backUp(ctx, r, id); err != nil {
			done("The upgrade was called off.")
			return "called_off", fmt.Errorf("nothing was upgraded: %w", err)
		}
	}
	if wait := time.Until(begin); wait > 0 {
		u.Say("People were told. The upgrade begins at %s.", begin.Format("15:04"))
		if err := sleep(ctx, wait); err != nil {
			done("The upgrade was called off.")
			return "called_off", errors.New("nothing was upgraded: it was called off")
		}
	}
	// What fails already does not count against the new server.
	failing, err := u.Host.Ready(ctx)
	if err == nil && len(failing) > 0 {
		u.Say("Failing already, so the upgrade does not wait for it: %s.", strings.Join(failing, ", "))
	}
	if err := store.New(u.Pool).ReplaceServer(ctx, id); err != nil {
		done("The upgrade was called off.")
		return "called_off", fmt.Errorf("nothing was upgraded: %w", err)
	}
	u.Say("Starting %s.", u.Version)
	err = u.Host.Start(ctx)
	if err == nil {
		err = u.healthy(ctx, u.Version, failing)
	}
	if err == nil {
		done("Iglu was upgraded.")
		return "done", nil
	}
	// From here on Ctrl-C must not leave people without a server.
	ctx = context.WithoutCancel(ctx)
	u.Say("%s is not ready: %v. Going back.", u.Version, err)
	if back := u.Host.Back(ctx); back != nil {
		return "failed", fmt.Errorf("%s is not ready (%w), and the release before could not be started: %w", u.Version, err, back)
	}
	if back := u.answers(ctx); back != nil {
		return "failed", fmt.Errorf("%s was not ready (%w), and the release before does not answer: %w", u.Version, err, back)
	}
	done("Iglu runs the version from before. The upgrade will be tried again another time.")
	return "rolled_back", fmt.Errorf("%s was not ready, so the release before runs again: %w", u.Version, err)
}

// Rollback starts the release that this server ran before its last upgrade,
// also one that was cut off or could not go back.
func (u *Upgrade) Rollback(ctx context.Context) error {
	u.times()
	return u.alone(ctx, func() error {
		last, err := u.Last(ctx)
		if err != nil {
			return err
		}
		if err := u.wayBack(ctx, last.FromVersion); err != nil {
			return err
		}
		failing, _ := u.Host.Ready(ctx)
		u.Say("Starting %s.", last.FromVersion)
		if err := u.Host.Back(ctx); err != nil {
			return err
		}
		ctx := context.WithoutCancel(ctx)
		err = u.healthy(ctx, last.FromVersion, failing)
		detail := ""
		if err != nil {
			detail = err.Error()
			err = fmt.Errorf("%s was started and is not ready: %w", last.FromVersion, err)
		}
		u.end(ctx, last.ID, "rolled_back", "server.rollback", last.Version, last.FromVersion, detail)
		return err
	})
}

// Last is the upgrade of this server that Rollback undoes.
func (u *Upgrade) Last(ctx context.Context) (store.Upgrade, error) {
	last, err := store.New(u.Pool).LastUpgrade(ctx, u.Host.Name)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && last.State == "rolled_back" {
		return last, fmt.Errorf("iglu-admin has upgraded no server on %s since it last went back, so there is no release to go back to", u.Host.Name)
	}
	return last, err
}

// wayBack refuses to start a release that the database no longer suits.
func (u *Upgrade) wayBack(ctx context.Context, version string) error {
	all, err := store.Migrations(ctx, u.Pool)
	if err != nil {
		return err
	}
	return suits(all, version)
}

func suits(all []store.Migration, version string) error {
	for _, m := range all {
		if m.Applied && m.Needs != "" && release.Newer(m.Needs, version) {
			return fmt.Errorf("the migration %s took away what %s uses. To go back, restore the database from before the upgrade (docs/admin/upgrading.md)", m.Name, version)
		}
	}
	return nil
}

// tell puts planned maintenance on the status page and in the app's banner.
// The function it returns takes it away, with a last word.
func (u *Upgrade) tell(ctx context.Context, begin time.Time) (func(string), error) {
	page := status.NewStore(u.Pool)
	end := begin.Add(within + steady)
	post := status.Incident{Kind: status.KindMaintenance, Impact: status.Maintenance, Title: "Iglu is being upgraded", StartsAt: begin, EndsAt: &end, CreatedAt: time.Now(),
		Body: "Iglu will be away for a few minutes. Your igloos keep running, but you cannot open them, and they have no internet or data sources, until it is back."}
	id, err := page.CreateIncident(ctx, post, "")
	if err != nil {
		return nil, err
	}
	ctx = context.WithoutCancel(ctx)
	return func(word string) {
		post, err := page.Incident(ctx, id)
		if err == nil && post.ResolvedAt == nil {
			now := time.Now()
			post.ResolvedAt = &now
			err = page.ChangeIncident(ctx, post, post.Version, word, "")
		}
		if err != nil {
			u.Say("The maintenance is still on the status page: %v. Resolve it in Admin → Status page.", err)
		}
	}, nil
}

// backUp has the running server write a configuration bundle and takes a
// base backup of the database (spec §15.4 "pre-upgrade hook").
func (u *Upgrade) backUp(ctx context.Context, r Report, id int64) error {
	if u.Backup == nil {
		return nil
	}
	if len(r.Servers) == 0 {
		u.Say("No Iglu server runs, so none can write a configuration bundle. The database backup holds the configuration too.")
	} else if err := u.askForBundle(ctx, id); err != nil {
		return err
	}
	u.Say("Backing up the database.")
	return u.Backup(ctx, "iglu-before-"+u.Version+"-"+time.Now().UTC().Format("20060102-150405"))
}

func (u *Upgrade) askForBundle(ctx context.Context, id int64) error {
	u.Say("Waiting for the configuration bundle.")
	q := store.New(u.Pool)
	asked, err := q.AskForBundle(ctx, id)
	if err != nil {
		return err
	}
	if _, err := u.Pool.Exec(ctx, "SELECT pg_notify('iglu_changes', 'worker:config-backup')"); err != nil {
		return err
	}
	for until := time.Now().Add(u.bundle); ; {
		made, err := q.ConfigBackups(ctx)
		if err != nil {
			return err
		}
		if len(made) > 0 && !made[0].CreatedAt.Time.Before(asked.Time) {
			u.Say("The configuration is in %s.", made[0].Path)
			return nil
		}
		if time.Now().After(until) {
			return errors.New("the server that leads wrote no configuration bundle; see the worker config-backup in Admin → System status")
		}
		if err := sleep(ctx, u.every); err != nil {
			return err
		}
	}
}

// healthy waits until the server on this host runs version and has been ready
// for long enough, apart from the checks in failing.
func (u *Upgrade) healthy(ctx context.Context, version string, failing []string) error {
	u.Say("Waiting until it has been ready for %s.", u.steady)
	var since time.Time
	for until := time.Now().Add(u.within); ; {
		problem := u.problem(ctx, version, failing)
		switch {
		case problem == nil && since.IsZero():
			since = time.Now()
		case problem == nil && time.Since(since) >= u.steady:
			return nil
		case problem != nil && time.Now().After(until):
			return problem
		case problem != nil:
			since = time.Time{}
		}
		if err := sleep(ctx, u.every); err != nil {
			return errors.New("it was called off")
		}
	}
}

func (u *Upgrade) problem(ctx context.Context, version string, failing []string) error {
	now, err := u.Host.Ready(ctx)
	if err != nil {
		return err
	}
	if now = slices.DeleteFunc(now, func(c string) bool { return slices.Contains(failing, c) }); len(now) > 0 {
		return fmt.Errorf("these checks fail: %s", strings.Join(now, ", "))
	}
	r := Report{}
	if err := r.running(ctx, u.Pool); err != nil {
		return err
	}
	if !slices.Contains(r.Servers, Server{u.Host.Name, version}) {
		return fmt.Errorf("no server on %s says that it runs %s", u.Host.Name, version)
	}
	return nil
}

// answers waits until the server on this host answers at all.
func (u *Upgrade) answers(ctx context.Context) error {
	for until := time.Now().Add(u.within); ; {
		_, err := u.Host.Ready(ctx)
		if err == nil || time.Now().After(until) {
			return err
		}
		if err := sleep(ctx, u.every); err != nil {
			return err
		}
	}
}

// end records how an upgrade went. The servers matter more than the record,
// so what fails here is only said.
func (u *Upgrade) end(ctx context.Context, id int64, state, action, from, to, detail string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	outcome := audit.Success
	if detail != "" {
		outcome = audit.Failure
	}
	err := errors.Join(
		store.New(u.Pool).EndUpgrade(ctx, store.EndUpgradeParams{ID: id, State: state, Detail: detail}),
		u.Audit.Write(ctx, audit.Event{Action: action, TargetType: "server", TargetID: u.Host.Name, Outcome: outcome,
			Details: map[string]any{"from": from, "to": to, "state": state, "detail": detail}}))
	if err != nil {
		u.Say("What was done is not recorded in Iglu: %v", err)
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
