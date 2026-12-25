package igloos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/release"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Updating the agents and iglu-hostd (spec §15.4). An admin starts the rollout
// of the agent that came with this Iglu. It reaches 5% of the running igloos,
// then 25%, then all of them, each stage after upgrades.rollout_stage_hours, and
// pauses once more than 2% of the igloos it reached have no working new agent.
// At 100% it goes on, for the igloos that were stopped, until the next one.
const (
	// UpdatesEvery is how often TendUpdates looks for something to do.
	UpdatesEvery = 30 * time.Second
	// updatesAtOnce is how many igloos may be between two agents. A release
	// that breaks igloos breaks no more than these before it is noticed.
	updatesAtOnce = 10
	// UpdateSettled is how long a new agent has to run before it counts: after
	// release.LookAfter the old one looks for it, and puts itself back if need be.
	UpdateSettled = release.LookAfter + 30*time.Second
	// updateWait is how long a new agent has to answer at all.
	updateWait = 2 * UpdateSettled
)

// Updates are what came with this Iglu for igloos and nodes.
type Updates struct {
	Programs release.Programs
	// Hold, if set, says why nothing may be updated now, or "".
	Hold func() string
	// Settled is UpdateSettled, but for the mock's agents, which never fail.
	Settled time.Duration
}

func (u Updates) agent() release.File { return u.agentFor(KindContainer) }

// agentFor is the agent for igloos of a kind, all of one release.
func (u Updates) agentFor(kind string) release.File {
	platform := release.Platform
	if kind == KindWindowsVM {
		platform = release.WindowsPlatform
	}
	_, f := u.Programs.Find(release.Agent, platform)
	return f
}

// HostdAfter is the version of the iglu-hostd that came with this Iglu when it is
// newer than version, else "".
func (u Updates) HostdAfter(version string) string {
	if _, f := u.Programs.Find(release.Hostd, release.Platform); f.Version != "" && release.Newer(f.Version, version) {
		return f.Version
	}
	return ""
}

func (u Updates) held() string {
	if u.Hold == nil {
		return ""
	}
	return u.Hold()
}

// AgentRollout is a staged rollout with how far it got.
type AgentRollout = store.AgentRolloutsRow

// Refusals of the calls below.
var (
	ErrNoAgent         = &Refusal{"no_agent", "This Iglu came with no signed agent. Build it with a release key first."}
	ErrRolloutStarted  = &Refusal{"already_started", "This agent has a rollout already, or a newer one does."}
	ErrRolloutPaused   = &Refusal{"not_running", "This rollout is paused or complete already."}
	ErrRolloutResumed  = &Refusal{"not_paused", "This rollout is not paused."}
	ErrRolloutNotFound = &Refusal{"not_found", "There is no rollout of this version."}
)

// AgentStatus is what Admin → Upgrades shows of the agents.
type AgentStatus struct {
	// Version is the agent that came with this Iglu, "" without one.
	Version  string
	Hold     string // why no igloo is updated now
	Agents   []store.AgentVersionsRow
	Rollouts []AgentRollout
	// Failures are the igloos where the newest rollout failed.
	Failures []store.AgentRolloutFailuresRow
}

// AgentStatus reads it.
func (s *Service) AgentStatus(ctx context.Context) (AgentStatus, error) {
	q := store.New(s.pool)
	out := AgentStatus{Version: s.Updates.agent().Version, Hold: s.Updates.held()}
	var err error
	if out.Agents, err = q.AgentVersions(ctx); err != nil {
		return out, err
	}
	if out.Rollouts, err = q.AgentRollouts(ctx); err != nil || len(out.Rollouts) == 0 {
		return out, err
	}
	out.Failures, err = q.AgentRolloutFailures(ctx, out.Rollouts[0].Version)
	return out, err
}

// StartAgentRollout begins the rollout of the agent that came with this Iglu,
// which ends the one before.
func (s *Service) StartAgentRollout(ctx context.Context, by pgtype.UUID) (AgentRollout, error) {
	version := s.Updates.agent().Version
	if version == "" {
		return AgentRollout{}, ErrNoAgent
	}
	all, err := store.New(store.Route(s.pool)).AgentRollouts(ctx)
	if err != nil {
		return AgentRollout{}, err
	}
	if slices.ContainsFunc(all, func(r AgentRollout) bool { return !release.Newer(version, r.Version) }) {
		return AgentRollout{}, ErrRolloutStarted
	}
	tx, err := store.Route(s.pool).Begin(ctx)
	if err != nil {
		return AgentRollout{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := store.New(tx)
	if err := q.EndAgentRollout(ctx); err != nil {
		return AgentRollout{}, err
	}
	if err := q.StartAgentRollout(ctx, store.StartAgentRolloutParams{Version: version, StartedBy: by}); err != nil {
		return AgentRollout{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return AgentRollout{}, err
	}
	return s.agentRollout(ctx, version, nil)
}

// PauseAgentRollout stops a rollout reaching more igloos.
func (s *Service) PauseAgentRollout(ctx context.Context, version, reason string) (AgentRollout, error) {
	n, err := store.New(store.Route(s.pool)).PauseAgentRollout(ctx, store.PauseAgentRolloutParams{Version: version, Reason: reason})
	if err != nil {
		return AgentRollout{}, err
	}
	return s.changedRollout(ctx, version, n, ErrRolloutPaused)
}

// ResumeAgentRollout restarts a paused rollout: its failed igloos are tried again
// and the stage's wait starts over.
func (s *Service) ResumeAgentRollout(ctx context.Context, version string) (AgentRollout, error) {
	n, err := store.New(store.Route(s.pool)).ResumeAgentRollout(ctx, version)
	if err != nil {
		return AgentRollout{}, err
	}
	return s.changedRollout(ctx, version, n, ErrRolloutResumed)
}

func (s *Service) changedRollout(ctx context.Context, version string, n int64, no *Refusal) (AgentRollout, error) {
	if n == 0 {
		return s.agentRollout(ctx, version, no)
	}
	return s.agentRollout(ctx, version, nil)
}

// agentRollout reads one rollout, to answer with no, or without a refusal.
func (s *Service) agentRollout(ctx context.Context, version string, no *Refusal) (AgentRollout, error) {
	all, err := store.New(store.Route(s.pool)).AgentRollouts(ctx)
	if err != nil {
		return AgentRollout{}, err
	}
	i := slices.IndexFunc(all, func(r AgentRollout) bool { return r.Version == version })
	switch {
	case i < 0:
		return AgentRollout{}, ErrRolloutNotFound
	case no != nil:
		return all[i], no
	}
	return all[i], nil
}

// TendUpdates is one pass of the leader over the agents and iglu-hostd.
func (s *Service) TendUpdates(ctx context.Context) error {
	return errors.Join(s.tendAgents(ctx), s.tendHostd(ctx))
}

func (s *Service) tendAgents(ctx context.Context) error {
	q := store.New(s.pool)
	all, err := q.AgentRollouts(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(all, func(r AgentRollout) bool { return !r.CompletedAt.Valid })
	if i < 0 {
		return nil
	}
	version := all[i].Version
	if all[i].Waiting > 0 { // also of a paused one
		if err := s.hearAgents(ctx, version); err != nil {
			return err
		}
	}
	ro, err := s.agentRollout(ctx, version, nil)
	if err != nil || ro.PausedReason != "" {
		return err
	}
	if heard := ro.Updated + ro.Failed; ro.Failed > 0 && ro.Failed*100 > heard*rolloutFailShare {
		reason := fmt.Sprintf("%d of the %d igloos it reached have no working new agent.", ro.Failed, heard)
		n, err := q.PauseAgentRollout(ctx, store.PauseAgentRolloutParams{Version: version, Reason: reason, Automatic: true})
		if err != nil || n == 0 {
			return err
		}
		slog.ErrorContext(ctx, "the agent rollout is paused", "event", "agent.rollout_paused", "version", version, "reason", reason)
		return s.audit.Write(ctx, audit.Event{Action: "agent.rollout.pause", TargetType: "agent", TargetID: version, Outcome: audit.Success,
			Details: map[string]any{"stage": ro.Stage, "reason": reason, "automatic": true}})
	}
	// After going back to the last Iglu, the newer one's agent is not here.
	if s.Updates.agent().Version != version || s.Updates.held() != "" {
		return nil
	}
	due, err := q.AgentsToUpdate(ctx, store.AgentsToUpdateParams{Protocol: agentapi.ProtocolUpdate, Version: version})
	if err != nil {
		return err
	}
	due = slices.DeleteFunc(due, func(ig store.AgentsToUpdateRow) bool {
		return !release.Newer(version, ig.AgentVersion) || s.Updates.agentFor(ig.WorkspaceKind).Version != version
	})
	reached := int(ro.Updated + ro.Failed + ro.Waiting)
	// Rounded up, so that a few igloos have a canary too.
	want := ((reached+len(due))*int(ro.Stage)+99)/100 - reached
	if want > 0 {
		return s.sendAgents(ctx, due, min(want, updatesAtOnce-int(ro.Waiting)))
	}
	return s.advanceAgents(ctx, ro)
}

// advanceAgents moves a rollout to its next stage once the igloos of this one
// have had their new agent for upgrades.rollout_stage_hours.
func (s *Service) advanceAgents(ctx context.Context, ro AgentRollout) error {
	since := ro.StageAt.Time
	if ro.FirstAt.Valid {
		since = ro.FirstAt.Time
	}
	i := slices.Index(rolloutStages, int32(ro.Stage))
	if i < 0 || i == len(rolloutStages)-1 || ro.Updated == 0 || ro.Waiting > 0 ||
		s.Now().Before(since.Add(time.Duration(s.days("upgrades.rollout_stage_hours"))*time.Hour)) {
		return nil
	}
	next := rolloutStages[i+1]
	if err := store.New(s.pool).SetAgentRolloutStage(ctx, store.SetAgentRolloutStageParams{Version: ro.Version, Stage: int16(next)}); err != nil { //nolint:gosec // at most 100
		return err
	}
	return s.audit.Write(ctx, audit.Event{Action: "agent.rollout.advance", TargetType: "agent", TargetID: ro.Version, Outcome: audit.Success,
		Details: map[string]any{"from": ro.Stage, "stage": next}})
}

// sendAgents gives up to want of the igloos in due the new agent, a few at a
// time. An igloo that does not answer or is busy is left for a later pass.
func (s *Service) sendAgents(ctx context.Context, due []store.AgentsToUpdateRow, want int) error {
	var mu sync.Mutex
	var errs []error
	for len(due) > 0 && want > 0 {
		batch := due[:min(want, len(due))]
		due = due[len(batch):]
		var wg sync.WaitGroup
		for _, ig := range batch {
			wg.Go(func() {
				sent, err := s.sendAgent(ctx, ig)
				mu.Lock()
				defer mu.Unlock()
				if sent {
					want--
				}
				errs = append(errs, err)
			})
		}
		wg.Wait()
		if ctx.Err() != nil {
			break
		}
	}
	return errors.Join(errs...)
}

// sendAgent has one igloo's agent become the new one. sent is false when
// nothing happened to it. Only store errors are returned.
func (s *Service) sendAgent(ctx context.Context, ig store.AgentsToUpdateRow) (sent bool, err error) {
	q, f := store.New(s.pool), s.Updates.agentFor(ig.WorkspaceKind)
	agent, status, err := s.agentStatus(ctx, ig.ID)
	if err != nil {
		slog.InfoContext(ctx, "an igloo's agent does not answer, so it is not updated now", "event", "agent.update_later", "igloo_id", ig.ID.String(), "error", err.Error())
		return false, nil
	}
	if !release.Newer(f.Version, status.Version) { // it has one of a newer template
		return false, q.SetIglooAgentVersion(ctx, agentVersion(ig.ID, status))
	}
	row := store.ReachIglooParams{Version: f.Version, IglooID: ig.ID, FromVersion: status.Version}
	if err := q.ReachIgloo(ctx, row); err != nil {
		return false, err
	}
	update := agentapi.Update{File: f}
	if ig.WorkspaceKind != KindWindowsVM { // which has no editor of ours
		update.Clients = s.Updates.Programs.With(f)
	}
	err = agent.Update(ctx, update)
	var no *agentapi.Refused
	switch {
	case errors.As(err, &no) && no.Status == 409:
		return false, q.UnreachIgloo(ctx, store.UnreachIglooParams{Version: f.Version, IglooID: ig.ID})
	case errors.As(err, &no):
		return true, s.agentUpdated(ctx, ig.ID, status.Version, f.Version, no.Message)
	case err != nil: // it may have it all the same: hearAgents finds out
		slog.WarnContext(ctx, "an igloo's agent did not say that it takes the new one", "event", "agent.update_unsure", "igloo_id", ig.ID.String(), "error", err.Error())
	}
	return true, q.ReachIgloo(ctx, row)
}

// agentStatus reaches an igloo's agent and asks how it is.
func (s *Service) agentStatus(ctx context.Context, id pgtype.UUID) (Agent, agentapi.Status, error) {
	ig, err := s.Get(ctx, id.String())
	if err != nil {
		return nil, agentapi.Status{}, err
	}
	agent, err := s.AgentOf(ig)
	if err != nil {
		return nil, agentapi.Status{}, err
	}
	st, err := agent.Status(ctx)
	return agent, st, err
}

// hearAgents looks whether the igloos that were sent the new agent have it.
func (s *Service) hearAgents(ctx context.Context, version string) error {
	rows, err := store.New(s.pool).AgentRolloutSent(ctx, version)
	if err != nil {
		return err
	}
	errs := make([]error, len(rows))
	var wg sync.WaitGroup
	for i, r := range rows { // at most updatesAtOnce
		wg.Go(func() { errs[i] = s.hearAgent(ctx, version, r) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (s *Service) hearAgent(ctx context.Context, version string, r store.AgentRolloutSentRow) error {
	q := store.New(s.pool)
	if r.Status != "running" { // it is due again once it runs
		return q.UnreachIgloo(ctx, store.UnreachIglooParams{Version: version, IglooID: r.IglooID})
	}
	_, st, err := s.agentStatus(ctx, r.IglooID)
	if err == nil && st.Version == version {
		if s.Now().Before(r.At.Time.Add(s.Updates.Settled)) {
			return nil
		}
		if err := q.SetIglooAgentVersion(ctx, agentVersion(r.IglooID, st)); err != nil {
			return err
		}
		return s.agentUpdated(ctx, r.IglooID, r.FromVersion, version, "")
	}
	if ctx.Err() != nil || s.Now().Before(r.At.Time.Add(updateWait)) {
		return ctx.Err()
	}
	problem := "The new agent did not start, and the one before is back."
	if err != nil {
		problem = "No agent answers since the update: " + err.Error()
	}
	return s.agentUpdated(ctx, r.IglooID, r.FromVersion, version, problem)
}

// agentUpdated records how the update of one igloo's agent ended.
func (s *Service) agentUpdated(ctx context.Context, id pgtype.UUID, from, to, problem string) error {
	if err := store.New(s.pool).RecordAgentUpdate(ctx, store.RecordAgentUpdateParams{Version: to, IglooID: id, Ok: problem == "", Error: problem}); err != nil {
		return err
	}
	outcome, details := audit.Success, map[string]any{"from_version": from, "to_version": to}
	if problem != "" {
		outcome, details["error"] = audit.Failure, problem
		slog.WarnContext(ctx, "an igloo has no working new agent", "event", "agent.update_failed", "igloo_id", id.String(), "version", to, "error", problem)
	}
	return s.audit.Write(ctx, audit.Event{Action: "igloo.agent.update", TargetType: "igloo", TargetID: id.String(), Outcome: outcome, Details: details})
}

func agentVersion(id pgtype.UUID, st agentapi.Status) store.SetIglooAgentVersionParams {
	return store.SetIglooAgentVersionParams{ID: id, AgentVersion: st.Version, AgentProtocol: int32(st.Protocol)} //nolint:gosec // a small number of internal/agentapi
}

// tendHostd notes which iglu-hostd each node runs, and updates it on nodes that
// are in maintenance, where no igloo needs it (spec §15.4 "during drain windows").
func (s *Service) tendHostd(ctx context.Context) error {
	if s.Drives == nil || s.Drives.Hosts == nil {
		return nil
	}
	q := store.New(s.pool)
	nodes, err := q.CapacityNodes(ctx)
	if err != nil {
		return err
	}
	path, f := s.Updates.Programs.Find(release.Hostd, release.Platform)
	var errs []error
	for _, n := range nodes {
		host, err := s.Drives.Hosts.For(n.Node)
		if errors.Is(err, hostapi.ErrNoHelper) || !n.Online {
			continue
		}
		now := store.SetHostdParams{Node: n.Node}
		if err == nil {
			now.Version, err = host.Version(ctx)
		}
		if err != nil {
			slog.WarnContext(ctx, "a node's iglu-hostd does not say its version", "event", "hostd.unreachable", "node", n.Node, "error", err.Error())
			continue
		}
		if n.State == "maintenance" && s.Updates.HostdAfter(now.Version) != "" {
			// One try in each maintenance: what stopped it is for a person.
			now.Error = n.HostdError
			if now.Version != "" && now.Error == "" && s.Updates.held() == "" {
				now.Error, err = s.updateHostd(ctx, n.Node, host, path, f, now.Version)
				errs = append(errs, err)
			}
		}
		if now.Version != n.HostdVersion || now.Error != n.HostdError {
			errs = append(errs, q.SetHostd(ctx, now))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) updateHostd(ctx context.Context, node string, host hostapi.Host, path string, f release.File, from string) (problem string, err error) {
	program, err := os.Open(path) //nolint:gosec // the administrator's own folder
	if err != nil {
		return "", err
	}
	defer func() { _ = program.Close() }()
	outcome, details := audit.Success, map[string]any{"from_version": from, "to_version": f.Version}
	problem = "it was sent and does not run yet. If this stays, it did not start, and the one before is back." // until the node says the new version
	if err := host.Update(ctx, f, program); err != nil {
		problem = strings.TrimSpace(err.Error())
		outcome, details["error"] = audit.Failure, problem
	}
	return problem, s.audit.Write(ctx, audit.Event{Action: "cluster.node.hostd_update", TargetType: "node", TargetID: node, Outcome: outcome, Details: details})
}
