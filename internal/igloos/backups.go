package igloos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Igloo backups (spec §15.3): one vzdump job per schedule class, hour of the
// backup window and retention, named iglu-<class>-<hour>-<daily>-<weekly>-
// <monthly>, kept in step with who may have backups by SyncBackupJobs.
const backupJobPrefix = "iglu-"

// backupExcludes are left out of every igloo backup: the agent's
// credentials, so a restored disk enrols again rather than speaking for
// another igloo, and the secrets on tmpfs. Drive mounts are bind mounts,
// which vzdump never backs up.
var backupExcludes = []string{"/var/lib/iglu", "/run/iglu"}

// retention is the backup.retention policy object.
type retention struct {
	Daily   int `json:"keep_daily"`
	Weekly  int `json:"keep_weekly"`
	Monthly int `json:"keep_monthly"`
}

// prune is the job's prune-backups: what its igloos keep, and at least the
// newest backup.
func (r retention) prune() string {
	if r.Daily == 0 && r.Weekly == 0 && r.Monthly == 0 {
		return "keep-last=1"
	}
	var parts []string
	for _, p := range []struct {
		key string
		n   int
	}{{"keep-daily", r.Daily}, {"keep-weekly", r.Weekly}, {"keep-monthly", r.Monthly}} {
		if p.n > 0 {
			parts = append(parts, p.key+"="+strconv.Itoa(p.n))
		}
	}
	return strings.Join(parts, ",")
}

// window parses backup.window into its start, in minutes after midnight,
// and its length in whole hours (at least one). It may run past midnight.
func window(w string) (start, hours int, err error) {
	from, to, ok := strings.Cut(w, "-")
	if !ok {
		return 0, 0, fmt.Errorf("backup.window %q is not HH:MM-HH:MM", w)
	}
	minutes := func(hm string) (int, error) {
		t, err := time.Parse("15:04", hm)
		return t.Hour()*60 + t.Minute(), err
	}
	if start, err = minutes(from); err != nil {
		return 0, 0, err
	}
	end, err := minutes(to)
	if err != nil {
		return 0, 0, err
	}
	length := (end - start + 24*60) % (24 * 60)
	return start, max(1, length/60), nil
}

type backupJob struct {
	vmids []int
	keep  retention
	at    int // minutes after midnight
}

// SyncBackupJobs makes the cluster's iglu-* backup jobs name exactly the
// igloos whose owners' policy asks for backups, each in a job with its
// owner's retention. With no backup storage set it removes
// them all. It changes a job only when what it would ask for differs.
func (s *Service) SyncBackupJobs(ctx context.Context) error {
	storage, span := "", "01:00-05:00"
	if s.Settings != nil {
		if err := s.Settings.Decode("backup.storage", &storage); err != nil {
			return err
		}
		if err := s.Settings.Decode("backup.window", &span); err != nil {
			return err
		}
	}
	start, hours, err := window(span)
	if err != nil {
		return err
	}
	want := map[string]*backupJob{}
	if storage != "" && s.Entitlements != nil {
		rows, err := store.New(s.pool).BackupCandidates(ctx)
		if err != nil {
			return err
		}
		policy := map[pgtype.UUID]struct {
			schedule string
			keep     retention
		}{}
		for _, r := range rows {
			p, seen := policy[r.OwnerID]
			if !seen {
				ents, err := s.Entitlements.For(ctx, r.OwnerID.String())
				if err != nil {
					return err
				}
				_ = json.Unmarshal(ents["backup.schedule"].Value, &p.schedule) // missing is off
				_ = json.Unmarshal(ents["backup.retention"].Value, &p.keep)
				policy[r.OwnerID] = p
			}
			if p.schedule != "daily" && p.schedule != "weekly" {
				continue
			}
			slot := int(r.Vmid) % hours // spread over the window by container id
			// One job prunes every guest it holds alike, so retention is in its name.
			id := fmt.Sprintf("%s%s-%d-%d-%d-%d", backupJobPrefix, p.schedule, slot, p.keep.Daily, p.keep.Weekly, p.keep.Monthly)
			j := want[id]
			if j == nil {
				j = &backupJob{at: (start + 60*slot) % (24 * 60), keep: p.keep}
				want[id] = j
			}
			j.vmids = append(j.vmids, int(r.Vmid))
		}
	}
	have, err := s.pve.BackupJobs(ctx)
	var refused *proxmox.Error
	if storage == "" && errors.As(err, &refused) && refused.Kind == proxmox.Denied {
		return nil // a token made without a backup storage may not see the jobs, and made none
	}
	if err != nil {
		return err
	}
	for _, h := range have {
		if strings.HasPrefix(h.ID, backupJobPrefix) && want[h.ID] == nil {
			if err := s.pve.DeleteBackupJob(ctx, h.ID); err != nil {
				return err
			}
		}
	}
	for id, j := range want {
		values := url.Values{
			"vmid":          {joinInts(j.vmids)},
			"storage":       {storage},
			"schedule":      {schedule(id, j.at)},
			"mode":          {"snapshot"},
			"enabled":       {"1"},
			"remove":        {"1"},
			"prune-backups": {j.keep.prune()},
			"exclude-path":  backupExcludes,
		}
		values.Set("comment", "Iglu igloo backups "+digest(values))
		i := slices.IndexFunc(have, func(h proxmox.BackupJob) bool { return h.ID == id })
		if i >= 0 && have[i].Comment == values.Get("comment") {
			continue
		}
		if err := s.pve.SetBackupJob(ctx, id, values, i >= 0); err != nil {
			return err
		}
	}
	return nil
}

// schedule is a job's systemd calendar event: daily at its hour, weekly on
// Sundays.
func schedule(id string, at int) string {
	hm := fmt.Sprintf("%02d:%02d", at/60, at%60)
	if strings.HasPrefix(id, backupJobPrefix+"weekly") {
		return "sun " + hm
	}
	return hm
}

func joinInts(ns []int) string {
	slices.Sort(ns)
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = strconv.Itoa(n)
	}
	return strings.Join(out, ",")
}

// digest names what a job asks for, so an unchanged job is left alone.
func digest(v url.Values) string {
	sum := sha256.Sum256([]byte(v.Encode()))
	return hex.EncodeToString(sum[:6])
}

// Backup is one backup of an igloo.
type Backup = proxmox.Backup

// Backups lists an igloo's backups, newest first; none when backups are off
// or it has no container.
func (s *Service) Backups(ctx context.Context, ig Igloo) ([]Backup, error) {
	storage := ""
	if s.Settings != nil {
		if err := s.Settings.Decode("backup.storage", &storage); err != nil {
			return nil, err
		}
	}
	if storage == "" || !ig.Vmid.Valid || ig.Node == "" {
		return []Backup{}, nil
	}
	out, err := s.pve.Backups(ctx, ig.Node, storage, int(ig.Vmid.Int32))
	if err != nil {
		return nil, err
	}
	// Delete removes an igloo's backups before its number is freed. This
	// filter covers backups left from before that, or on a storage that was
	// the backup storage earlier: those made before the number was this
	// igloo's are not its own.
	out = slices.DeleteFunc(out, func(b Backup) bool { return b.Time.Before(ig.VmidAt.Time) })
	slices.SortFunc(out, func(a, b Backup) int { return b.Time.Compare(a.Time) })
	return out, nil
}

// covered is how recent an igloo's newest backup must be (spec §15.3).
const covered = 48 * time.Hour

// Covered is one igloo's backups, for Admin → Backups.
type Covered struct {
	ID                pgtype.UUID
	Name, Owner, Node string
	Schedule          string // the owner's backup.schedule
	Count             int
	Size              int64
	Newest            time.Time // zero when there is none
	Volid             string    // of the newest
	Verification      string    // of the newest
	Missing           bool      // none in the last 48 hours
	Created           time.Time // when the igloo got its container, or came back from the archive
}

// Coverage is Admin → Backups: with no Storage, backups are off.
type Coverage struct {
	Storage string
	Igloos  []Covered
	Size    int64
	// Unreachable are nodes whose backups could not be listed.
	Unreachable []string
	// Verified is when the last verify job on the storage began, zero when it
	// does not say.
	Verified time.Time
}

// BackupCoverage says which igloos have no backup in the last 48 hours and
// what the backups take, reading the backup storage once through each node.
func (s *Service) BackupCoverage(ctx context.Context) (Coverage, error) {
	out := Coverage{Igloos: []Covered{}, Unreachable: []string{}}
	if s.Settings != nil {
		if err := s.Settings.Decode("backup.storage", &out.Storage); err != nil {
			return out, err
		}
	}
	if out.Storage == "" {
		return out, nil
	}
	rows, err := store.New(store.Route(s.pool)).BackupCoverage(ctx)
	if err != nil {
		return out, err
	}
	found, asked := map[string]Backup{}, map[string]bool{}
	for _, r := range rows {
		if asked[r.Node] {
			continue
		}
		asked[r.Node] = true
		list, err := s.pve.Backups(ctx, r.Node, out.Storage, 0)
		if err != nil {
			slog.WarnContext(ctx, "a node's backups could not be listed", "event", "backup.list_failed", "node", r.Node, "error", err.Error())
			out.Unreachable = append(out.Unreachable, r.Node)
			continue
		}
		for _, b := range list {
			found[b.Volid] = b
			if b.VerifiedAt.After(out.Verified) {
				out.Verified = b.VerifiedAt
			}
		}
	}
	byVMID := map[int][]Backup{}
	for _, b := range found {
		byVMID[b.VMID] = append(byVMID[b.VMID], b)
	}
	schedules := map[pgtype.UUID]string{}
	for _, r := range rows {
		schedule, seen := schedules[r.OwnerID]
		if !seen {
			schedule = "off"
			if s.Entitlements != nil {
				ents, err := s.Entitlements.For(ctx, r.OwnerID.String())
				if err != nil {
					return out, err
				}
				_ = json.Unmarshal(ents["backup.schedule"].Value, &schedule) // missing is off
			}
			schedules[r.OwnerID] = schedule
		}
		c := Covered{ID: r.ID, Name: r.Name, Owner: r.OwnerName, Node: r.Node, Schedule: schedule, Created: r.VmidAt.Time}
		for _, b := range byVMID[int(r.Vmid)] {
			if b.Time.Before(r.VmidAt.Time) { // an earlier igloo's, as in Backups
				continue
			}
			c.Count++
			c.Size += b.Size
			if b.Time.After(c.Newest) {
				c.Newest, c.Volid, c.Verification = b.Time, b.Volid, b.Verification
			}
		}
		c.Missing = c.Newest.IsZero() || s.Now().Sub(c.Newest) > covered
		out.Size += c.Size
		out.Igloos = append(out.Igloos, c)
	}
	return out, nil
}

// since is how long an igloo has been without a new backup, counted from when it
// was made until its first; zero when its owner's policy asks for none, or its
// node did not answer.
func (cov Coverage) since(c Covered) time.Time {
	switch {
	case c.Schedule == "off" || slices.Contains(cov.Unreachable, c.Node):
		return time.Time{}
	case c.Newest.IsZero():
		return c.Created
	}
	return c.Newest
}

// Oldest is since when the igloo longest without a new backup has gone without
// one; zero when no igloo should have backups.
func (cov Coverage) Oldest() time.Time {
	var oldest time.Time
	for _, c := range cov.Igloos {
		if since := cov.since(c); !since.IsZero() && (oldest.IsZero() || since.Before(oldest)) {
			oldest = since
		}
	}
	return oldest
}

// MeasureBackups records what each igloo's backups take, which metering
// counts for its owner (spec §15.3), and since when it has had no new one,
// which an anomaly rule watches (spec §17.2). It remembers since when the igloo
// longest without a new backup has gone without one, for
// iglu_backup_age_seconds_max (spec §19.2). The latter counts igloos whose
// policy asks for backups, from when they were made until their first; those
// on a node that did not answer are left out.
func (s *Service) MeasureBackups(ctx context.Context) error {
	cov, err := s.BackupCoverage(ctx)
	if err != nil {
		return err
	}
	sizes := store.RecordBackupBytesParams{Unreachable: append([]string{}, cov.Unreachable...), IglooIds: []pgtype.UUID{}, Bytes: []int64{}, Since: []pgtype.Timestamptz{}}
	for _, c := range cov.Igloos {
		sizes.IglooIds, sizes.Bytes, sizes.Since = append(sizes.IglooIds, c.ID), append(sizes.Bytes, c.Size), append(sizes.Since, pgtype.Timestamptz{})
		if since := cov.since(c); !since.IsZero() {
			sizes.Since[len(sizes.Since)-1] = pgtype.Timestamptz{Time: since, Valid: true}
		}
	}
	s.oldestBackup.Store(cov.Oldest())
	return store.New(s.pool).RecordBackupBytes(ctx, sizes)
}

// OldestBackup is what MeasureBackups last found; zero before it ran and
// when no igloo should have backups.
func (s *Service) OldestBackup() time.Time {
	at, _ := s.oldestBackup.Load().(time.Time)
	return at
}

// backup finds one of the igloo's own backups by its volume id: a restore
// may only use a backup of the igloo it is asked on.
func (s *Service) backup(ctx context.Context, ig Igloo, volid string) (Backup, error) {
	all, err := s.Backups(ctx, ig)
	if err != nil {
		return Backup{}, err
	}
	for _, b := range all {
		if b.Volid == volid {
			return b, nil
		}
	}
	return Backup{}, &Refusal{"no_backup", "This igloo has no such backup."}
}

// BackupLosses lists what restoring a backup in place deletes: every save
// point, since the container is replaced.
func (s *Service) BackupLosses(ctx context.Context, ig Igloo, volid string) ([]string, error) {
	if _, err := s.backup(ctx, ig, volid); err != nil {
		return nil, err
	}
	points, err := s.SavePoints(ctx, ig)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(points))
	for _, p := range points {
		out = append(out, p.Name)
	}
	return out, nil
}

// RestoreBackup replaces a running, stopped or saved igloo's container with
// one of its backups, then starts it; the restored disk has no agent
// credentials, so the igloo enrols again (spec §15.3: Restore in place). One
// in error may be restored too, as an earlier restore may have failed.
func (s *Service) RestoreBackup(ctx context.Context, id, volid string, by audit.Event) (Igloo, error) {
	var b Backup
	a := &action{
		name: "restore_backup", from: []string{"running", "stopped", "saved", "error"}, to: "restoring", done: "starting",
		detail: "Restoring a backup", details: map[string]any{"backup": volid}, limit: longTask + time.Hour, still: kept,
	}
	a.check = func(ctx context.Context, ig Igloo) error {
		if string(ig.QuarantineJson) != "{}" {
			return &Refusal{"kept", "This igloo is under review by IT."}
		}
		if err := s.startable(ctx, ig); err != nil {
			return err
		}
		var err error
		if b, err = s.backup(ctx, ig, volid); err != nil {
			return err
		}
		lost, err := s.BackupLosses(ctx, ig, volid)
		if err != nil {
			return err
		}
		for _, l := range lost {
			if kindOf(l) == "forensic" || kindOf(l) == "other" {
				return &Refusal{"kept", "Restoring this backup would delete " + l + ", which Iglu keeps."}
			}
		}
		a.details["discarded"] = lost // never silent (spec §12.8)
		a.details["taken"] = b.Time
		return nil
	}
	a.work = func(ctx context.Context, ig Igloo, was string) error {
		var err error
		switch was {
		case "running":
			err = s.stopWork(ctx, ig)
		case "error":
			err = s.stopIfRunning(ctx, ig)
		}
		if err != nil {
			return err
		}
		return s.restoreHere(ctx, ig, b)
	}
	return s.act(ctx, id, by, a)
}

// restorableVersion is the template version a disk was built from, if igloos
// may still be made from it: a blocked version may not (spec §12.7).
func (s *Service) restorableVersion(ctx context.Context, template, version string) (string, error) {
	all, err := store.New(s.pool).TemplateVersions(ctx)
	if err != nil {
		return "", err
	}
	for _, t := range all {
		if t.ID == template && t.Version == version {
			if t.Status == "blocked" {
				return "", &Refusal{"template_blocked", t.Name + " " + version + " is blocked, so no new igloo can be made from a disk that was built from it."}
			}
			return version, nil
		}
	}
	return "", &Refusal{"template_gone", "The template version that this disk was built from is gone."}
}

// RestoreAsNew is the new igloo that "Restore as new igloo" makes for src's
// owner from one of src's backups (spec §15.3): src's template version,
// settings and language versions, no repositories (the disk holds them).
// Create still checks it against the owner's limits and entitlements.
func (s *Service) RestoreAsNew(ctx context.Context, src Igloo, volid, name string) (NewIgloo, error) {
	if _, err := s.backup(ctx, src, volid); err != nil {
		return NewIgloo{}, err
	}
	n := NewIgloo{Owner: src.OwnerID.String(), Name: name, Description: "Restored from a backup of " + src.Name,
		Template: src.TemplateID, TemplateVersion: src.TemplateVersion, RestoreFrom: volid, Providers: src.ScmProviders, SetupFrom: src.ID.String(),
		HadAdmin: hadAdmin(src)}
	// Both columns are written by Iglu as JSON of these shapes.
	if err := json.Unmarshal(src.SettingsJson, &n.Settings); err != nil {
		return NewIgloo{}, err
	}
	if err := json.Unmarshal(src.RuntimesJson, &n.Runtimes); err != nil {
		return NewIgloo{}, err
	}
	return n, nil
}
