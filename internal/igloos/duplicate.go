package igloos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Duplicating an igloo (spec §25.1): a new igloo of the same owner whose disk
// is a full clone of the source's, as it is now or as one of its save points
// has it. It is built like any other igloo, but for that first step.

// copyingTo starts the detail of an igloo that is being copied, by which the
// Archiving query knows it from one being archived, as transferringTo does.
const copyingTo = "Being copied to "

// copyWait is how long a duplicate waits for a source that is busy with
// something else, and copyRetry how often it looks.
var copyWait, copyRetry = 10 * time.Minute, 2 * time.Second

// CopyOf is what a duplicate's disk is copied from (igloos.duplicate_from).
type CopyOf struct {
	Igloo string `json:"igloo"`
	Name  string `json:"name"`
	// SavePoint is one of its save points; empty copies its disk as it is.
	SavePoint string `json:"save_point,omitempty"`
	// Stop stops a running source while its disk is copied, instead of
	// copying a snapshot of it as it runs.
	Stop bool `json:"stop,omitempty"`
}

// CopyChoices is what an igloo can be copied from.
type CopyChoices struct {
	// NeedsStop: it runs with network drives, with which Proxmox copies no
	// container, so it has to be stopped for its disk to be copied.
	NeedsStop bool
	// DiskGB is the least disk a copy can have.
	DiskGB     int
	SavePoints []CopyPoint
}

// CopyPoint is a save point to copy from.
type CopyPoint struct {
	SavePoint
	DiskGB int
	// Why it cannot be copied: "drives" when it was taken with network drives
	// connected, "storage" when the storage copies no save point of a virtual
	// machine. Empty when it can be.
	Why string
}

// CopyChoices reads what ig can be copied from.
func (s *Service) CopyChoices(ctx context.Context, ig Igloo) (CopyChoices, error) {
	var c CopyChoices
	have, err := s.pve.Config(ctx, ig.Node, int(ig.Vmid.Int32))
	if err != nil {
		return c, err
	}
	c.NeedsStop, c.DiskGB = ig.Status == "running" && drivesBound(have), diskOf(have, ig)
	points, err := s.SavePoints(ctx, ig)
	if err != nil {
		return c, err
	}
	for _, p := range points {
		if p.evidence() {
			continue
		}
		have, err := s.pve.SnapshotConfig(ctx, ig.Node, int(ig.Vmid.Int32), p.Name)
		if err != nil {
			return c, err
		}
		why, err := s.uncopyable(ctx, ig, p.Name, have)
		if err != nil {
			return c, err
		}
		c.SavePoints = append(c.SavePoints, CopyPoint{SavePoint: p, DiskGB: diskOf(have, ig), Why: why})
	}
	return c, nil
}

// uncopyable is CopyPoint.Why for the save point whose configuration is have.
func (s *Service) uncopyable(ctx context.Context, ig Igloo, savePoint string, have map[string]string) (string, error) {
	if drivesBound(have) {
		return "drives", nil
	}
	if !IsVM(ig.WorkspaceKind) {
		return "", nil
	}
	if ok, err := s.pve.CopiesSnapshot(ctx, ig.Node, int(ig.Vmid.Int32), savePoint); err != nil || !ok {
		return "storage", err
	}
	return "", nil
}

// Copyable refuses to copy an igloo whose state rules it out. It can't be
// done, which is duplicated or exported.
func Copyable(ig Igloo, done string) error {
	switch {
	case ig.Practice:
		return &Refusal{"practice", "A practice igloo can't be " + done + "."}
	case ig.Status == "quarantined" || string(ig.QuarantineJson) != "{}" || ig.NetworkCutAt.Valid:
		return &Refusal{"kept", "This igloo is under review by IT."}
	case ig.Status == "archived":
		return &Refusal{"archived", "This igloo is in the archive, so it can't be " + done + ". Resume it first."}
	case !slices.Contains(copyable, ig.Status):
		return &Busy{Status: ig.Status}
	case ig.AgentVersion != "" && ig.AgentProtocol < agentapi.ProtocolCopy:
		return &Refusal{"old_agent", "The Iglu agent in this igloo is too old for a copy of it to connect, so it can't be " + done + ". Move the igloo to a newer template version first."}
	}
	return nil
}

// copyable are the statuses an igloo may be copied in.
var copyable = []string{"running", "stopped", "saved"}

// copySource checks that ig can be copied from savePoint, or from its disk
// now, and returns the least disk its copy can have, in GB.
func (s *Service) copySource(ctx context.Context, ig Igloo, savePoint string, stop bool) (int, error) {
	if err := Copyable(ig, "duplicated"); err != nil {
		return 0, err
	}
	if savePoint == "" {
		have, err := s.pve.Config(ctx, ig.Node, int(ig.Vmid.Int32))
		if err == nil && ig.Status == "running" && !stop && drivesBound(have) {
			err = &Refusal{"drives_connected", ig.Name + " has network drives connected, so it has to be stopped while it is copied."}
		}
		return diskOf(have, ig), err
	}
	p, err := s.find(ctx, ig, savePoint)
	if err != nil {
		return 0, err
	}
	if p.evidence() {
		return 0, &Refusal{"no_save_point", "This igloo has no save point " + savePoint + " that you can copy."}
	}
	have, err := s.pve.SnapshotConfig(ctx, ig.Node, int(ig.Vmid.Int32), savePoint)
	if err != nil {
		return 0, err
	}
	why, err := s.uncopyable(ctx, ig, savePoint, have)
	switch {
	case err != nil:
		return 0, err
	case why == "drives":
		return 0, &Refusal{"save_point_drives", "This save point was taken with network drives connected, so it can't be copied. Copy the igloo as it is now instead."}
	case why == "storage":
		return 0, &Refusal{"save_point_storage", "The storage of this virtual machine can't copy a save point. Copy the igloo as it is now instead."}
	}
	return diskOf(have, ig), nil
}

// drivesBound says whether a container's configuration has a folder of its
// node mounted: Proxmox then refuses to clone it.
func drivesBound(have map[string]string) bool {
	for k, v := range have {
		if strings.HasPrefix(k, "mp") && strings.HasPrefix(strings.TrimPrefix(v, "volume="), "/") {
			return true
		}
	}
	return false
}

// diskOf is the size of the disk in a guest's configuration, in GB, or
// what the igloo's settings say when it has none.
func diskOf(have map[string]string, ig Igloo) int {
	if mb, ok := diskMB(have[proxmox.SystemDisk(proxmox.IsVM(have))]); ok {
		return int((mb + 1023) / 1024)
	}
	size, _ := readSizes(ig.SettingsJson) // written by Iglu
	return size.DiskGB
}

func diskTooSmall(name string, gb int) error {
	return &Refusal{"disk_too_small", fmt.Sprintf("The disk of %s is %d GB, and a copy can't have a smaller one.", name, gb)}
}

// Duplicate is the new igloo that duplicating src makes (spec §25.1): src's
// owner, template version, settings and language versions, and the
// repositories its disk brings along. It gets no data sources, shares or
// sites, and jobs only with CopyJobs. The caller names it and checks its
// settings against what the owner may have now; Create checks the rest.
func (s *Service) Duplicate(ctx context.Context, src Igloo, savePoint string, stop bool) (NewIgloo, error) {
	if _, err := s.copySource(ctx, src, savePoint, stop); err != nil {
		return NewIgloo{}, err
	}
	n := NewIgloo{
		Owner: src.OwnerID.String(), Description: "Copy of " + src.Name, Template: src.TemplateID, TemplateVersion: src.TemplateVersion,
		Providers: src.ScmProviders, SetupFrom: src.ID.String(), HadAdmin: hadAdmin(src),
		Copy: &CopyOf{Igloo: src.ID.String(), Name: src.Name, SavePoint: savePoint, Stop: stop && savePoint == ""},
	}
	// Iglu writes these columns as JSON of these shapes.
	return n, errors.Join(json.Unmarshal(src.SettingsJson, &n.Settings), json.Unmarshal(src.RuntimesJson, &n.Runtimes), json.Unmarshal(src.RepoRefsJson, &n.Repos))
}

// copiedFrom checks n's source again as n is created, and that n's disk
// holds what it copies.
func (s *Service) copiedFrom(ctx context.Context, n NewIgloo) (Igloo, error) {
	src, err := s.Get(ctx, n.Copy.Igloo)
	if err != nil {
		return src, err
	}
	need, err := s.copySource(ctx, src, n.Copy.SavePoint, n.Copy.Stop)
	if err != nil {
		return src, err
	}
	var gb int
	if err := json.Unmarshal(n.Settings["igloos.disk_gb"], &gb); err != nil || gb < need {
		return src, diskTooSmall(src.Name, need)
	}
	return src, nil
}

// besideSource is the node of the igloo a duplicate is copied from, where its
// disk is made before any move; empty for any other igloo.
func besideSource(ctx context.Context, q *store.Queries, from []byte) (string, error) {
	if from == nil {
		return "", nil
	}
	var c CopyOf
	if err := json.Unmarshal(from, &c); err != nil {
		return "", err
	}
	src, err := q.IglooByID(ctx, toUUID(c.Igloo))
	if errors.Is(err, pgx.ErrNoRows) { // the build says that it is gone
		return "", nil
	}
	return src.Node, err
}

// copyTo is what an igloo's disk is copied for.
type copyTo struct {
	// owner has to own the source still.
	owner pgtype.UUID
	// diskGB is the size of the copy's disk; 0 takes the source's.
	diskGB int
	// check, if set, may refuse the source as it is now.
	check func(ctx context.Context, ig Igloo) error
	// details say in the audit record what it is for.
	details map[string]any
	// made is called once the copy is on its way, with its node, and waiting
	// now and then until it is done. An error of either ends it.
	made    func(node string) error
	waiting func() error
}

// copyDisk makes req's container or VM a full clone of c's igloo and returns the node
// it is on. The source is saving meanwhile, and goes back to what it was.
func (s *Service) copyDisk(ctx context.Context, to copyTo, c CopyOf, req proxmox.CloneRequest) (string, error) {
	details := maps.Clone(to.details)
	details["save_point"] = c.SavePoint
	node := "" // set once the clone is made, whatever becomes of the source after
	a := &action{
		name: "copy", from: copyable, to: "saving", detail: copyingTo + strings.TrimPrefix(req.Hostname, "iglu-"), limit: longTask + time.Hour, quiet: true,
		details: details, ended: make(chan error, 1),
		check: func(ctx context.Context, ig Igloo) error {
			if ig.OwnerID != to.owner { // handed over since the copy was asked for
				return &Refusal{"no_igloo", "It has a new owner."}
			}
			need, err := s.copySource(ctx, ig, c.SavePoint, c.Stop)
			if err == nil && to.diskGB > 0 && need > to.diskGB {
				err = diskTooSmall(ig.Name, need)
			}
			if err == nil && to.check != nil {
				err = to.check(ctx, ig)
			}
			return err
		},
	}
	a.work = func(ctx context.Context, ig Igloo, was string) error {
		clone := func(snapshot string) error {
			req.Node, req.Template, req.Snapshot, req.VM = ig.Node, int(ig.Vmid.Int32), snapshot, IsVM(ig.WorkspaceKind)
			upid, err := s.pve.Clone(ctx, req)
			if err != nil {
				return err
			}
			if err := to.made(ig.Node); err != nil {
				return err
			}
			if err := s.follow(ctx, ig.ID, ig.Status, ig.StatusDetail, upid); err != nil {
				return err
			}
			node = ig.Node
			return nil
		}
		switch {
		case c.SavePoint != "":
			return intact(was, clone(c.SavePoint))
		case was == "running" && !c.Stop && IsVM(ig.WorkspaceKind):
			// Proxmox copies the disk of a VM that runs, and the guest agent
			// holds its file systems still for the last part.
			s.flush(ctx, ig)
			return intact(was, clone(""))
		case was == "running" && !c.Stop:
			return intact(was, s.fromSnapshot(ctx, ig, clone))
		}
		return s.atRest(ctx, ig, was, func() error { return clone("") })
	}

	for until := time.Now().Add(copyWait); ; {
		_, err := s.act(ctx, c.Igloo, audit.Event{}, a)
		if err == nil {
			break
		}
		busy, ok := errors.AsType[*Busy](err)
		switch {
		case errors.Is(err, ErrNotFound):
			return "", fmt.Errorf("%s is gone, so it can't be copied", c.Name)
		case !ok || !slices.Contains(transitional, busy.Status):
			return "", fmt.Errorf("%s can't be copied: %w", c.Name, err)
		case time.Now().After(until):
			return "", fmt.Errorf("%s stayed busy (%s), so it was not copied. Try again once it is running or stopped", c.Name, busy.Status)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(copyRetry):
		}
		if err := to.waiting(); err != nil {
			return "", err
		}
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case err := <-a.ended:
			if node == "" {
				return "", fmt.Errorf("%s was not copied: %w", c.Name, err)
			}
			return node, nil
		case <-tick.C:
			if err := to.waiting(); err != nil {
				return "", err
			}
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

// atRest runs f while an igloo's container or VM is stopped and without network
// drives, and starts it again if it ran. A failure of f does it no harm.
// shortcut: should the server die meanwhile, for a copy or an export, recovery
// puts the igloo in error, as after any save, and its owner restarts it.
func (s *Service) atRest(ctx context.Context, ig Igloo, was string, f func() error) error {
	if was == "running" {
		if err := s.stopWork(ctx, ig); err != nil {
			return err
		}
	}
	err := s.unbindDrives(ctx, ig)
	if err == nil {
		err = f()
	}
	if was == "running" {
		if down := s.startWork(ctx, ig); down != nil {
			return errors.Join(err, down)
		}
	}
	return intact(was, err)
}

// fromSnapshot has clone copy a snapshot of a running igloo, taken once its
// agent has flushed its disks, and removes that snapshot. It is named as an
// autosave: one that a crash leaves behind goes as autosaves go.
func (s *Service) fromSnapshot(ctx context.Context, ig Igloo, clone func(snapshot string) error) error {
	name, vmid := autoPrefix+s.Now().UTC().Format("20060102-150405"), int(ig.Vmid.Int32)
	s.flush(ctx, ig)
	if err := s.task(ctx, func() (string, error) {
		return s.pve.Snapshot(ctx, ig.Node, vmid, name, "Taken by Iglu to copy this igloo")
	}); err != nil {
		return fmt.Errorf("no snapshot could be taken: %w", err)
	}
	err := clone(name)
	if gone := s.task(ctx, func() (string, error) { return s.pve.DeleteSnapshot(ctx, ig.Node, vmid, name) }); gone != nil {
		slog.WarnContext(ctx, "the snapshot an igloo was copied from stays as an autosave", "event", "igloo.copy_snapshot_left", "igloo_id", ig.ID.String(), "snapshot", name, "error", gone.Error())
	}
	return err
}
