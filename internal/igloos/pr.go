package igloos

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/source"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// prKey names the advisory lock that lets one Iglu instance look after
	// pull request igloos at a time: "igluprig" in ASCII.
	prKey int64 = 0x69676c7570726967
	// PRsEvery is how often each of their pull requests is looked up (spec §11.2).
	PRsEvery = 10 * time.Minute
)

// What a pull request igloo's repositories hold that is on no remote.
const (
	WorkUnknown = ""
	WorkNone    = "none"
	WorkSome    = "some"
)

// PR is the pull request an igloo is for (spec §11.2), as its pr_ref_json
// keeps it.
type PR struct {
	Provider string `json:"provider"`
	// Repo is the repository the pull request is in, Fork the one its branch
	// is in when that is another.
	Repo         string `json:"repo"`
	Number       int    `json:"number"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	SourceBranch string `json:"source_branch"`
	TargetBranch string `json:"target_branch"`
	Fork         string `json:"fork,omitempty"`
	// HeadSHA is the commit the igloo checked out last, empty before the
	// first time; LatestSHA is the pull request's newest that Iglu knows of.
	HeadSHA   string `json:"head_sha"`
	LatestSHA string `json:"latest_sha"`
	// State is source.Open, Closed or Merged, as last seen, and ClosedAt when
	// Iglu saw that it was no longer open.
	State    string     `json:"state"`
	ClosedAt *time.Time `json:"closed_at,omitempty"`
	// Stopped says the igloo was stopped for that already: who starts it again
	// keeps it running until it is deleted.
	Stopped bool `json:"stopped,omitempty"`
	// Work is WorkNone or WorkSome as the igloo last stopped, WorkUnknown
	// while it runs.
	Work string `json:"unpushed,omitempty"`
}

func (p PR) named() map[string]any {
	return map[string]any{"provider": p.Provider, "repo": p.Repo, "number": p.Number}
}

// PROf is the pull request ig is for; nil for a normal igloo.
func PROf(ig Igloo) (*PR, error) {
	if ig.Kind != "pr" {
		return nil, nil
	}
	var p PR
	if err := json.Unmarshal(ig.PrRefJson, &p); err != nil {
		return nil, fmt.Errorf("the igloo's pull request cannot be read: %w", err)
	}
	return &p, nil
}

// ForPR is what an igloo for pull request p of repo keeps and clones. forks
// says whether one from another repository may be opened: anyone may have
// written that.
func ForPR(repo source.Repo, p source.PullRequest, forks bool) (PR, RepoRef, error) {
	pr := PR{Provider: repo.Provider, Repo: repo.FullName, Number: p.Number, Title: p.Title, URL: p.WebURL, SourceBranch: p.Source, TargetBranch: p.Target,
		Fork: p.Fork, LatestSHA: p.Head, State: p.State, Work: WorkNone}
	ref := RepoRef{Provider: repo.Provider, Repo: repo.FullName, Branch: p.Source, PR: p.Number}
	switch {
	case p.State != source.Open:
		return pr, ref, &Refusal{"pr_closed", fmt.Sprintf("Pull request #%d is no longer open.", p.Number)}
	case p.Fork == "":
	case !forks:
		return pr, ref, &Refusal{"pr_fork", fmt.Sprintf("Pull request #%d comes from another repository, and those cannot be opened here.", p.Number)}
	case repo.Provider == source.GitHub:
		ref.Branch = "" // it is not in this repository
	case p.Fork == source.GoneFork:
		return pr, ref, &Refusal{"pr_fork", fmt.Sprintf("The repository pull request #%d comes from is gone.", p.Number)}
	default:
		ref.Repo = p.Fork // Azure DevOps keeps the branch only there
	}
	return pr, ref, nil
}

// changePR changes what an igloo keeps of its pull request. A normal igloo,
// or one that is gone, is left alone.
func (s *Service) changePR(ctx context.Context, id pgtype.UUID, change func(*PR)) (now PR, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		ig, err := q.LockPRIgloo(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		p, err := PROf(ig)
		if err != nil {
			return err
		}
		was, _ := json.Marshal(p) // strings, numbers and a time always marshal
		change(p)
		now = *p
		raw, _ := json.Marshal(p)
		if bytes.Equal(raw, was) {
			return nil
		}
		return q.SetIglooPR(ctx, store.SetIglooPRParams{ID: id, PrRefJson: raw})
	})
	return now, err
}

// checkedOut keeps the commit an igloo's pull request is at: the newest known
// when head is empty, as from the simulated agent of mock mode.
func (s *Service) checkedOut(ctx context.Context, id pgtype.UUID, head string) error {
	_, err := s.changePR(ctx, id, func(p *PR) {
		if head == "" {
			head = p.LatestSHA
		}
		p.HeadSHA = head
		if p.State == source.Open {
			p.LatestSHA = head
		}
	})
	return err
}

// noteWork keeps what is known of a pull request igloo's unpushed work.
func (s *Service) noteWork(ctx context.Context, id pgtype.UUID, work string) error {
	_, err := s.changePR(ctx, id, func(p *PR) { p.Work = work })
	return err
}

// workIn asks a running pull request igloo's agent for its unpushed work.
func (s *Service) workIn(ctx context.Context, ig Igloo) string {
	if ig.Kind != "pr" {
		return WorkUnknown
	}
	agent, err := s.AgentOf(ig)
	if err != nil {
		return WorkUnknown
	}
	st, err := agent.Status(ctx)
	switch {
	case err != nil:
		return WorkUnknown
	case slices.ContainsFunc(st.Repos, agentapi.RepoStatus.Dirty):
		return WorkSome
	case st.ReposUnread > 0:
		return WorkUnknown
	}
	return WorkNone
}

// UpdatePR brings a running igloo's pull request to its newest commit (spec
// §11.2, "Update to latest"). Work in its folder that is not pushed refuses
// it with UnsavedWork, unless anyway: then the work is gone.
func (s *Service) UpdatePR(ctx context.Context, id string, anyway bool, by audit.Event) (Igloo, error) {
	a := &action{name: "pr_update", from: []string{"running"}, to: "cloning", detail: "Updating to the pull request's newest commit", details: map[string]any{"discarded": anyway}}
	var ref RepoRef
	a.check = func(ctx context.Context, ig Igloo) error {
		p, err := PROf(ig)
		if err != nil {
			return err
		}
		var refs []RepoRef
		if err := json.Unmarshal(ig.RepoRefsJson, &refs); err != nil {
			return fmt.Errorf("the igloo's repositories cannot be read: %w", err)
		}
		if p == nil || len(refs) == 0 {
			return &Refusal{"no_pr", "This igloo is not for a pull request."}
		}
		ref, a.details["pr"] = refs[0], p.named()
		req, err := s.cloneRequest(ctx, ig.OwnerID, ref)
		if err != nil || anyway {
			return err
		}
		// Asked here so the person can answer; the agent looks again itself.
		repos, _ := s.UnsavedWork(ctx, ig)
		repos = slices.DeleteFunc(repos, func(r agentapi.RepoStatus) bool { return r.Dir != req.Dir || !lostByUpdate(r, req.PR.Branch()) })
		if len(repos) > 0 {
			return &UnsavedWork{Repos: repos}
		}
		return nil
	}
	a.work = func(ctx context.Context, ig Igloo, _ string) error {
		return intact("running", s.updatePR(ctx, ig, ref, anyway))
	}
	return s.act(ctx, id, by, a)
}

// lostByUpdate says whether checking branch out anew may lose work in r. While
// another branch is checked out, its commits are among those elsewhere, which
// are not told apart from stashes.
func lostByUpdate(r agentapi.RepoStatus, branch string) bool {
	if r.Branch != branch {
		return r.Changed > 0 || r.Elsewhere > 0
	}
	return r.Changed > 0 || r.Unpushed > 0
}

func (s *Service) updatePR(ctx context.Context, ig Igloo, ref RepoRef, anyway bool) error {
	agent, err := s.AgentOf(ig)
	if err != nil {
		return err
	}
	req, err := s.cloneRequest(ctx, ig.OwnerID, ref)
	if err != nil {
		return err
	}
	got, err := agent.UpdatePR(ctx, agentapi.PRUpdate{CloneRequest: req, Discard: anyway})
	if no, ok := errors.AsType[*agentapi.Refused](err); ok && no.Status == http.StatusNotFound {
		return s.cloneInto(ctx, ig.ID, ig.OwnerID, agent, ref) // the folder is gone, after a reset say
	}
	if err != nil {
		return fmt.Errorf("the pull request was not updated: %w", err)
	}
	if err := s.checkedOut(ctx, ig.ID, got.Head); err != nil || len(got.Pins) == 0 {
		return err
	}
	return s.honourPins(ctx, ig.ID, ig.OwnerID, agent, got.Dir, got.Pins)
}

// KeepPR makes a pull request igloo a normal one, which nothing cleans up
// (spec §11.2, "Keep"), if its owner may have one more of those: most is
// their igloos.max_igloos.
func (s *Service) KeepPR(ctx context.Context, id string, most int, by audit.Event) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	p, err := PROf(ig)
	if err != nil {
		return ig, err
	}
	if p == nil {
		return ig, &Refusal{"no_pr", "This igloo is not for a pull request."}
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.LockOwnerIgloos(ctx, ig.OwnerID.String()); err != nil {
			return err
		}
		count, err := q.CountIgloosOf(ctx, ig.OwnerID)
		if err != nil {
			return err
		}
		if count.Total >= int64(most) {
			return &Refusal{"igloo_limit", "You have as many igloos as you may, so this one cannot become one of them. Delete one first, or ask for more."}
		}
		if ig, err = q.KeepPRIgloo(ctx, ig.ID); errors.Is(err, pgx.ErrNoRows) {
			return &Busy{Status: "deleting"}
		} else if err != nil {
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.pr_keep", "igloo", ig.ID.String(), audit.Success
		by.Details = map[string]any{"name": ig.Name, "owner": ig.OwnerID.String(), "pr": p.named()}
		return s.audit.Record(ctx, tx, by)
	})
	return ig, err
}

// PRGrace is how long after its pull request closed an igloo is deleted.
func (s *Service) PRGrace() time.Duration {
	return time.Duration(s.days("source.pr_igloo_grace_hours")) * time.Hour
}

// TendPRs looks up the pull request of every pull request igloo, and stops
// and later deletes those of closed ones (spec §11.2). One igloo's failure is
// logged and does not stop the others.
// shortcut: one lookup at a time, about 3 a second; look several up at once
// when a firm has more than a thousand of these igloos.
func (s *Service) TendPRs(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var mine bool
		if err := tx.QueryRow(ctx, "SELECT pg_try_advisory_xact_lock($1)", prKey).Scan(&mine); err != nil || !mine {
			return err
		}
		return s.PRChanged(ctx, "", "", 0)
	})
}

// PRChanged looks after the igloos of one pull request at once, when its
// provider says it changed; with no provider, after all of them.
func (s *Service) PRChanged(ctx context.Context, provider, repo string, number int) error {
	ids, err := store.New(s.pool).PRIgloos(ctx, store.PRIgloosParams{Provider: provider, Repo: repo, Number: int32(number)}) //nolint:gosec // G115: the caller bounds it
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := s.tendPR(ctx, id.String()); err != nil {
			slog.WarnContext(ctx, "a pull request igloo could not be looked after", "event", "igloo.pr_failed", "igloo_id", id.String(), "error", err.Error())
		}
	}
	return ctx.Err()
}

var prActor = audit.Actor{Display: "Iglu (pull request igloos)"}

func (s *Service) tendPR(ctx context.Context, id string) error {
	ig, err := s.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := PROf(ig)
	if err != nil || p == nil {
		return err
	}
	if p.State != source.Merged { // which is for good
		if s.Repos == nil {
			return nil
		}
		_, now, err := s.Repos.Pull(ctx, ig.OwnerID.String(), p.Provider, p.Repo, p.Number)
		switch gone := errors.Is(err, source.ErrNoPull) || errors.Is(err, source.ErrNoRepo); {
		case gone && p.State == source.Open:
			return nil // its owner lost their access, which says nothing about it
		case gone:
		case err != nil:
			return fmt.Errorf("pull request #%d of %s could not be looked up: %w", p.Number, p.Repo, err)
		default:
			if *p, err = s.changePR(ctx, ig.ID, func(p *PR) { p.saw(now, s.Now()) }); err != nil {
				return err
			}
		}
	}
	if p.ClosedAt == nil {
		return nil
	}
	return s.cleanUp(ctx, ig, *p)
}

// saw takes in what a pull request is now.
func (p *PR) saw(now source.PullRequest, at time.Time) {
	p.Title, p.TargetBranch, p.LatestSHA, p.State = now.Title, now.Target, now.Head, now.State
	switch {
	case now.State == source.Open:
		p.ClosedAt, p.Stopped = nil, false
	case p.ClosedAt == nil:
		at = at.UTC().Truncate(time.Second)
		p.ClosedAt = &at
	}
}

// Why the igloo of a closed pull request stays.
var (
	errNotDue        = errors.New("it was kept, or its pull request opened again")
	errUnpushed      = errors.New("it holds work that is not pushed")
	errMaybeUnpushed = errors.New("it may hold work that is not pushed, which Iglu could not check")
)

// cleanUp saves and stops the igloo of a closed pull request once, and
// deletes it when its grace period is over.
func (s *Service) cleanUp(ctx context.Context, ig Igloo, p PR) error {
	due := p.ClosedAt.Add(s.PRGrace())
	by := func() audit.Event {
		return audit.Event{Actor: prActor, Details: map[string]any{"pr": p.named()}}
	}
	was := fmt.Sprintf("Pull request #%d of %s was %s", p.Number, p.Repo, p.State)
	if !p.Stopped {
		if ig.Status == "running" {
			_, err := s.ParkAs(ctx, ig.ID.String(), "its pull request was "+p.State, by())
			if errors.As(err, new(*Busy)) {
				return nil // the next pass looks again
			}
			if err != nil {
				return err
			}
		} else if !slices.Contains([]string{"stopped", "saved", "archived", "error", "quarantined"}, ig.Status) {
			return nil // it is on its way somewhere: look again then
		}
		if _, err := s.changePR(ctx, ig.ID, func(p *PR) { p.Stopped = true }); err != nil {
			return err
		}
		body := was + ", so " + ig.Name + " was saved and stopped. It is deleted after " + due.Format("2 January 2006 at 15:04 UTC") + " unless you keep it."
		return s.aboutPR(ctx, ig, p, "closed", ig.Name+"'s pull request was "+p.State, body)
	}
	if s.Now().Before(due) || ig.LegalHold || ig.NetworkCutAt.Valid || !slices.Contains(deletable, ig.Status) {
		return nil
	}
	if held, err := store.New(s.pool).JobsOnHold(ctx, ig.ID); err != nil || held {
		return err
	}
	e := by()
	e.Details["reason"] = "its pull request was " + p.State
	a := s.deletion()
	allowed := a.check
	a.check = func(ctx context.Context, ig Igloo) error {
		// As it is now: it was listed minutes ago when there are many.
		now, err := duePR(ig)
		if err != nil {
			return err
		}
		work := now.Work
		if ig.Status == "running" {
			work = s.workIn(ctx, ig)
		}
		if err := map[string]error{WorkSome: errUnpushed, WorkUnknown: errMaybeUnpushed}[work]; err != nil {
			return err
		}
		return allowed(ctx, ig)
	}
	a.still = func(ctx context.Context, q *store.Queries, _ Igloo) error {
		ig, err := q.LockPRIgloo(ctx, ig.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotDue
		}
		if err == nil {
			_, err = duePR(ig)
		}
		if err != nil {
			return err
		}
		return cmp.Or(kept(ctx, q, ig), keptJobs(ctx, q, ig))
	}
	_, err := s.act(ctx, ig.ID.String(), e, a)
	switch {
	case errors.Is(err, errNotDue), errors.Is(err, ErrNotFound), errors.As(err, new(*Busy)):
		return nil
	case errors.Is(err, errUnpushed), errors.Is(err, errMaybeUnpushed):
		return s.aboutPR(ctx, ig, p, "work", ig.Name+" was not deleted", was+". The igloo is still there because "+err.Error()+". Delete it yourself, or keep it.")
	}
	return err
}

// duePR is ig's pull request, or errNotDue when it is no reason to delete it.
func duePR(ig Igloo) (*PR, error) {
	p, err := PROf(ig)
	if err == nil && (p == nil || p.ClosedAt == nil) {
		err = errNotDue
	}
	return p, err
}

// aboutPR tells the owner something once for each time the pull request closed.
func (s *Service) aboutPR(ctx context.Context, ig Igloo, p PR, what, title, body string) error {
	if s.Notices == nil {
		return nil
	}
	_, err := s.Notices.SendOnce(ctx, fmt.Sprintf("igloo-pr-%s:%s:%d", what, ig.ID, p.ClosedAt.Unix()), []string{ig.OwnerID.String()},
		notify.Notice{Kind: notify.IglooPRClosed, Severity: "warning", Link: "/igloos/" + ig.ID.String(), Title: title, Body: body})
	return err
}
