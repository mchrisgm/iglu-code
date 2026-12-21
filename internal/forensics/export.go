// Package forensics writes the forensic bundle of a quarantined igloo (spec
// §15.2): a tar of its evidence with a manifest that lists every file's
// SHA-256 and is signed with Iglu's Ed25519 key, written on the Iglu host and
// never served to a browser.
package forensics

import (
	"archive/tar"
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
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/configio"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/platformlog"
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
	// EgressLog is the egress proxy's recent decisions; nil leaves them out.
	EgressLog *platformlog.Ring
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

// notBuilt is the evidence whose features do not exist yet; each joins the
// bundle with its feature.
var notBuilt = []Missing{
	{What: "command events", Why: "command logging is not built yet (§16)"},
	{What: "alerts", Why: "alerts are not built yet (§17)"},
	{What: "job logs", Why: "jobs are not built yet (§23)"},
}

// Export writes ig's bundle and records igloo.forensic_export.
func (e *Exporter) Export(ctx context.Context, ig igloos.Igloo, reason string, by audit.Event) (Result, error) {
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
	m := Manifest{
		IglooID: ig.ID.String(), Name: ig.Name, OwnerID: ig.OwnerID.String(), ExportedAt: e.Now().UTC(), ExportedBy: by.Actor.UserID,
		Reason: reason, IgluVersion: e.Version, NotIncluded: append(missing, notBuilt...), KeyID: key.ID, PublicKey: base64.StdEncoding.EncodeToString(key.Public),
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
// its audit events (egress denials among them) and its allowed egress.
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
	if err := e.Audit.Each(ctx, audit.Filter{TargetType: "igloo", TargetID: ig.ID.String()}, func(en audit.Entry) error {
		entries = append(entries, en)
		return nil
	}); err != nil {
		return nil, nil, err
	}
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
	}
	uses := make([]use, len(egress))
	for i, r := range egress {
		uses[i] = use{r.Host, r.Minute.Time, r.Connections, r.BytesUp, r.BytesDown}
	}
	if err := add("egress.json", uses); err != nil {
		return nil, nil, err
	}
	if e.EgressLog == nil {
		return files, append(missing, Missing{What: "connection log", Why: "the egress proxy is not running in this Iglu"}), nil
	}
	// shortcut: only the decisions still in the proxy's in-memory ring (one
	// server's newest, all igloos), which the manifest says; keep them in the
	// database if investigations need more.
	conns := []platformlog.Line{}
	lines, _, _ := e.EgressLog.Since(-1, 1<<20)
	since := "it has none yet"
	if len(lines) > 0 {
		since = "the oldest is from " + lines[0].TS.UTC().Format("2006-01-02 15:04 UTC")
	}
	missing = append(missing, Missing{What: "connection log", Why: "connections.json is partial: it holds only the newest proxy decisions this one server keeps in memory for all igloos (" +
		since + "), and none from other servers; egress.json has the allowed connections per minute"})
	for _, l := range lines {
		var who struct {
			Igloo string `json:"igloo_id"`
		}
		if json.Unmarshal(l.Raw, &who) == nil && who.Igloo == ig.ID.String() {
			conns = append(conns, l)
		}
	}
	return files, missing, add("connections.json", conns)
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
