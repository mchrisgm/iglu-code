package igloos

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
	"github.com/mchrisgm/iglu-code/internal/runtimes"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Full exports (spec §25.3): an admin has an igloo's whole disk backed up to
// igloos.export_storage. That file outlives the igloo, and an import makes a
// new igloo from it for whoever the admin chooses.

// exportingAs is the detail of an igloo that is being exported, by which the
// Archiving query knows it from one being archived.
const exportingAs = "Being exported"

// Export is one file on the export storage, or what Iglu knows of one.
type Export struct {
	// Record is what Iglu wrote down as it made the file; zero for a file
	// that came there another way.
	Record            store.IglooExport
	OwnerName, ByName string
	// Status is making, ready or failed; gone when its file is not there any
	// more or its node left the cluster, unreachable when no node could look; or
	// found for a file that Iglu has no record of.
	Status string
	// File is its volume id, and Node one that can read it. A failed export may
	// have one too, when Proxmox finished it after its server was gone.
	File, Node string
	Bytes      int64
	Taken      time.Time
	// Note is what Proxmox keeps with the file.
	Note string
}

// ImportOf is the full export a new igloo is made from.
type ImportOf struct {
	// Node has the file, unless its storage is shared.
	Node string `json:"node"`
	// DiskGB is the size of its disk; 0 when that is not known.
	DiskGB int `json:"disk_gb,omitempty"`
	// Export, Igloo and Owner say whose work it is; empty for a file that Iglu
	// has no record of.
	Export string `json:"export,omitempty"`
	Igloo  string `json:"igloo,omitempty"`
	Owner  string `json:"owner,omitempty"`
}

// madeOf is what an import starts from (igloo_exports.made_of).
type madeOf struct {
	Template        string                     `json:"template"`
	TemplateVersion string                     `json:"template_version"`
	DiskGB          int                        `json:"disk_gb"`
	Settings        map[string]json.RawMessage `json:"settings"`
	Runtimes        map[string]runtimes.Choice `json:"runtimes"`
	Repos           []RepoRef                  `json:"repos"`
	Providers       []string                   `json:"providers"`
}

// ExportStorage is where full exports go. Backup jobs prune what they find of
// a container, and an import may use any file there, so it is a storage of its
// own.
func (s *Service) ExportStorage() (string, error) {
	storage, backups, archive := "", "", ""
	if s.Settings != nil {
		if err := errors.Join(s.Settings.Decode("igloos.export_storage", &storage), s.Settings.Decode("backup.storage", &backups),
			s.Settings.Decode("saving.archive_storage", &archive)); err != nil {
			return "", err
		}
	}
	switch storage {
	case "":
		return "", &Refusal{"no_export_storage", "Iglu has no storage for full exports. Set igloos.export_storage under Admin → Settings first."}
	case backups, archive:
		return "", &Refusal{"export_storage_shared", "The export storage is also used for backups or the archive. Set igloos.export_storage to a storage of its own."}
	}
	return storage, nil
}

// Export backs an igloo's whole disk up to the export storage, for the admin
// that by names. A running igloo is stopped meanwhile and starts again.
func (s *Service) Export(ctx context.Context, id, reason string, by audit.Event) (Igloo, error) {
	storage, err := s.ExportStorage()
	if err != nil {
		return Igloo{}, err
	}
	var made madeOf
	var rec store.IglooExport
	a := &action{
		name: "export", to: "saving", detail: exportingAs, limit: longTask + time.Hour, quiet: true,
		from:    append([]string{"archived", "quarantined"}, copyable...), // the first two for check to say why not
		details: map[string]any{"reason": reason, "storage": storage},
	}
	a.check = func(ctx context.Context, ig Igloo) error {
		if err := Copyable(ig, "exported"); err != nil {
			return err
		}
		if _, err := s.pve.Backups(ctx, ig.Node, storage, int(ig.Vmid.Int32)); err != nil { // before it is stopped for nothing
			return &Refusal{"no_export_storage", fmt.Sprintf("The export storage %s can't be used from %s, where this igloo is: %v", storage, ig.Node, err)}
		}
		have, err := s.pve.Config(ctx, ig.Node, int(ig.Vmid.Int32))
		if err != nil {
			return err
		}
		made = madeOf{Template: ig.TemplateID, TemplateVersion: ig.TemplateVersion, DiskGB: diskOf(have, ig), Providers: ig.ScmProviders}
		// Iglu writes these columns as JSON of these shapes.
		return errors.Join(json.Unmarshal(ig.SettingsJson, &made.Settings), json.Unmarshal(ig.RuntimesJson, &made.Runtimes), json.Unmarshal(ig.RepoRefsJson, &made.Repos))
	}
	a.still = func(ctx context.Context, q *store.Queries, ig Igloo) error {
		raw, err := json.Marshal(made)
		if err != nil {
			return err
		}
		rec, err = q.InsertIglooExport(ctx, store.InsertIglooExportParams{IglooID: ig.ID, IglooName: ig.Name, OwnerID: ig.OwnerID,
			ExportedBy: toUUID(by.Actor.UserID), Reason: reason, MadeOf: raw, Storage: storage, Node: ig.Node, Now: s.stamp()})
		a.details["export"] = rec.ID.String()
		return err
	}
	a.work = func(ctx context.Context, ig Igloo, was string) error {
		began := false
		err := s.atRest(ctx, ig, was, func() error {
			began = true
			b, err := s.backUp(ctx, ig, storage, fmt.Sprintf("Iglu export %s of igloo %s, template %s %s", rec.ID.String(), ig.Name, ig.TemplateID, ig.TemplateVersion))
			return errors.Join(err, s.exportEnded(context.WithoutCancel(ctx), rec, b, err, by))
		})
		if !began { // it did not even stop
			err = errors.Join(err, s.exportEnded(context.WithoutCancel(ctx), rec, Backup{}, err, by))
		}
		return err
	}
	return s.act(ctx, id, by, a)
}

// exportEnded notes how an export went, and tells the admin who asked.
func (s *Service) exportEnded(ctx context.Context, rec store.IglooExport, b Backup, failed error, by audit.Event) error {
	rec.Status, rec.File, rec.Bytes = "ready", b.Volid, b.Size
	if failed != nil {
		rec.Status, rec.Problem = "failed", failed.Error()
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := store.New(tx).EndIglooExport(ctx, store.EndIglooExportParams{ID: rec.ID, Status: rec.Status, File: rec.File, Bytes: rec.Bytes, Problem: rec.Problem, Now: s.stamp()}); err != nil {
			return err
		}
		return s.audit.Record(ctx, tx, endedExport(by, rec))
	})
	s.tellExport(ctx, rec)
	return err
}

// endedExport is the audit record of how an export went.
func endedExport(by audit.Event, rec store.IglooExport) audit.Event {
	by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.export_ready", "igloo", rec.IglooID.String(), audit.Success
	by.Details = map[string]any{"owner": rec.OwnerID.String(), "export": rec.ID.String(), "file": rec.File, "bytes": rec.Bytes}
	if rec.Status == "failed" {
		by.Action, by.Outcome = "igloo.export_failed", audit.Failure
		by.Details["problem"] = rec.Problem
	}
	return by
}

func (s *Service) tellExport(ctx context.Context, rec store.IglooExport) {
	if s.Notices == nil || !rec.ExportedBy.Valid {
		return
	}
	n := notify.Notice{Kind: notify.IglooExported, Severity: "info", Title: "The export of " + rec.IglooName + " is ready", Link: "/admin/exports",
		Body: "It is on the storage " + rec.Storage + ". You can import it as a new igloo."}
	if rec.Status == "failed" {
		n.Severity, n.Title, n.Body = "warning", rec.IglooName+" was not exported", "What went wrong: "+rec.Problem
	}
	if _, err := s.Notices.Send(ctx, []string{rec.ExportedBy.String()}, n); err != nil {
		slog.ErrorContext(ctx, "a notice about an export was not sent", "event", "igloo.export_notice_failed", "export_id", rec.ID.String(), "error", err.Error())
	}
}

// EndLostExports notes the exports that no server is making any more.
func (s *Service) EndLostExports(ctx context.Context) error {
	var lost []store.IglooExport
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if lost, err = store.New(tx).EndLostIglooExports(ctx, s.stamp()); err != nil {
			return err
		}
		events := make([]audit.Event, len(lost))
		for i, rec := range lost {
			events[i] = endedExport(audit.Event{}, rec)
		}
		return s.audit.Record(ctx, tx, events...)
	})
	if err != nil {
		return err
	}
	for _, rec := range lost {
		s.tellExport(ctx, rec)
	}
	return nil
}

// Exports lists what is on the export storage and what Iglu knows of, newest
// first, and the nodes that could not be asked.
func (s *Service) Exports(ctx context.Context) (all []Export, unreachable []string, err error) {
	q := store.New(s.pool)
	records, err := q.IglooExports(ctx)
	if err != nil {
		return nil, nil, err
	}
	nodes, err := q.CapacityNodes(ctx)
	if err != nil {
		return nil, nil, err
	}
	// An export stays where it was made when the setting changes.
	storages := map[string]bool{}
	current, err := s.ExportStorage()
	if err == nil {
		storages[current] = true
	} else if _, off := errors.AsType[*Refusal](err); !off {
		return nil, nil, err
	}
	for _, r := range records {
		storages[r.IglooExport.Storage] = true
	}

	type place struct{ storage, node string } // node is empty for a shared storage
	files := map[place][]Export{}
	for _, storage := range slices.Sorted(maps.Keys(storages)) {
		var away []string // nodes that a shared storage could not be read from
		for _, n := range nodes {
			at := place{storage, n.Node}
			if slices.Contains(n.SharedStorageIds, storage) {
				at.node = ""
			}
			if _, done := files[at]; done || !slices.Contains(n.StorageIds, storage) {
				continue
			}
			var there []Backup
			err := errors.New("it is off")
			if n.Online {
				there, err = s.pve.Backups(ctx, n.Node, storage, 0)
			}
			switch {
			case err != nil && at.node == "":
				away = append(away, n.Node)
			case err != nil:
				unreachable = append(unreachable, n.Node)
			}
			if err != nil {
				slog.WarnContext(ctx, "a node's exports could not be listed", "event", "igloo.exports_unreachable", "node", n.Node, "storage", storage, "error", err.Error())
				continue
			}
			files[at] = []Export{}
			for _, b := range there {
				files[at] = append(files[at], Export{Status: "found", File: b.Volid, Node: n.Node, Bytes: b.Size, Taken: b.Time, Note: b.Notes})
			}
		}
		if _, read := files[place{storage, ""}]; !read {
			unreachable = append(unreachable, away...)
		}
	}

	for _, r := range records {
		e := Export{Record: r.IglooExport, OwnerName: r.OwnerName, ByName: r.ByName, Status: r.IglooExport.Status,
			File: r.IglooExport.File, Node: r.IglooExport.Node, Bytes: r.IglooExport.Bytes, Taken: r.IglooExport.CreatedAt.Time}
		at := place{e.Record.Storage, e.Record.Node}
		there, read := files[at]
		if !read {
			at.node = ""
			there, read = files[at]
		}
		i := slices.IndexFunc(there, func(f Export) bool {
			return f.File == e.File || e.Status != "ready" && strings.Contains(f.Note, e.Record.ID.String())
		})
		if i >= 0 {
			e.File, e.Node, e.Bytes, e.Note = there[i].File, there[i].Node, there[i].Bytes, there[i].Note
			files[at] = slices.Delete(there, i, i+1)
		}
		switch {
		case i >= 0 || e.Status == "making" || e.Status == "failed" && read:
		case !read && slices.ContainsFunc(nodes, func(n store.CapacityNode) bool {
			return n.Node == e.Record.Node || slices.Contains(n.SharedStorageIds, e.Record.Storage)
		}):
			e.Status = "unreachable"
		default:
			e.Status = "gone"
		}
		all = append(all, e)
	}
	for at, others := range files {
		if at.storage == current { // an earlier one may hold anything by now, backups too
			all = append(all, others...)
		}
	}
	slices.SortFunc(all, func(a, b Export) int { return cmp.Or(b.Taken.Compare(a.Taken), strings.Compare(a.File, b.File)) })
	slices.Sort(unreachable)
	return all, slices.Compact(unreachable), nil
}

// DeleteExport removes an export's file and what Iglu knows of it.
func (s *Service) DeleteExport(ctx context.Context, e Export, by audit.Event) error {
	switch e.Status {
	case "found":
		return &Refusal{"not_ours", "Iglu did not make this file, so it does not delete it. Remove it on its storage."}
	case "making":
		return &Refusal{"making", "This export is still being made."}
	case "unreachable":
		return &Refusal{"unreachable", "No node could look at this export's file, so it was not deleted. Try again once its node is back."}
	case "ready", "failed":
		if e.File == "" {
			break
		}
		if n, err := store.New(s.pool).IgloosAwaitingBackups(ctx, []string{e.File}); err != nil {
			return err
		} else if n > 0 {
			return &Refusal{"in_use", "An igloo is being made from this export. Delete it once that igloo is built."}
		}
		if err := s.task(ctx, func() (string, error) { return s.pve.DeleteBackup(ctx, e.Node, e.Record.Storage, e.File) }); err != nil {
			return fmt.Errorf("the export's file could not be removed: %w", err)
		}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		n, err := store.New(tx).DeleteIglooExport(ctx, e.Record.ID)
		if err != nil || n == 0 { // someone else did
			return err
		}
		by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.export_delete", "export", e.Record.ID.String(), audit.Success
		by.Details = map[string]any{"owner": e.Record.OwnerID.String(), "igloo": e.Record.IglooName, "file": e.File}
		return s.audit.Record(ctx, tx, by)
	})
}

// ImportOf is the new igloo that importing e makes: the exported igloo's
// template version, settings and language versions, and the repositories its
// disk brings along. The caller says whose it is and what it is called, checks
// its settings against what they may have, and names the template of a file
// that Iglu has no record of.
func (s *Service) ImportOf(e Export) (NewIgloo, error) {
	n := NewIgloo{RestoreFrom: e.File, Import: &ImportOf{Node: e.Node}, Settings: map[string]json.RawMessage{}, Description: "Imported from a file on the export storage",
		HadAdmin: true} // nobody can say who changed the file since
	switch e.Status {
	case "found":
		return n, nil
	case "ready":
	default:
		return n, &Refusal{"no_export", "The file of this export is not there to import."}
	}
	var made madeOf
	if err := json.Unmarshal(e.Record.MadeOf, &made); err != nil {
		return n, fmt.Errorf("what the export was made of cannot be read: %w", err)
	}
	n.Description = "Imported from an export of " + e.Record.IglooName
	n.Template, n.TemplateVersion, n.Settings, n.Runtimes, n.Repos, n.Providers = made.Template, made.TemplateVersion, made.Settings, made.Runtimes, made.Repos, made.Providers
	n.Import.DiskGB, n.Import.Export, n.Import.Igloo, n.Import.Owner = made.DiskGB, e.Record.ID.String(), e.Record.IglooName, e.Record.OwnerID.String()
	if e.Record.IglooID.Valid {
		n.SetupFrom = e.Record.IglooID.String()
	}
	return n, nil
}

// foreignKeys are the parts of a container's configuration that reach past
// its own disk and its address in the igloo network, give it more of the node
// than Iglu counts, or keep Iglu from deleting it.
var foreignKeys = regexp.MustCompile(`^(mp\d+|dev\d+|net[1-9]\d*|unused\d+|hookscript|lxc|cpuunits|protection)$`)

// importable refuses a restored container or VM that Iglu would not have made:
// the file may have come to the export storage from anywhere, and Proxmox
// restores most of the configuration in it as it is.
func importable(have map[string]string, vmid, diskGB int) error {
	if proxmox.IsVM(have) {
		if err := importableVM(have, vmid); err != nil {
			return err
		}
		return fits(have, diskGB)
	}
	for _, k := range slices.Sorted(maps.Keys(have)) {
		if foreignKeys.MatchString(k) {
			return fmt.Errorf("the imported container has %s set, which an igloo never has", k)
		}
	}
	for flag := range strings.SplitSeq(have["features"], ",") {
		if name, _, _ := strings.Cut(flag, "="); flag != "" && name != "nesting" && name != "keyctl" {
			return fmt.Errorf("the imported container has the feature %s, which an igloo never has", flag)
		}
	}
	return fits(have, diskGB)
}

// fits checks the size of an imported disk.
func fits(have map[string]string, diskGB int) error {
	if mb, ok := diskMB(have[proxmox.SystemDisk(proxmox.IsVM(have))]); ok && mb > int64(diskGB)*1024 {
		return fmt.Errorf("the imported disk is %d GB, and this igloo may have %d GB. Import it again with a larger disk", (mb+1023)/1024, diskGB)
	}
	return nil
}

// vmKeys are the parts of a VM's configuration that stay within it. Others,
// such as args, hookscript, hostpci0 or cicustom, reach the node, and some, such
// as cpuunits or protection, are not an igloo's to set.
var vmKeys = regexp.MustCompile(`^(acpi|agent|allow-ksm|arch|balloon|bios|boot|bootdisk|ciupgrade|cores|cpu|description|digest|hotplug|ipconfig0|keyboard|kvm|localtime|machine|memory|meta|name|nameserver|net0|numa|onboot|ostype|rng0|scsihw|searchdomain|serial0|smbios1|sockets|startdate|startup|tablet|tags|vga|vmgenid)$`)

var vmDrive = regexp.MustCompile(`^(ide|sata|scsi|virtio|efidisk|tpmstate)\d+$`)

// importableVM is importable for the configuration of a virtual machine. Its
// drives are its own system disk, those that its firmware needs, and the one
// that cloud-init reads: Proxmox would also attach another machine's disk, or
// one of the node's.
func importableVM(have map[string]string, vmid int) error {
	foreign := func(key string) error {
		return fmt.Errorf("the imported virtual machine has %s set to something an igloo never has", key)
	}
	own := regexp.MustCompile(fmt.Sprintf(`^[A-Za-z][A-Za-z0-9._-]*:(%d/)?vm-%d-(disk-\d+|cloudinit)(\.[a-z0-9]+)?$`, vmid, vmid))
	for _, k := range slices.Sorted(maps.Keys(have)) {
		drive := vmDrive.MatchString(k)
		volume, _, _ := strings.Cut(have[k], ",")
		switch {
		case drive && volume == "none", drive && own.MatchString(volume) && strings.Contains(volume, "-cloudinit"):
		case drive && own.MatchString(volume) && (k == "scsi0" || k == "efidisk0" || k == "tpmstate0"):
		case k == "serial0" && have[k] != "socket", k == "sockets" && have[k] != "1": // Iglu counts cores, which are per socket
			return foreign(k)
		case !drive && vmKeys.MatchString(k):
		default:
			return foreign(k)
		}
	}
	if have["scsi0"] == "" {
		return errors.New("the imported virtual machine has no disk scsi0, which igloos start from")
	}
	return nil
}
