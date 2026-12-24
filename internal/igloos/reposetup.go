package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/repoconfig"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// setupKey names the advisory lock that lets one Iglu instance run a
	// setup pass at a time: "iglusetu" in ASCII.
	setupKey int64 = 0x69676c7573657475
	// SetupEvery is how often a pass looks at igloos' setups when nothing
	// wakes it.
	SetupEvery = 5 * time.Second
	// setupLost is how long a step may go unheard of before it is given up.
	setupLost = 10 * time.Minute
	// setupOutput is how much of a step's output is kept, its end.
	setupOutput = 32 << 10
	// SetupOutputDays is how long it is kept (spec §11.1).
	SetupOutputDays = 30
)

// RepoSetup is a repository's settings file as Iglu read and checked it
// (spec §11.1): reposetup.Look makes one.
type RepoSetup struct {
	Provider, Repo string
	// Ref is the branch or commit the file was read at.
	Ref string
	// Dir is the folder of the clone, and File the file in it.
	Dir, File, SHA256 string
	Config            repoconfig.Config
}

// SetupResult is how one setup step went.
type SetupResult struct {
	Name string `json:"name"`
	// Result is succeeded, failed, timed_out or cancelled.
	Result   string `json:"result"`
	ExitCode *int   `json:"exit_code,omitempty"`
	Reason   string `json:"reason,omitempty"`
	// Run names the step's output; empty when it never began.
	Run       string    `json:"run,omitempty"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
}

// Setup is an igloo's repository setup and how far it is.
type Setup struct {
	RepoSetup
	// State is pending, running, done, failed or undone (after a reset).
	State string
	// Step is the step that runs, comes next or failed, from 0.
	Step      int
	Run       string // the running step's, else empty
	StartedAt time.Time
	Results   []SetupResult
}

var setupActor = audit.Actor{Display: "Iglu (repository setup)"}

func setupView(r store.IglooSetup) (Setup, error) {
	v := Setup{RepoSetup: RepoSetup{Provider: r.Provider, Repo: r.Repo, Ref: r.Ref, Dir: r.Dir, File: r.File, SHA256: r.Sha256},
		State: r.State, Step: int(r.Step), StartedAt: r.SentAt.Time}
	if r.RunID.Valid {
		v.Run = r.RunID.String()
	}
	return v, errors.Join(json.Unmarshal(r.ConfigJson, &v.Config), json.Unmarshal(r.ResultsJson, &v.Results))
}

// SetupOf is the igloo's repository setup, or nil when it has none.
func (s *Service) SetupOf(ctx context.Context, igloo pgtype.UUID) (*Setup, error) {
	r, err := store.New(s.pool).IglooSetup(ctx, igloo)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v, err := setupView(r)
	return &v, err
}

// SetupsOf are the setups of those igloos that have one.
func (s *Service) SetupsOf(ctx context.Context, ids []pgtype.UUID) (map[pgtype.UUID]Setup, error) {
	rows, err := store.New(s.pool).IglooSetups(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[pgtype.UUID]Setup, len(rows))
	for _, r := range rows {
		if out[r.IglooID], err = setupView(r); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// SetupWoken is told when an igloo's setup can go on.
func (s *Service) SetupWoken() <-chan struct{} { return s.setupWake }

func (s *Service) wakeSetup() {
	select {
	case s.setupWake <- struct{}{}:
	default:
	}
}

// addSetup keeps what the repository declares for a new igloo, in the
// transaction that makes the igloo.
func addSetup(ctx context.Context, q *store.Queries, igloo pgtype.UUID, v RepoSetup, now pgtype.Timestamptz) error {
	raw, err := json.Marshal(v.Config)
	if err != nil {
		return err
	}
	return q.InsertIglooSetup(ctx, store.InsertIglooSetupParams{IglooID: igloo, Provider: v.Provider, Repo: v.Repo, Ref: v.Ref, Dir: v.Dir, File: v.File, Sha256: v.SHA256,
		ConfigJson: raw, State: setupStart(v.Config), Now: now})
}

func setupStart(c repoconfig.Config) string {
	if len(c.Setup) == 0 {
		return "done"
	}
	return "pending"
}

// TendSetup runs the setup steps of igloos that have some left, one step at
// a time in each. One igloo's failure is logged and does not stop the others.
func (s *Service) TendSetup(ctx context.Context) error {
	if s.setupBegan.IsZero() {
		s.setupBegan = s.Now()
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var mine bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", setupKey).Scan(&mine); err != nil || !mine {
			return err
		}
		rows, err := store.New(s.pool).OpenIglooSetups(ctx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if err := s.setupOn(ctx, r); err != nil && !errors.Is(err, errStepTaken) {
				slog.WarnContext(ctx, "an igloo's setup could not go on", "event", "igloo.setup_failed", "igloo_id", r.Igloo.ID.String(), "error", err.Error())
			}
		}
		return nil
	})
}

// setupOn takes one igloo's setup further: its next step begins, or one that
// nobody can hear of any more is given up.
func (s *Service) setupOn(ctx context.Context, o store.OpenIglooSetupsRow) error {
	r, ig := o.IglooSetup, o.Igloo
	fail := func(why string) error {
		if err := s.beginStep(ctx, &r); err != nil {
			return err
		}
		return s.endStep(ctx, r, ig, SetupResult{Result: "failed", Reason: why}, "")
	}
	quiet := func(since pgtype.Timestamptz) bool { // a server that has just begun has heard nothing yet
		at := since.Time
		if at.Before(s.setupBegan) {
			at = s.setupBegan
		}
		return since.Valid && s.Now().Sub(at) > setupLost
	}
	switch {
	case r.RunID.Valid && slices.Contains([]string{"stopped", "saved", "archived", "error", "quarantined", "deleting"}, ig.Status):
		return fail("The igloo stopped before this step ended.")
	case ig.Status != "running":
		return nil // it goes on when the igloo runs
	case ig.WorkspaceKind == KindWindowsVM:
		return fail("Setup steps are for Linux igloos, so none ran. Follow the repository's own instructions for Windows.")
	case r.RunID.Valid && quiet(r.HeardAt):
		return fail("The igloo said nothing about this step for 10 minutes.")
	case r.HeardAt.Valid:
		return nil // the step runs
	case o.Held:
		return nil
	case r.RunID.Valid && quiet(r.SentAt):
		return fail("The igloo's agent did not answer for 10 minutes.")
	}
	if ok, err := s.trusts(ctx, ig, r.Repo); err != nil {
		return err
	} else if !ok {
		return fail("Iglu no longer uses the settings file of " + r.Repo + " for this igloo's owner, so its steps do not run.")
	}
	return s.sendStep(ctx, r, ig)
}

// TrustsRepos says which repositories' settings files count for a person
// (spec §11.1): their policy allows it, and an administrator listed the
// repository.
func TrustsRepos(ents map[string]entitlements.Field, settings interface{ Decode(string, any) error }) (func(source.Repo) bool, error) {
	var allowed string
	if f, ok := ents["source.repo_config"]; ok {
		if err := json.Unmarshal(f.Value, &allowed); err != nil {
			return nil, fmt.Errorf("source.repo_config: %w", err)
		}
	}
	var patterns []string
	if allowed == "trusted_only" {
		if err := settings.Decode("source.trusted_repo_patterns", &patterns); err != nil {
			return nil, err
		}
	}
	return func(r source.Repo) bool { return source.Matches(patterns, r) }, nil
}

// trusts asks again, before each step: an igloo's setup is kept, and a reset
// runs it again long after its repository was trusted.
func (s *Service) trusts(ctx context.Context, ig Igloo, repo string) (bool, error) {
	if s.Entitlements == nil {
		return true, nil
	}
	ents, err := s.Entitlements.For(ctx, ig.OwnerID.String())
	if err != nil {
		return false, err
	}
	trusts, err := TrustsRepos(ents, s.Settings)
	return err == nil && trusts(source.Repo{FullName: repo}), err
}

// beginStep gives r's next step a run, unless it has one.
func (s *Service) beginStep(ctx context.Context, r *store.IglooSetup) error {
	if r.RunID.Valid {
		return nil
	}
	run, now := pgtype.UUID{Bytes: uuid.New(), Valid: true}, s.stamp()
	n, err := store.New(s.pool).SetSetupSent(ctx, store.SetSetupSentParams{IglooID: r.IglooID, Step: r.Step, RunID: run, Now: now})
	if err == nil && n == 0 {
		err = errStepTaken
	}
	r.RunID, r.SentAt = run, now
	return err
}

// errStepTaken: the setup was taken back or retried a moment ago.
var errStepTaken = errors.New("the setup changed meanwhile")

// sendStep asks the igloo's agent for the next step. The agent runs an id
// once, so a step whose answer was lost is asked for again.
func (s *Service) sendStep(ctx context.Context, r store.IglooSetup, ig Igloo) error {
	agent, err := s.AgentOf(ig)
	if err != nil {
		return err
	}
	if err := s.beginStep(ctx, &r); err != nil {
		return err
	}
	err = agent.RunSetup(ctx, agentapi.SetupStep{ID: r.RunID.String(), Dir: r.Dir, File: r.File, SHA256: r.Sha256, Step: int(r.Step), MemoryBytes: JobMemory(ig.SettingsJson)})
	if no, ok := errors.AsType[*agentapi.Refused](err); ok {
		why := "The step did not begin: " + no.Message + "."
		if no.Status == http.StatusNotFound {
			why = "The igloo's template is older than repository setup. Move the igloo to the template's newest version."
		}
		return s.endStep(ctx, r, ig, SetupResult{Result: "failed", Reason: why}, "")
	}
	if err != nil {
		return fmt.Errorf("the step is sent again: %w", err)
	}
	return store.New(s.pool).SetSetupHeard(ctx, store.SetSetupHeardParams{IglooID: r.IglooID, RunID: r.RunID, Now: s.stamp()})
}

// JobMemory is the most memory a program Iglu starts may use: 90% of the
// igloo's, so the igloo itself stays usable (spec §23.3).
func JobMemory(settings []byte) int64 {
	var size struct {
		MemoryMB int64 `json:"igloos.memory_mb"`
	}
	_ = json.Unmarshal(settings, &size) // every igloo that was built has one
	return (max(size.MemoryMB, 512) << 20) / 10 * 9
}

// SetupReport takes what an igloo's agent says about a run, when that run is
// a setup step of the igloo's; mine says whether it is.
func (s *Service) SetupReport(ctx context.Context, igloo string, e agentapi.JobEvent) (mine bool, err error) {
	run := toUUID(e.Run)
	r, err := store.New(s.pool).IglooSetupByRun(ctx, store.IglooSetupByRunParams{RunID: run, IglooID: toUUID(igloo)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if e.Event != agentapi.JobEnded {
		return true, store.New(s.pool).SetSetupHeard(ctx, store.SetSetupHeardParams{IglooID: r.IglooID, RunID: run, Now: s.stamp()})
	}
	ig, err := s.Get(ctx, igloo)
	if err != nil {
		return true, err
	}
	v, err := setupView(r)
	if err != nil {
		return true, err
	}
	minutes := 0
	if v.Step < len(v.Config.Setup) {
		minutes = v.Config.Setup[v.Step].TimeoutMinutes
	}
	res := SetupResult{ExitCode: e.ExitCode}
	res.Result, res.Reason = e.Ending(minutes)
	return true, s.endStep(ctx, r, ig, res, s.stepOutput(ctx, ig, e.Run))
}

// stepOutput is the end of what a step printed, as the agent masks it.
func (s *Service) stepOutput(ctx context.Context, ig Igloo, run string) string {
	agent, err := s.AgentOf(ig)
	var out []byte
	if err == nil {
		out, err = agent.JobLog(ctx, run)
	}
	if err != nil {
		slog.WarnContext(ctx, "a setup step's output was not kept", "event", "igloo.setup_output_failed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
	if len(out) > setupOutput {
		out = out[len(out)-setupOutput:]
	}
	return strings.ReplaceAll(strings.ToValidUTF8(string(out), "\uFFFD"), "\x00", "") // which PostgreSQL keeps in no text
}

// SetupOutput is what a step printed: from the igloo while it runs, and for
// 30 days from the igloo's events. Empty for a step that has not begun.
func (s *Service) SetupOutput(ctx context.Context, ig Igloo, step int) (string, error) {
	v, err := s.SetupOf(ctx, ig.ID)
	if err != nil || v == nil {
		return "", err
	}
	switch {
	case step < len(v.Results):
		out, err := store.New(s.pool).SetupOutput(ctx, store.SetupOutputParams{IglooID: ig.ID, Run: v.Results[step].Run})
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return out, err
	case step == v.Step && v.Run != "" && ig.Status == "running":
		return s.stepOutput(ctx, ig, v.Run), nil
	}
	return "", nil
}

// endStep records how the step in r ended, and what comes of the setup.
func (s *Service) endStep(ctx context.Context, r store.IglooSetup, ig Igloo, res SetupResult, output string) error {
	v, err := setupView(r)
	if err != nil {
		return err
	}
	if v.Step >= len(v.Config.Setup) {
		return fmt.Errorf("igloo %s has no setup step %d", ig.ID, v.Step)
	}
	res.Name, res.Run, res.StartedAt, res.EndedAt = v.Config.Setup[v.Step].Name, r.RunID.String(), r.SentAt.Time, s.Now()
	raw, err := json.Marshal([]SetupResult{res})
	if err != nil {
		return err
	}
	next := store.EndSetupStepParams{IglooID: r.IglooID, RunID: r.RunID, State: "failed", Step: r.Step, Result: raw, Now: s.stamp()}
	if res.Result == "succeeded" {
		next.State, next.Step = "running", r.Step+1
		if int(next.Step) == len(v.Config.Setup) {
			next.State = "done"
		}
	}
	var over bool
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.KeepIgloo(ctx, ig.ID); err != nil {
			return err
		}
		if _, err := q.EndSetupStep(ctx, next); errors.Is(err, pgx.ErrNoRows) {
			return nil // said before, or another step took its place
		} else if err != nil {
			return err
		}
		d := map[string]any{"repo": v.Repo, "step": v.Step + 1, "steps": len(v.Config.Setup), "name": res.Name, "result": res.Result, "error": res.Reason, "run": res.Run, "output": output}
		if res.ExitCode != nil {
			d["exit_code"] = *res.ExitCode
		}
		if err := event(ctx, q, ig.ID, "setup.step_ended", d); err != nil || next.State == "running" {
			return err
		}
		over = true
		by := audit.Event{Actor: setupActor, Action: "igloo.setup", TargetType: "igloo", TargetID: ig.ID.String(), Outcome: audit.Success,
			Details: map[string]any{"name": ig.Name, "owner": ig.OwnerID.String(), "repo": v.Repo, "file": v.File, "sha256": v.SHA256, "steps": len(v.Config.Setup)}}
		if next.State == "failed" {
			by.Outcome, by.Details["failed_step"], by.Details["result"] = audit.Failure, v.Step+1, res.Result
		} else if err := event(ctx, q, ig.ID, "setup.done", map[string]any{"repo": v.Repo, "steps": len(v.Config.Setup)}); err != nil {
			return err
		}
		// Nobody was idle while the setup ran.
		return errors.Join(q.MarkIglooActive(ctx, store.MarkIglooActiveParams{ID: ig.ID, At: s.stamp()}), s.audit.Record(ctx, tx, by))
	})
	if err != nil {
		return err
	}
	if next.State == "running" {
		s.wakeSetup()
	}
	if !over || next.State != "failed" || s.Notices == nil {
		return nil
	}
	_, err = s.Notices.Send(ctx, []string{ig.OwnerID.String()}, notify.Notice{
		Kind: notify.IglooSetupFailed, Severity: "warning", Link: "/igloos/" + ig.ID.String(),
		Title: ig.Name + " runs, but its setup failed", Body: fmt.Sprintf("%s: %s did not finish. %s", v.Repo, res.Name, res.Reason),
	})
	return err
}

// RetrySetup runs a repository's setup steps again, from the one that failed
// when the file is still the same. v is the file as it is at the provider
// now: the agent refuses the step when the clone has another.
func (s *Service) RetrySetup(ctx context.Context, by audit.Event, igloo pgtype.UUID, v RepoSetup) error {
	raw, err := json.Marshal(v.Config)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		r, err := q.LockIglooSetup(ctx, igloo)
		if errors.Is(err, pgx.ErrNoRows) {
			return &Refusal{"no_setup", "This igloo was not set up from its repository."}
		}
		if err != nil {
			return err
		}
		was, err := setupView(r)
		if err != nil {
			return err
		}
		if was.State == "pending" || was.State == "running" {
			return &Refusal{"setup_running", "The setup is already running."}
		}
		again := store.RestartIglooSetupParams{IglooID: igloo, Ref: v.Ref, File: v.File, Sha256: v.SHA256, ConfigJson: raw, State: setupStart(v.Config), ResultsJson: []byte("[]"), Now: s.stamp()}
		if was.State == "failed" && was.SHA256 == v.SHA256 && was.Step <= len(was.Results) {
			again.Step = r.Step
			if again.ResultsJson, err = json.Marshal(slices.Concat([]SetupResult{}, was.Results[:was.Step])); err != nil {
				return err
			}
		}
		if err := q.RestartIglooSetup(ctx, again); err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.setup_retry", "igloo", igloo.String(), audit.Success
		by.Details = map[string]any{"repo": was.Repo, "file": v.File, "sha256": v.SHA256, "from_step": again.Step + 1}
		return s.audit.Record(ctx, tx, by)
	})
	if err == nil {
		s.wakeSetup()
	}
	return err
}

// ForgetSetupOutput drops what setup steps printed once it is 30 days old.
func (s *Service) ForgetSetupOutput(ctx context.Context) error {
	_, err := store.New(s.pool).ForgetSetupOutput(ctx, pgtype.Timestamptz{Time: s.Now().AddDate(0, 0, -SetupOutputDays), Valid: true})
	return err
}
