package igloos

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// gb is a gigabyte, as the igloos.migrate_max_gb cap counts.
const gb = 1 << 30

// MoveTimeout bounds the copy of a work folder, so a stalled agent cannot
// hold a provisioning worker for ever: 20 GB at a slow 5 MB/s fits.
const MoveTimeout = 2 * time.Hour

// MoveCheck says whether a person may move an igloo to its template's newer
// version (spec §12.7 "Move to new template") and returns it: only the
// owner may, only from a running igloo (its agent sends the work folder),
// only when a newer version exists, and only when the work folder fits
// igloos.migrate_max_gb. Nothing changes.
// shortcut: a stopped igloo must be started first, which a blocked igloo
// past its grace period cannot be; moving one that is stopped is STATUS row 13g3.
func (s *Service) MoveCheck(ctx context.Context, id, user string) (Igloo, error) {
	ig, err := s.Get(ctx, id)
	if err != nil {
		return ig, err
	}
	if ig.OwnerID.String() != user {
		return Igloo{}, &Refusal{"owner_only", "Only the igloo's owner can move it: the new igloo is theirs."}
	}
	if ig.Status != "running" {
		return Igloo{}, &Busy{Status: ig.Status}
	}
	notes, err := s.TemplateNotes(ctx)
	if err != nil {
		return Igloo{}, err
	}
	if notes(ig.TemplateID, ig.TemplateVersion).Update == "" {
		return Igloo{}, &Refusal{"no_update", ig.Name + " already uses the newest version of its template."}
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

func (s *Service) copyWork(ctx context.Context, old Igloo, to Agent, detail func(string) error) (agentapi.Restored, error) {
	ctx, cancel := context.WithTimeout(ctx, MoveTimeout)
	defer cancel()
	if old.Status != "running" {
		return agentapi.Restored{}, fmt.Errorf("%s is %s, not running", old.Name, old.Status)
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
	if limit := s.days("igloos.migrate_max_gb"); size > int64(limit)*gb {
		return agentapi.Restored{}, fmt.Errorf("the work folder now holds %s, over the %d GB a move carries", amount(size), limit)
	}
	return to.RestoreWork(ctx, &progress{r: tarball, total: size, detail: detail, every: 2 * time.Second})
}

// progress tells detail how far a copy has got, at most once per every.
type progress struct {
	r      io.Reader
	total  int64
	done   int64
	detail func(string) error
	every  time.Duration
	last   time.Time
}

func (p *progress) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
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
