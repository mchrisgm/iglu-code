// Package forensics writes the forensic bundle of a quarantined igloo (spec
// §15.2): a tar of its evidence with a manifest that lists every file's
// SHA-256 and is signed with Iglu's Ed25519 key, written on the Iglu host and
// never served to a browser.
package forensics

import (
	"archive/tar"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/commandaudit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// ErrNoPath means IGLU_FORENSIC_EXPORT_PATH is not set.
var ErrNoPath = errors.New("forensic exports are off: set IGLU_FORENSIC_EXPORT_PATH on the Iglu host")

// Exporter writes forensic bundles.
type Exporter struct {
	Pool   *pgxpool.Pool
	Audit  *audit.Log
	Keys   *configio.Keys
	Igloos *igloos.Service
	// Dir is where bundles go (IGLU_FORENSIC_EXPORT_PATH); empty refuses.
	Dir     string
	Version string
	Now     func() time.Time
}

// FileHash is one file of a bundle.
type FileHash struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// Missing is evidence §15.2 lists that the bundle cannot hold, and why.
type Missing struct {
	What string `json:"what"`
	Why  string `json:"why"`
}

// Manifest describes a bundle; manifest.sig beside it is its Ed25519
// signature, in base64.
type Manifest struct {
	IglooID     string     `json:"igloo_id"`
	Name        string     `json:"name"`
	OwnerID     string     `json:"owner_id"`
	ExportedAt  time.Time  `json:"exported_at"`
	ExportedBy  string     `json:"exported_by"`
	Reason      string     `json:"reason"`
	IgluVersion string     `json:"iglu_version"`
	Files       []FileHash `json:"files"`
	NotIncluded []Missing  `json:"not_included"`
	KeyID       string     `json:"key_id"`
	PublicKey   string     `json:"public_key"`
}

// Result is a bundle written.
type Result struct {
	Path   string
	SHA256 string
	Bytes  int64
	Files  []FileHash
	// NotIncluded is what §15.2 lists that the bundle lacks, and why.
	NotIncluded []Missing
}

// Export writes ig's bundle and records igloo.forensic_export. commands are
// what was typed in the igloo; empty when by is not a command auditor.
func (e *Exporter) Export(ctx context.Context, ig igloos.Igloo, reason string, by audit.Event, commands commandaudit.Held) (Result, error) {
	if e.Dir == "" {
		return Result{}, ErrNoPath
	}
	key, err := e.Keys.Current(ctx)
	if err != nil {
		return Result{}, err
	}
	files, missing, err := e.evidence(ctx, ig)
	if err != nil {
		return Result{}, err
	}
	if commands.Commands != nil {
		files = append(files, file{"command-events.json", commands.Commands})
		if commands.LeftOut != "" {
			missing = append(missing, Missing{What: "older command events", Why: commands.LeftOut})
		}
	} else {
		missing = append(missing, Missing{What: "command events", Why: "only a command auditor may read them, and whoever exported this is not one"})
	}
	m := Manifest{
		IglooID: ig.ID.String(), Name: ig.Name, OwnerID: ig.OwnerID.String(), ExportedAt: e.Now().UTC(), ExportedBy: by.Actor.UserID,
		Reason: reason, IgluVersion: e.Version, NotIncluded: missing, KeyID: key.ID, PublicKey: base64.StdEncoding.EncodeToString(key.Public),
	}
	for _, f := range files {
		sum := sha256.Sum256(f.data)
		m.Files = append(m.Files, FileHash{Path: f.name, SHA256: hex.EncodeToString(sum[:]), Bytes: len(f.data)})
	}
	manifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return Result{}, err
	}
	all := append([]file{{"manifest.json", manifest}, {"manifest.sig", []byte(base64.StdEncoding.EncodeToString(key.Sign(manifest)) + "\n")}}, files...)
	name := fmt.Sprintf("forensic-%s-%s.tar", ig.ID.String(), m.ExportedAt.Format("20060102T150405Z"))
	res, err := write(e.Dir, name, all, m.ExportedAt)
	if err != nil {
		return Result{}, err
	}
	res.Files, res.NotIncluded = m.Files, m.NotIncluded
	by.Action, by.TargetType, by.TargetID, by.Outcome = "igloo.forensic_export", "igloo", ig.ID.String(), audit.Success
	by.Details = map[string]any{"owner": ig.OwnerID.String(), "reason": reason, "file": res.Path, "sha256": res.SHA256, "files": len(m.Files)}
	return res, e.Audit.Write(ctx, by)
}

type file struct {
	name string
	data []byte
}

// evidence gathers the files: the igloo and its settings, its save points
// (the forensic snapshot references), its events (the settings history),
// its audit events (egress denials among them), its allowed egress, its
// connection log, its alerts, and its jobs with their logs.
func (e *Exporter) evidence(ctx context.Context, ig igloos.Igloo) ([]file, []Missing, error) {
	var files []file
	var missing []Missing
	add := func(name string, v any) error {
		raw, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return err
		}
		files = append(files, file{name, raw})
		return nil
	}
	q := store.New(e.Pool)
	if err := add("igloo.json", map[string]any{
		"id": ig.ID.String(), "name": ig.Name, "owner_id": ig.OwnerID.String(), "status": ig.Status, "template_id": ig.TemplateID,
		"template_version": ig.TemplateVersion, "node": ig.Node, "vmid": ig.Vmid.Int32, "ip": ig.Ip, "legal_hold": ig.LegalHold,
		"created_at": ig.CreatedAt.Time, "agent_version": ig.AgentVersion, "agent_cert_fingerprint": ig.AgentCertFingerprint,
		"settings": json.RawMessage(orNull(ig.SettingsJson)), "quarantine": json.RawMessage(orNull(ig.QuarantineJson)),
	}); err != nil {
		return nil, nil, err
	}
	if points, err := e.Igloos.SavePoints(ctx, ig); err != nil {
		missing = append(missing, Missing{What: "save points", Why: "Proxmox did not list them: " + err.Error()})
	} else if err := add("save-points.json", points); err != nil {
		return nil, nil, err
	}
	events, err := q.IglooEventsAll(ctx, ig.ID)
	if err != nil {
		return nil, nil, err
	}
	type event struct {
		ID   int64           `json:"id"`
		At   time.Time       `json:"at"`
		Kind string          `json:"kind"`
		Data json.RawMessage `json:"data"`
	}
	ev := make([]event, len(events))
	for i, r := range events {
		ev[i] = event{r.ID, r.Ts.Time, r.Kind, json.RawMessage(orNull(r.DataJson))}
	}
	if err := add("events.json", ev); err != nil {
		return nil, nil, err
	}
	entries := []audit.Entry{}
	// A job's and an alert's events name the igloo in their details, deleted ones' too.
	for _, about := range []audit.Filter{{TargetType: "igloo", TargetID: ig.ID.String()}, {TargetType: "job", Text: ig.ID.String()}, {TargetType: "alert", Text: ig.ID.String()}} {
		if err := e.Audit.Each(ctx, about, func(en audit.Entry) error {
			entries = append(entries, en)
			return nil
		}); err != nil {
			return nil, nil, err
		}
	}
	slices.SortFunc(entries, func(a, b audit.Entry) int { return cmp.Compare(a.ID, b.ID) })
	if err := add("audit.json", entries); err != nil {
		return nil, nil, err
	}
	egress, err := q.EgressUsageOf(ctx, ig.ID)
	if err != nil {
		return nil, nil, err
	}
	type use struct {
		Host        string    `json:"host"`
		Minute      time.Time `json:"minute"`
		Connections int64     `json:"connections"`
		BytesUp     int64     `json:"bytes_up"`
		BytesDown   int64     `json:"bytes_down"`
		// Hourly marks counts the retention purge summed per hour.
		Hourly bool `json:"hourly,omitempty"`
	}
	uses := make([]use, len(egress))
	for i, r := range egress {
		uses[i] = use{r.Host, r.Minute.Time, r.Connections, r.BytesUp, r.BytesDown, r.Hourly}
	}
	if err := add("egress.json", uses); err != nil {
		return nil, nil, err
	}
	decisions, err := q.EgressDecisionsOf(ctx, ig.ID)
	if err != nil {
		return nil, nil, err
	}
	type decision struct {
		Host   string    `json:"host"`
		Port   int32     `json:"port"`
		Reason string    `json:"refused_because,omitempty"`
		Minute time.Time `json:"minute"`
		Count  int64     `json:"count"`
	}
	conns := make([]decision, len(decisions))
	for i, r := range decisions {
		conns[i] = decision{r.Host, r.Port, r.Reason, r.Minute.Time, r.Count}
	}
	if len(conns) == 0 {
		missing = append(missing, Missing{What: "connection log", Why: "the egress proxy recorded no decision for this igloo, or retention removed them"})
	}
	if err := add("connections.json", conns); err != nil {
		return nil, nil, err
	}
	alerts, err := q.AlertEvidence(ctx, ig.ID)
	if err != nil {
		return nil, nil, err
	}
	if err := add("alerts.json", json.RawMessage(alerts)); err != nil {
		return nil, nil, err
	}
	jobs, err := q.JobEvidence(ctx, ig.ID)
	if err != nil {
		return nil, nil, err
	}
	if err := add("jobs.json", json.RawMessage(jobs)); err != nil {
		return nil, nil, err
	}
	logs, lost, err := e.jobLogs(ctx, ig, jobs)
	return append(files, logs...), append(missing, lost...), err
}

// maxJobLogs bounds the job logs one bundle holds.
const maxJobLogs = 200 << 20

// jobLogs reads the logs of the runs in jobs, the newest first. They are kept
// only in the igloo (spec §23.3), so an igloo that has stopped has them in
// its save points instead.
func (e *Exporter) jobLogs(ctx context.Context, ig igloos.Igloo, jobs []byte) ([]file, []Missing, error) {
	var had struct {
		Runs []struct {
			ID     string     `json:"id"`
			SentAt *time.Time `json:"sent_at"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(jobs, &had); err != nil {
		return nil, nil, err
	}
	var files []file
	var missing []Missing
	agent, err := e.Igloos.AgentOf(ig)
	for size := 0; len(had.Runs) > 0; had.Runs = had.Runs[1:] {
		run := had.Runs[0]
		if run.SentAt == nil {
			continue // it never started, so it wrote nothing
		}
		if size > maxJobLogs {
			return files, append(missing, Missing{What: "older job logs", Why: "the bundle holds the newest 200 MB; the rest are in the save points, in /home/dev/.iglu/jobs"}), nil
		}
		var log []byte
		if err == nil {
			log, err = agent.JobLog(ctx, run.ID)
		}
		var gone *agentapi.Refused
		if errors.As(err, &gone) {
			missing, err = append(missing, Missing{What: "log of job run " + run.ID, Why: gone.Message}), nil
			continue
		}
		if err != nil {
			return files, append(missing, Missing{What: "job logs", Why: "the igloo's agent did not answer (" + err.Error() + "); the save points have them, in /home/dev/.iglu/jobs"}), nil
		}
		size += len(log)
		files = append(files, file{"job-logs/" + run.ID + ".log", log})
	}
	return files, missing, nil
}

func orNull(raw []byte) []byte {
	if len(raw) == 0 {
		return []byte("null")
	}
	return raw
}

// write puts the tar in dir (made root-only if it is new) under a temporary
// name and renames it, so a reader never sees half a bundle.
func write(dir, name string, files []file, at time.Time) (Result, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Result{}, err
	}
	path := filepath.Join(dir, name)
	tmp, err := os.OpenFile(path+".tmp", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // dir is the operator's IGLU_FORENSIC_EXPORT_PATH, name is built here
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // a no-op after the rename
	sum := sha256.New()
	tw := tar.NewWriter(io.MultiWriter(tmp, sum))
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o600, Size: int64(len(f.data)), ModTime: at, Format: tar.FormatPAX}); err != nil {
			return Result{}, err
		}
		if _, err := tw.Write(f.data); err != nil {
			return Result{}, err
		}
	}
	if err := tw.Close(); err != nil {
		return Result{}, err
	}
	if err := tmp.Sync(); err != nil {
		return Result{}, err
	}
	info, err := tmp.Stat()
	if err != nil {
		return Result{}, err
	}
	if err := tmp.Close(); err != nil {
		return Result{}, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return Result{}, err
	}
	return Result{Path: path, SHA256: hex.EncodeToString(sum.Sum(nil)), Bytes: info.Size()}, nil
}
