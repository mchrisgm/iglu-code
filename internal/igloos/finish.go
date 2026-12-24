package igloos

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// UnsavedWork refuses Finish while repositories hold work on no remote,
// until the person chooses to save anyway (spec §12.8).
type UnsavedWork struct{ Repos []agentapi.RepoStatus }

func (u *UnsavedWork) Error() string {
	return fmt.Sprintf("%d repositories hold work that is not pushed", len(u.Repos))
}

// RunningJobs refuses Finish while jobs run or wait in the igloo, until the
// person chooses to wait for them or to cancel them (spec §12.8).
type RunningJobs struct{ Runs []store.OpenRunsOfIglooRow }

func (r *RunningJobs) Error() string { return fmt.Sprintf("%d jobs are running", len(r.Runs)) }

// LaterFinish is a Finish to do once the igloo's jobs have finished
// (igloos.finish_after_jobs, spec §12.8).
type LaterFinish struct {
	Note    string `json:"note,omitempty"`
	Keep    int    `json:"keep"`
	Replace string `json:"replace,omitempty"`
	// By is the ID of the person who asked.
	By string `json:"by"`
}

// FinishAfterJobs has a running igloo finish once its jobs have, instead of
// now; the jobs' own pass does it.
func (s *Service) FinishAfterJobs(ctx context.Context, id string, fin LaterFinish, by audit.Event) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	raw, err := json.Marshal(fin)
	if err != nil {
		return Igloo{}, err
	}
	return s.later(ctx, ig, raw, "igloo.finish_after_jobs", by)
}

// KeepRunning forgets a Finish that waits for the igloo's jobs.
func (s *Service) KeepRunning(ctx context.Context, id string, by audit.Event) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil || ig.FinishAfterJobs == nil {
		return ig, err
	}
	return s.later(ctx, ig, nil, "igloo.finish_after_jobs_cancel", by)
}

func (s *Service) later(ctx context.Context, ig Igloo, raw []byte, action string, by audit.Event) (Igloo, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		n, err := store.New(tx).SetFinishAfterJobs(ctx, store.SetFinishAfterJobsParams{ID: ig.ID, FinishAfterJobs: raw})
		if err != nil {
			return err
		}
		if n == 0 {
			return &Busy{Status: ig.Status}
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = action, "igloo", ig.ID.String(), audit.Success
		by.Details = map[string]any{"owner": ig.OwnerID.String()}
		return s.audit.Record(ctx, tx, by)
	})
	ig.FinishAfterJobs = raw
	return ig, err
}

// UnsavedWork asks a running igloo's agent which repositories under the
// work folder hold changes or commits on no remote. checked is false when
// the agent could not be asked, so nothing is known either way.
func (s *Service) UnsavedWork(ctx context.Context, ig Igloo) (repos []agentapi.RepoStatus, checked bool) {
	if ig.Status != "running" {
		return nil, false
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return nil, false
	}
	st, err := agent.Status(ctx)
	if err != nil {
		return nil, false
	}
	repos = []agentapi.RepoStatus{}
	for _, r := range st.Repos {
		if r.Dirty() {
			repos = append(repos, r)
		}
	}
	return repos, true
}

// Finish is what "Finish work" asks for (spec §12.8).
type Finish struct {
	Note string
	// Keep is how many named save points the owner's policy allows
	// (saving.save_points_max). With none, Finish takes an autosave.
	Keep int
	// Replace names the save point to delete when Keep are taken already.
	Replace string
	// Anyway saves although repositories hold unpushed work.
	Anyway bool
	// CancelJobs cancels the igloo's jobs, once nothing else stands in the
	// way; nil refuses with RunningJobs while there are any.
	CancelJobs func(ctx context.Context) error
}

// Finish saves and stops a running igloo: the agent reports unpushed work
// first, then flushes the disks, the container shuts down and the save point
// save-<UTC time> keeps its disk. The igloo is then saved, holding disk but
// no CPU or memory, until it is resumed with Start.
func (s *Service) Finish(ctx context.Context, id string, fin Finish, by audit.Event) (Igloo, error) {
	stamp := s.Now().UTC().Format("20060102-150405")
	name := savePrefix + stamp
	if fin.Keep <= 0 {
		name = autoPrefix + stamp
	}
	details := map[string]any{"save_point": name}
	var still func(context.Context, *store.Queries, Igloo) error
	if fin.Replace != "" {
		details["replaced"], still = fin.Replace, kept
	}
	return s.act(ctx, id, by, &action{
		name: "finish", from: []string{"running"}, to: "saving", detail: "Saving and stopping", done: "saved",
		details: details, still: still,
		check: func(ctx context.Context, ig Igloo) error {
			runs, err := store.New(s.pool).OpenRunsOfIgloo(ctx, ig.ID)
			if err != nil {
				return err
			}
			if len(runs) > 0 && fin.CancelJobs == nil {
				return &RunningJobs{Runs: runs}
			}
			if fin.Keep > 0 {
				if err := s.roomFor(ctx, ig, name, fin); err != nil {
					return err
				}
			}
			if !fin.Anyway {
				if repos, _ := s.UnsavedWork(ctx, ig); len(repos) > 0 {
					return &UnsavedWork{Repos: repos}
				}
			}
			if len(runs) > 0 {
				return fin.CancelJobs(ctx)
			}
			return nil
		},
		work: func(ctx context.Context, ig Igloo, _ string) error {
			s.dropReplacedPatches(ctx, ig)
			programs := s.savePrograms(ctx, ig, name, fin.Note)
			if err := s.stopWork(ctx, ig); err != nil {
				return err
			}
			vmid := int(ig.Vmid.Int32)
			if fin.Replace != "" && fin.Keep > 0 {
				err := kept(ctx, store.New(s.pool), ig) // stopping took a while
				if err == nil {
					err = s.task(ctx, func() (string, error) { return s.pve.DeleteSnapshot(ctx, ig.Node, vmid, fin.Replace) })
				}
				if err != nil {
					return intact("stopped", fmt.Errorf("save point %s could not be replaced: %w", fin.Replace, err))
				}
			}
			if err := s.saveStopped(ctx, ig, name, fin.Note, programs); err != nil {
				return intact("stopped", fmt.Errorf("the save point was not taken: %w", err))
			}
			if fin.Keep <= 0 {
				return intact("stopped", s.pruneAutosaves(ctx, ig))
			}
			return nil
		},
	})
}

// roomFor checks that a named save point can be taken: under the limit, or
// with a named save point of this igloo to replace.
func (s *Service) roomFor(ctx context.Context, ig Igloo, name string, fin Finish) error {
	points, err := s.SavePoints(ctx, ig)
	if err != nil {
		return err
	}
	named, replaceable := 0, false
	for _, p := range points {
		if p.Name == name {
			return &Refusal{"busy", "A save point was taken a moment ago. Try again in a second."}
		}
		if p.Kind == "save" {
			named++
			replaceable = replaceable || p.Name == fin.Replace
		}
	}
	switch {
	case fin.Replace != "" && !replaceable:
		return &Refusal{"no_save_point", "This igloo has no named save point called " + fin.Replace + " to replace."}
	case fin.Replace != "" && ig.LegalHold:
		return &Refusal{"kept", "This igloo is on legal hold, so its save points are kept."}
	case fin.Replace == "" && named >= fin.Keep:
		return &Refusal{"save_points_full", fmt.Sprintf("This igloo keeps %d named save points, as many as your policy allows. Choose one to replace.", named)}
	}
	return nil
}
