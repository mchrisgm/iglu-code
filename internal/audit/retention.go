package audit

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// purgeKey names the advisory lock that lets one instance purge at a time.
const purgeKey int64 = 0x69676c7570757267 // "iglupurg"

// purgeBatch bounds one night's purge; the rest waits for the next night.
const purgeBatch = 100_000

// checkpoint is what an audit.checkpoint event records about the events it
// replaces: enough to check the first remaining event's link and to find and
// check the archive.
type checkpoint struct {
	LastID        int64  `json:"last_id"`
	LastHash      string `json:"last_hash"`
	Count         int    `json:"count"`
	Archive       string `json:"archive"`
	ArchiveSHA256 string `json:"archive_sha256"`
	Signature     string `json:"signature"`
}

func (c checkpoint) signed() string {
	return fmt.Sprintf("%d|%s|%d|%s|%s", c.LastID, c.LastHash, c.Count, c.Archive, c.ArchiveSHA256)
}

// archiveRow is one event in an archive file: the stored row in full, so its
// hash can be recomputed.
type archiveRow struct {
	ID              int64           `json:"id"`
	TS              time.Time       `json:"ts"`
	ActorUserID     string          `json:"actor_user_id,omitempty"`
	ActorDisplayEnc []byte          `json:"actor_display_enc,omitempty"`
	ActorUPNHMAC    []byte          `json:"actor_upn_hmac,omitempty"`
	ActorRoles      []string        `json:"actor_roles"`
	AuthProvider    string          `json:"auth_provider"`
	SessionID       string          `json:"session_id"`
	Action          string          `json:"action"`
	TargetType      string          `json:"target_type"`
	TargetID        string          `json:"target_id"`
	Outcome         string          `json:"outcome"`
	IPEnc           []byte          `json:"ip_enc,omitempty"`
	UserAgentEnc    []byte          `json:"user_agent_enc,omitempty"`
	RequestID       string          `json:"request_id"`
	Details         json.RawMessage `json:"details"`
	PrevHash        []byte          `json:"prev_hash"`
	Hash            []byte          `json:"hash"`
}

func toArchive(r store.AuditEvent) archiveRow {
	a := archiveRow{
		ID: r.ID, TS: r.Ts.Time.UTC(), ActorDisplayEnc: r.ActorDisplayEnc, ActorUPNHMAC: r.ActorUpnHmac,
		ActorRoles: r.ActorRoles, AuthProvider: r.AuthProvider, SessionID: r.SessionID, Action: r.Action,
		TargetType: r.TargetType, TargetID: r.TargetID, Outcome: r.Outcome, IPEnc: r.IpEnc, UserAgentEnc: r.UserAgentEnc,
		RequestID: r.RequestID, Details: r.DetailsJson, PrevHash: r.PrevHash, Hash: r.Hash,
	}
	if r.ActorUserID.Valid {
		a.ActorUserID = r.ActorUserID.String()
	}
	return a
}

func (a archiveRow) stored() (store.AuditEvent, error) {
	r := store.AuditEvent{
		ID: a.ID, Ts: pgtype.Timestamptz{Time: a.TS, Valid: true}, ActorDisplayEnc: a.ActorDisplayEnc, ActorUpnHmac: a.ActorUPNHMAC,
		ActorRoles: a.ActorRoles, AuthProvider: a.AuthProvider, SessionID: a.SessionID, Action: a.Action,
		TargetType: a.TargetType, TargetID: a.TargetID, Outcome: a.Outcome, IpEnc: a.IPEnc, UserAgentEnc: a.UserAgentEnc,
		RequestID: a.RequestID, DetailsJson: a.Details, PrevHash: a.PrevHash, Hash: a.Hash,
	}
	if a.ActorUserID != "" {
		if err := r.ActorUserID.Scan(a.ActorUserID); err != nil {
			return r, err
		}
	}
	return r, nil
}

// Purge removes events older than days (spec §21). It first writes them to a
// new archive file in dir, then, in one transaction, records a signed
// audit.checkpoint naming the last purged event's hash and deletes them. It
// returns how many it purged; another instance purging at the same time
// makes it do nothing.
func (l *Log) Purge(ctx context.Context, days int, dir string) (int, error) {
	purged := 0
	err := pgx.BeginFunc(ctx, l.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if mine, err := q.TryAuditPurgeLock(ctx, purgeKey); err != nil || !mine {
			return err
		}
		cutoff := l.Now().UTC().AddDate(0, 0, -days)
		rows, err := q.ExpiredAuditEvents(ctx, store.ExpiredAuditEventsParams{Before: pgtype.Timestamptz{Time: cutoff, Valid: true}, MaxRows: purgeBatch})
		if err != nil || len(rows) == 0 {
			return err
		}
		first, last := rows[0], rows[len(rows)-1]
		name := fmt.Sprintf("audit-archive-%d-%d.jsonl", first.ID, last.ID)
		sum, err := writeArchive(filepath.Join(dir, name), rows)
		if err != nil {
			return err
		}
		c := checkpoint{LastID: last.ID, LastHash: hex.EncodeToString(last.Hash), Count: len(rows), Archive: name, ArchiveSHA256: sum}
		sig, err := l.mac(ctx, q, "audit.checkpoint", c.signed())
		if err != nil {
			return err
		}
		c.Signature = hex.EncodeToString(sig)
		details := map[string]any{}
		raw, _ := json.Marshal(c) // a struct of strings and numbers always encodes
		_ = json.Unmarshal(raw, &details)
		if err := l.Record(ctx, tx, Event{Action: "audit.checkpoint", Outcome: Success, Details: details}); err != nil {
			return err
		}
		n, err := q.PurgeAuditEvents(ctx, last.ID)
		if err != nil {
			return fmt.Errorf("audit: purge: %w", err)
		}
		purged = int(n)
		return nil
	})
	return purged, err
}

// writeArchive writes rows to a new file, synced, and returns its SHA-256.
func writeArchive(path string, rows []store.AuditEvent) (string, error) {
	// A file of the same name is from a purge that wrote it but never committed:
	// same first and last event, so the same rows. Writing it again is safe.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600) // #nosec G304 -- the operator's AUDIT_ARCHIVE_DIR
	if err != nil {
		return "", fmt.Errorf("audit: archive: %w", err)
	}
	h := sha256.New()
	w := bufio.NewWriter(io.MultiWriter(f, h))
	enc := json.NewEncoder(w)
	for _, r := range rows {
		if err := enc.Encode(toArchive(r)); err != nil {
			_ = f.Close()
			return "", fmt.Errorf("audit: archive event %d: %w", r.ID, err)
		}
	}
	if err := w.Flush(); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("audit: archive: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("audit: archive: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("audit: archive: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checkpointed says whether the first remaining event r follows a valid
// checkpoint: signed with Iglu's key and naming the hash r links to.
func (l *Log) checkpointed(ctx context.Context, q *store.Queries, r store.AuditEvent) (bool, error) {
	cp, err := q.AuditCheckpointBefore(ctx, r.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("audit: read the checkpoint: %w", err)
	}
	var c checkpoint
	if json.Unmarshal(cp.DetailsJson, &c) != nil || c.LastHash != hex.EncodeToString(r.PrevHash) {
		return false, nil
	}
	want, err := l.mac(ctx, q, "audit.checkpoint", c.signed())
	if err != nil {
		return false, err
	}
	got, err := hex.DecodeString(c.Signature)
	return err == nil && hmac.Equal(got, want), nil
}

// VerifyArchive checks an archive file's own chain: every line's hash, and
// each line's link to the one before. The first line's link is taken as
// given; compare it with the checkpoint or the archive before.
func VerifyArchive(r io.Reader) (ArchiveVerification, error) {
	var v ArchiveVerification
	var prev []byte
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	for sc.Scan() {
		var a archiveRow
		if err := json.Unmarshal(sc.Bytes(), &a); err != nil {
			return v, fmt.Errorf("audit: archive line %d: %w", v.Checked+1, err)
		}
		row, err := a.stored()
		if err != nil {
			return v, fmt.Errorf("audit: archive event %d: %w", a.ID, err)
		}
		want, err := rowHash(row)
		if err != nil || (prev != nil && !bytes.Equal(a.PrevHash, prev)) || !bytes.Equal(a.Hash, want) {
			v.BrokenAt = a.ID
			return v, nil
		}
		if v.Checked == 0 {
			v.FirstPrev = a.PrevHash
		}
		v.Checked++
		prev, v.LastHash = a.Hash, a.Hash
	}
	return v, sc.Err()
}

// ArchiveVerification is the result of checking an archive file, with the
// links at both ends for comparing with its checkpoint and its neighbours.
type ArchiveVerification struct {
	Verification
	FirstPrev, LastHash []byte
}
