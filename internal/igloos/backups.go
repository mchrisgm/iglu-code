package igloos

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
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

// Igloo backups (spec §15.3): one vzdump job per schedule class and hour of
// the backup window, named iglu-<class>-<hour>, kept in step with who may
// have backups by SyncBackupJobs.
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

// prune is the job's prune-backups: the most any igloo in it may keep, and
// at least the newest backup.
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
// igloos whose owners' policy asks for backups, each with the most
// retention any of them may have. With no backup storage set it removes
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
			id := fmt.Sprintf("%s%s-%d", backupJobPrefix, p.schedule, slot)
			j := want[id]
			if j == nil {
				j = &backupJob{at: (start + 60*slot) % (24 * 60)}
				want[id] = j
			}
			j.vmids = append(j.vmids, int(r.Vmid))
			j.keep = retention{max(j.keep.Daily, p.keep.Daily), max(j.keep.Weekly, p.keep.Weekly), max(j.keep.Monthly, p.keep.Monthly)}
		}
	}
	have, err := s.pve.BackupJobs(ctx)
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
	slices.SortFunc(out, func(a, b Backup) int { return b.Time.Compare(a.Time) })
	return out, nil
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
// credentials, so the igloo enrols again (spec §15.3: Restore in place).
func (s *Service) RestoreBackup(ctx context.Context, id, volid string, by audit.Event) (Igloo, error) {
	var b Backup
	a := &action{
		name: "restore_backup", from: []string{"running", "stopped", "saved"}, to: "restoring", done: "starting",
		detail: "Restoring a backup", details: map[string]any{"backup": volid},
	}
	a.check = func(ctx context.Context, ig Igloo) error {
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
			if kindOf(l) == "forensic" || kindOf(l) == "other" || ig.LegalHold {
				return &Refusal{"kept", "Restoring this backup would delete " + l + ", which Iglu keeps."}
			}
		}
		a.details["discarded"] = lost // never silent (spec §12.8)
		a.details["taken"] = b.Time
		return nil
	}
	a.work = func(ctx context.Context, ig Igloo, was string) error {
		if was == "running" {
			if err := s.stopWork(ctx, ig); err != nil {
				return err
			}
		}
		storage := ""
		if s.Settings != nil {
			_ = s.Settings.Decode("cluster.pve_storage", &storage) // empty keeps the backup's own
		}
		err := s.task(ctx, func() (string, error) {
			return s.pve.Restore(ctx, proxmox.RestoreRequest{Node: ig.Node, VMID: int(ig.Vmid.Int32), Volid: b.Volid, Storage: storage, Force: true})
		})
		if err != nil {
			return fmt.Errorf("the backup could not be restored: %w", err)
		}
		q := store.New(s.pool)
		if err := q.SetIglooRestoredFrom(ctx, store.SetIglooRestoredFromParams{ID: ig.ID, Volid: pgtype.Text{String: b.Volid, Valid: true}}); err != nil {
			return err
		}
		if err := q.ForgetAgent(ctx, ig.ID); err != nil {
			return err
		}
		return s.task(ctx, func() (string, error) { return s.pve.Start(ctx, ig.Node, int(ig.Vmid.Int32)) })
	}
	return s.act(ctx, id, by, a)
}

// restorableVersion is the template version a backup was built from, if
// igloos may still be made from it: a blocked version may not (spec §12.7).
func (s *Service) restorableVersion(ctx context.Context, template, version string) (string, error) {
	all, err := store.New(s.pool).TemplateVersions(ctx)
	if err != nil {
		return "", err
	}
	for _, t := range all {
		if t.ID == template && t.Version == version {
			if t.Status == "blocked" {
				return "", &Refusal{"template_blocked", t.Name + " " + version + " is blocked, so its backups cannot become new igloos. Restore it in place instead."}
			}
			return version, nil
		}
	}
	return "", &Refusal{"template_gone", "The template version this backup was built from is gone."}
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
		Template: src.TemplateID, TemplateVersion: src.TemplateVersion, RestoreFrom: volid}
	// Both columns are written by Iglu as JSON of these shapes.
	if err := json.Unmarshal(src.SettingsJson, &n.Settings); err != nil {
		return NewIgloo{}, err
	}
	if err := json.Unmarshal(src.RuntimesJson, &n.Runtimes); err != nil {
		return NewIgloo{}, err
	}
	return n, nil
}
