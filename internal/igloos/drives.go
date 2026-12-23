package igloos

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/datasources"
	"github.com/mchrisgm/iglu-code/internal/hostapi"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

const (
	// DriveAlertAfter is how long a drive may not answer before its owners
	// are alerted (spec §8.5).
	DriveAlertAfter = 10 * time.Minute
	// DriveUnusedFor is how long a host mount no running igloo binds stays
	// before it is unmounted: long enough for a start to get its igloo running.
	DriveUnusedFor = 5 * time.Minute
)

// nodeDrives is what one reconcile pass knows of the nodes' drive mounts.
type nodeDrives struct {
	mu     sync.Mutex
	mounts map[string][]hostapi.Mount // by node, for the nodes read this pass
	used   map[string]bool            // host mount paths a running igloo binds
	judged []pgtype.UUID              // the running igloos this pass reads
}

// readMounts asks each node with running igloos for its drive mounts, and
// whether each still answers, once a pass (iglu-hostd checks every call).
func (r *Reconciler) readMounts(ctx context.Context, targets []store.ReconcileTargetsRow) {
	r.drives = &nodeDrives{mounts: map[string][]hostapi.Mount{}, used: map[string]bool{}}
	if r.Hosts == nil {
		return
	}
	for _, t := range targets {
		r.drives.judged = append(r.drives.judged, t.ID)
		if _, done := r.drives.mounts[t.Node]; done {
			continue
		}
		r.drives.mounts[t.Node] = nil
		host, err := r.Hosts.For(t.Node)
		if errors.Is(err, hostapi.ErrNoHelper) {
			continue
		}
		var mounts []hostapi.Mount
		if err == nil {
			mounts, err = host.ListMounts(ctx)
		}
		if err != nil {
			slog.WarnContext(ctx, "a node's drive mounts could not be read", "event", "data.drive_list_failed", "node", t.Node, "error", err.Error())
			delete(r.drives.mounts, t.Node) // unknown: nothing on it is judged this pass
			continue
		}
		r.drives.mounts[t.Node] = mounts
	}
}

// driveStates says, for each source the container binds, whether it is
// bound and whether a host mount behind it has stopped answering, and notes
// those mounts as in use. A virtual machine connects its drives itself, so its
// agent says what is wrong with them: nil when it did not answer.
func (r *Reconciler) driveStates(t store.ReconcileTargetsRow, have, problems map[string]string) map[string]datasources.DriveState {
	states := map[string]datasources.DriveState{}
	if IsVM(t.WorkspaceKind) {
		if problems == nil {
			return nil
		}
		for slug, problem := range problems {
			states[slug] = datasources.DriveState{Problem: lastRunes(problem, 300)}
		}
		return states
	}
	nd := r.drives
	if nd == nil {
		nd = &nodeDrives{used: map[string]bool{}}
	}
	nd.mu.Lock()
	defer nd.mu.Unlock()
	stale := map[string]bool{}
	for _, m := range nd.mounts[t.Node] {
		stale[m.Path] = m.Stale
	}
	for key, value := range have {
		if !strings.HasPrefix(key, "mp") {
			continue
		}
		parts := strings.Split(value, ",")
		for _, opt := range parts[1:] {
			name, ok := strings.CutPrefix(opt, "mp="+hostapi.DriveMount+"/")
			if !ok {
				continue
			}
			slug := strings.Split(name, "/")[0]
			st := states[slug]
			st.Bound = true
			st.Unavailable = st.Unavailable || stale[parts[0]]
			st.Names = append(st.Names, name)
			states[slug] = st
			nd.used[parts[0]] = true
		}
	}
	return states
}

// driveProblems is what an agent that answered says is wrong with the drives it
// connects itself, never nil.
func driveProblems(st agentapi.Status) map[string]string {
	out := map[string]string{}
	maps.Copy(out, st.Drives)
	if st.Desktop != nil {
		maps.Copy(out, st.Desktop.Drives)
	}
	return out
}

// driveUpkeep alerts a drive's owners once it has not answered for
// DriveAlertAfter, and unmounts host mounts no running igloo has bound for
// DriveUnusedFor. After a pass where an igloo failed it unmounts nothing,
// since that igloo's mounts are not known.
func (r *Reconciler) driveUpkeep(ctx context.Context, now time.Time) {
	nd := r.drives
	if nd == nil || r.Hosts == nil {
		return
	}
	r.services.mu.Lock()
	incomplete := r.services.incomplete
	r.services.mu.Unlock()
	if r.staleSince == nil {
		r.staleSince, r.unusedSince = map[string]time.Time{}, map[string]time.Time{}
	}
	seen := map[string]bool{}
	for node, mounts := range nd.mounts {
		for _, m := range mounts {
			key := node + ":" + m.Path
			seen[key] = true
			if m.Stale {
				if r.staleSince[key].IsZero() {
					r.staleSince[key] = now
				} else if now.Sub(r.staleSince[key]) >= DriveAlertAfter {
					r.driveAlert(ctx, node, m, r.staleSince[key])
				}
			} else {
				delete(r.staleSince, key)
			}
			prepared := time.Time{}
			if r.svc.Drives != nil {
				prepared = r.svc.Drives.Prepared(m.Path)
			}
			if nd.used[m.Path] || incomplete || now.Sub(prepared) < DriveUnusedFor {
				delete(r.unusedSince, key)
				continue
			}
			if r.unusedSince[key].IsZero() {
				r.unusedSince[key] = now
				continue
			}
			if now.Sub(r.unusedSince[key]) < DriveUnusedFor {
				continue
			}
			if wanted, err := r.awaited(ctx, node, m.Path); err != nil || wanted {
				if err != nil {
					slog.WarnContext(ctx, "it is not known whether an igloo needs a drive, so it stays mounted", "event", "data.drive_unmount_failed", "node", node, "path", m.Path, "error", err.Error())
				}
				delete(r.unusedSince, key) // the grace starts again
				continue
			}
			if err := r.unmount(ctx, node, m.Path); err != nil {
				slog.WarnContext(ctx, "an unused drive could not be unmounted", "event", "data.drive_unmount_failed", "node", node, "path", m.Path, "error", err.Error())
				continue
			}
			delete(r.unusedSince, key)
			slog.InfoContext(ctx, "an unused drive was unmounted", "event", "data.drive_unmounted", "node", node, "path", m.Path)
		}
	}
	// Forget mounts gone from the nodes read this pass.
	for _, since := range []map[string]time.Time{r.staleSince, r.unusedSince} {
		for key := range since {
			node, _, _ := strings.Cut(key, ":")
			if _, read := nd.mounts[node]; read && !seen[key] {
				delete(since, key)
			}
		}
	}
}

// awaited says whether an igloo this pass did not read may need the mount:
// one that is starting, perhaps on another Iglu instance.
func (r *Reconciler) awaited(ctx context.Context, node, path string) (bool, error) {
	d, ok := hostapi.DriveAt(path)
	if !ok {
		return false, nil // unmount refuses it
	}
	return store.New(r.svc.pool).DriveAwaited(ctx, store.DriveAwaitedParams{Node: node, Slug: d.Source, Igloo: d.Igloo, Judged: r.drives.judged})
}

func (r *Reconciler) unmount(ctx context.Context, node, path string) error {
	d, ok := hostapi.DriveAt(path)
	if !ok {
		return fmt.Errorf("%s is not a drive Iglu mounts", path)
	}
	host, err := r.Hosts.For(node)
	if err != nil {
		return err
	}
	return host.Unmount(ctx, d)
}

// driveAlert tells the source's owners, once per outage, that its drive
// has not answered on a node (spec §8.5).
func (r *Reconciler) driveAlert(ctx context.Context, node string, m hostapi.Mount, since time.Time) {
	d, ok := hostapi.DriveAt(m.Path)
	if !ok || r.notices == nil || r.Data == nil {
		return
	}
	src, err := r.Data.Checker.Catalog.Get(ctx, d.Source)
	if err != nil || len(src.Owners) == 0 {
		return
	}
	_, err = r.notices.SendOnce(ctx, fmt.Sprintf("drive-unavailable:%s:%s:%d", node, m.Path, since.Unix()), src.Owners, notify.Notice{
		Kind: notify.DriveUnavailable, Severity: "warning", Link: "/admin/data-sources/" + src.Slug,
		Title: src.Name + " is not answering",
		Body:  fmt.Sprintf("%s (%s) has not answered on node %s since %s. Igloos using it show Drive unavailable until it is back.", src.Name, m.Source, node, since.UTC().Format(noticeTime)),
	})
	if err != nil {
		slog.ErrorContext(ctx, "a drive alert could not be sent", "event", "data.drive_alert_failed", "source", d.Source, "error", err.Error())
	}
}

// holdDrives closes the igloo's bound drives that are outside their hours
// window and opens the rest (spec §8.4).
func (r *Reconciler) holdDrives(ctx context.Context, t store.ReconcileTargetsRow, states map[string]datasources.DriveState) error {
	want := map[string]bool{}
	for _, st := range states {
		for _, name := range st.Names {
			want[name] = st.Suspend
		}
	}
	if err := r.svc.Drives.Hold(ctx, t.Node, int(t.Vmid.Int32), t.ID.String(), want); err != nil {
		return fmt.Errorf("drives: %w", err)
	}
	return nil
}

// DriveFree is the space left on each attached drive as its node reports it
// now, by source slug (spec §8.4). A drive the node has not mounted, or
// cannot be asked about, is absent.
func (s *Service) DriveFree(ctx context.Context, ig Igloo) map[string]uint64 {
	free := map[string]uint64{}
	if s.Drives == nil {
		return free
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	host, err := s.Drives.Hosts.For(ig.Node)
	if errors.Is(err, hostapi.ErrNoHelper) {
		return free
	}
	var mounts []hostapi.Mount
	if err == nil {
		mounts, err = host.ListMounts(ctx)
	}
	if err != nil {
		slog.WarnContext(ctx, "a node's drive mounts could not be read", "event", "data.drive_list_failed", "node", ig.Node, "error", err.Error())
		return free
	}
	own := hostapi.DrivesRoot + "/igloo-" + ig.ID.String() + "/"
	shared := hostapi.DrivesRoot + "/shared/"
	for _, m := range mounts {
		rest, mine := strings.CutPrefix(m.Path, own)
		if !mine {
			var common bool
			if rest, common = strings.CutPrefix(m.Path, shared); !common {
				continue
			}
		}
		slug, _, _ := strings.Cut(rest, "/")
		slug, _, _ = strings.Cut(slug, "+")
		// The igloo's own mount wins over a shared one of the same source.
		if _, have := free[slug]; m.FreeBytes != nil && (mine || !have) {
			free[slug] = *m.FreeBytes
		}
	}
	return free
}
