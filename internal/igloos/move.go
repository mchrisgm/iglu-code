package igloos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// movable are the statuses an igloo may move from: running, or stopped with
// its container in place.
var movable = []string{"running", "stopped", "saved"}

// gb is a gigabyte, as the igloos.migrate_max_gb cap counts.
const gb = 1 << 30

// tarSlack is what a tar's headers and padding may add to a work folder at
// the cap: about 1 KB for each of the agent's most entries.
var tarSlack int64 = 2 << 30

// MoveTimeout bounds the copy of a work folder, so a stalled agent cannot
// hold a provisioning worker for ever: 20 GB at a slow 5 MB/s fits.
const MoveTimeout = 2 * time.Hour

// MoveCheck says whether a person may move an igloo to its template's newer
// version (spec §12.7 "Move to new template") and returns it: only the
// owner may, only from a running, stopped or saved igloo, only when a newer
// version exists, and only when the work folder fits igloos.migrate_max_gb.
// A stopped igloo's folder is measured when the copy starts, since its agent
// is not up. Nothing changes.
func (s *Service) MoveCheck(ctx context.Context, id, user string) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if ig.OwnerID.String() != user {
		return Igloo{}, &Refusal{"owner_only", "Only the igloo's owner can move it: the new igloo is theirs."}
	}
	if !slices.Contains(movable, ig.Status) {
		return Igloo{}, &Busy{Status: ig.Status}
	}
	notes, err := s.TemplateNotes(ctx)
	if err != nil {
		return Igloo{}, err
	}
	if notes(ig.TemplateID, ig.TemplateVersion).Update == "" {
		return Igloo{}, &Refusal{"no_update", ig.Name + " already uses the newest version of its template."}
	}
	if ig.Status != "running" {
		return ig, nil
	}
	agent, err := s.agent(ig.ID, ig.Ip, ig.AgentCertFingerprint, ig.AgentControlSealed)
	if err != nil {
		return Igloo{}, err
	}
	tarball, size, err := agent.WorkArchive(ctx)
	if err != nil {
		return Igloo{}, fmt.Errorf("the work folder's size could not be read: %w", err)
	}
	_ = tarball.Close() // only the size was wanted
	if limit := s.days("igloos.migrate_max_gb"); size > int64(limit)*gb {
		return Igloo{}, &Refusal{"too_big", fmt.Sprintf("The work folder holds %s; a move carries at most %d GB. Make it smaller first, or ask an admin.", amount(size), limit)}
	}
	return ig, nil
}

// moveWork copies the work folder of the igloo a new one moves from into
// the new one, through Iglu, showing progress in the new igloo's detail
// (spec §12.7). A copy that fails leaves the new igloo empty but running and
// tells the owner, whose work is still in the old igloo; only a database
// failure is returned.
func (s *Service) moveWork(ctx context.Context, id, owner pgtype.UUID, name string, from pgtype.UUID, to Agent, detail func(string) error) error {
	q := store.New(s.pool)
	old, err := q.IglooByID(ctx, from)
	if err != nil {
		return err
	}
	got, err := s.copyWork(ctx, old, to, detail)
	n := notify.Notice{Kind: notify.IglooMoved, Severity: "info", Link: "/?igloo=" + id.String()}
	if err != nil {
		if err := q.ClearIglooMovedFrom(ctx, id); err != nil {
			return err
		}
		if err := event(ctx, q, id, "move.failed", map[string]any{"from": from.String(), "error": err.Error()}); err != nil {
			return err
		}
		n.Severity, n.Title = "warning", "Your work folder was not copied to "+name
		n.Body = "The copy from " + old.Name + " failed: " + err.Error() + ". Your work is still in " + old.Name + "."
	} else {
		if err := event(ctx, q, id, "move.done", map[string]any{"from": from.String(), "files": got.Files, "bytes": got.Bytes}); err != nil {
			return err
		}
		n.Title = "Your work is in " + name
		files := map[bool]string{true: "1 file", false: fmt.Sprintf("%d files", got.Files)}[got.Files == 1]
		n.Body = fmt.Sprintf("%s (%s) copied from %s. Check your work, then delete %s.", files, amount(got.Bytes), old.Name, old.Name)
	}
	if s.Notices == nil {
		return nil
	}
	_, err = s.Notices.Send(ctx, []string{owner.String()}, n)
	return err
}

func (s *Service) copyWork(ctx context.Context, old Igloo, to Agent, detail func(string) error) (_ agentapi.Restored, err error) {
	ctx, cancel := context.WithTimeout(ctx, MoveTimeout)
	defer cancel()
	switch old.Status {
	case "running":
	case "stopped", "saved":
		// Its container runs only for the copy, even when a rule keeps the
		// igloo stopped (a template blocked past its grace period): nothing in
		// it is opened to anyone, and it is stopped again after.
		if err := s.wake(ctx, &old); err != nil {
			return agentapi.Restored{}, err
		}
		// Each report of the copy restarts the old igloo's stuck timer too.
		report := detail
		detail = func(d string) error {
			if err := store.New(s.pool).SetIglooDetail(ctx, store.SetIglooDetailParams{ID: old.ID, Status: "starting", Detail: "Sending its work folder"}); err != nil {
				return err
			}
			return report(d)
		}
		defer func() {
			if serr := s.sleep(context.WithoutCancel(ctx), old); serr != nil && err == nil {
				err = serr
			}
		}()
	default:
		return agentapi.Restored{}, fmt.Errorf("%s is %s, so its work folder cannot be read", old.Name, old.Status)
	}
	from, err := s.agent(old.ID, old.Ip, old.AgentCertFingerprint, old.AgentControlSealed)
	if err != nil {
		return agentapi.Restored{}, err
	}
	tarball, size, err := from.WorkArchive(ctx)
	if err != nil {
		return agentapi.Restored{}, err
	}
	defer func() { _ = tarball.Close() }()
	limit := s.days("igloos.migrate_max_gb")
	if size > int64(limit)*gb {
		return agentapi.Restored{}, fmt.Errorf("the work folder holds %s, over the %d GB a move carries", amount(size), limit)
	}
	// The header was counted before the tar's own walk, so the stream is
	// capped too (spec §31).
	return to.RestoreWork(ctx, &progress{r: tarball, total: size, detail: detail, every: 2 * time.Second, most: int64(limit)*gb + tarSlack})
}

// wake starts a stopped igloo's container for a move's copy. The igloo shows
// starting meanwhile, which also keeps every other action off it. Its agent may
// have new credentials afterwards.
func (s *Service) wake(ctx context.Context, ig *Igloo) error {
	q := store.New(s.pool)
	n, err := q.MoveIglooStatus(ctx, store.MoveIglooStatusParams{ID: ig.ID, Status: "starting", Detail: "Starting to copy its work folder", ExpectedStatus: ig.Status})
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%s changed status, so its work folder was not read", ig.Name)
	}
	have, err := s.pve.Config(ctx, ig.Node, int(ig.Vmid.Int32))
	if err == nil { // a copy needs no GPU, and the one it had may be another's now
		err = s.setGPUs(ctx, ig.Node, int(ig.Vmid.Int32), pgtype.UUID{}, have)
	}
	if err == nil {
		err = s.prepareDrives(ctx, ig.ID, ig.OwnerID, ig.TemplateID, ig.SettingsJson, ig.Node, int(ig.Vmid.Int32))
	}
	if err == nil {
		err = s.task(ctx, func() (string, error) { return s.pve.Start(ctx, ig.Node, int(ig.Vmid.Int32)) })
	}
	if err == nil {
		s.Drives.Started(ctx, ig.Node, int(ig.Vmid.Int32), ig.ID.String())
	}
	if err != nil {
		return errors.Join(fmt.Errorf("%s did not start: %w", ig.Name, err), s.settle(ctx, *ig, "starting"))
	}
	now, _, err := s.awaitAgent(ctx, ig.ID)
	if err != nil {
		return errors.Join(fmt.Errorf("%s's agent did not answer: %w", ig.Name, err), s.sleep(ctx, *ig))
	}
	ig.AgentControlSealed = now.AgentControlSealed
	return q.SetIglooDetail(ctx, store.SetIglooDetailParams{ID: ig.ID, Status: "starting", Detail: "Sending its work folder"})
}

// sleep stops the container wake started and puts the igloo back as it was.
func (s *Service) sleep(ctx context.Context, ig Igloo) error {
	q := store.New(s.pool)
	if _, err := q.MoveIglooStatus(ctx, store.MoveIglooStatusParams{ID: ig.ID, Status: "stopping", Detail: "Shutting down", ExpectedStatus: "starting"}); err != nil {
		return err
	}
	if err := s.shutDown(ctx, ig); err != nil {
		_, merr := q.MarkIglooError(ctx, store.MarkIglooErrorParams{ID: ig.ID, Error: err.Error(), ExpectedStatus: "stopping"})
		return errors.Join(err, merr)
	}
	return s.settle(ctx, ig, "stopping")
}

// settle puts the igloo back in the status it had before wake.
func (s *Service) settle(ctx context.Context, ig Igloo, from string) error {
	_, err := store.New(s.pool).MoveIglooStatus(ctx, store.MoveIglooStatusParams{ID: ig.ID, Status: ig.Status, ExpectedStatus: from})
	return err
}

// progress tells detail how far a copy has got, at most once per every.
type progress struct {
	r      io.Reader
	total  int64
	done   int64
	detail func(string) error
	every  time.Duration
	last   time.Time
	most   int64 // the most bytes that may pass; 0 is no limit
}

func (p *progress) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	if p.most > 0 && p.done > p.most {
		return 0, fmt.Errorf("the work folder grew over the %d GB a move carries while it was being copied", (p.most-tarSlack)/gb)
	}
	if now := time.Now(); now.Sub(p.last) >= p.every {
		p.last = now
		// The tar's headers make done run a little past total.
		if derr := p.detail(fmt.Sprintf("Copying your work folder: %s of %s", amount(min(p.done, p.total)), amount(p.total))); derr != nil {
			return n, derr
		}
	}
	return n, err
}

// amount is a size for people: MB under a gigabyte, else GB.
func amount(bytes int64) string {
	if bytes < 1<<20 {
		return "under 1 MB"
	}
	if bytes < gb {
		return fmt.Sprintf("%.0f MB", float64(bytes)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/gb)
}
