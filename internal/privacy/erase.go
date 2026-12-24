package privacy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Blocker is something that stops an erasure until someone deals with it.
type Blocker struct {
	Code    string `json:"code"`
	Name    string `json:"name,omitempty"`
	Message string `json:"message"`
}

var blockerText = map[string]string{
	"legal_hold":       "An igloo of theirs is on legal hold. A second admin must remove the hold first.",
	"held_record":      "What they did in this igloo was recorded, and a legal hold on an igloo of its owner keeps the record. A second admin must remove the hold first.",
	"investigation":    "An igloo of theirs is quarantined for an investigation. Close it and destroy the igloo first.",
	"open_alert":       "An alert about them is still open. Resolve it, or mark it as false, on the Alerts page first.",
	"igloo_export":     "Admin → Exports lists a full export of an igloo of theirs. An admin deletes it there first.",
	"template_publish": "Iglu is making a team template from an igloo of theirs, or its groups' owners have yet to answer. An owner answers it, or it ends by itself, first.",
	"active_igloo":     "An igloo of theirs is in use. Its owner or an admin saves, transfers or stops it first.",
	"break_glass":      "This is the break-glass account. Remove it from break-glass first.",
	"group_owner":      "They own a group. Give the group another owner first.",
	"project_owner":    "They own a project. They, or someone who manages projects, must give it another owner first (Change owner on the project's page).",
}

// Blocked is the answer to an erasure that something stops.
type Blocked struct{ Blockers []Blocker }

func (b *Blocked) Error() string {
	return fmt.Sprintf("privacy: erasure blocked by %d things", len(b.Blockers))
}

// Erasure is an erasure request and, once done, its certificate.
type Erasure struct {
	UserID      string          `json:"user_id"`
	RequestedBy string          `json:"requested_by,omitempty"`
	RequestedAt time.Time       `json:"requested_at"`
	FinishedAt  *time.Time      `json:"finished_at,omitempty"`
	Certificate json.RawMessage `json:"certificate,omitempty"`
	// IgloosLeft is how many of their igloos are still being deleted.
	IgloosLeft int `json:"igloos_left"`
}

// Retained names what an erasure keeps, without the person's name, because
// a retention obligation covers it: the audit log (its personal fields
// shredded) and usage counts, which carry only the bare user id.
var Retained = []string{AuditLog + " (pseudonymised)", Usage + " (user id only)"}

// Blockers lists what stops a person's erasure.
func (s *Service) Blockers(ctx context.Context, userID string) ([]Blocker, error) {
	var id pgtype.UUID
	if id.Scan(userID) != nil {
		return nil, ErrNoPerson
	}
	rows, err := store.New(s.pool).ErasureBlockers(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("privacy: erasure blockers: %w", err)
	}
	out := []Blocker{}
	for _, r := range rows {
		out = append(out, Blocker{Code: r.Code, Name: r.Name, Message: blockerText[r.Code]})
	}
	return out, nil
}

// Erase starts erasing a person the caller has already suspended: it
// records the request, starts deleting their igloos and, when none is left,
// finishes at once. An erasure already asked for is finished if it can be.
func (s *Service) Erase(ctx context.Context, by, userID string) (Erasure, error) {
	blockers, err := s.Blockers(ctx, userID)
	if err != nil {
		return Erasure{}, err
	}
	if len(blockers) > 0 {
		return Erasure{}, &Blocked{blockers}
	}
	var id, byID pgtype.UUID
	_ = id.Scan(userID) // Blockers checked it
	_ = byID.Scan(by)   // unset for Iglu itself
	q := store.New(s.pool)
	started, err := q.StartErasure(ctx, store.StartErasureParams{UserID: id, RequestedBy: byID, Now: pgtype.Timestamptz{Time: s.now(), Valid: true}})
	if err != nil {
		return Erasure{}, fmt.Errorf("privacy: start erasure: %w", err)
	}
	if started == 1 {
		if err := s.log.Write(ctx, audit.Event{Action: "privacy.erase.request", TargetType: "user", TargetID: userID, Outcome: audit.Success}); err != nil {
			return Erasure{}, err
		}
	}
	row, err := q.GetErasure(ctx, id)
	if err != nil {
		return Erasure{}, err
	}
	return s.finish(ctx, row)
}

// FinishErasures finishes every erasure whose igloos are gone; call it
// every few minutes.
func (s *Service) FinishErasures(ctx context.Context) error {
	open, err := store.New(s.pool).OpenErasures(ctx)
	if err != nil {
		return fmt.Errorf("privacy: open erasures: %w", err)
	}
	for _, row := range open {
		if _, err := s.finish(ctx, row); err != nil {
			slog.ErrorContext(ctx, "an erasure could not finish", "event", "privacy.erase_failed", "user_id", row.UserID.String(), "error", err.Error())
		}
	}
	return nil
}

func (s *Service) finish(ctx context.Context, row store.PrivacyErasure) (Erasure, error) {
	out := erasureOf(row)
	if row.FinishedAt.Valid {
		return out, nil
	}
	igloos, err := store.New(s.pool).IgloosToErase(ctx, row.UserID)
	if err != nil {
		return out, fmt.Errorf("privacy: igloos to erase: %w", err)
	}
	for _, ig := range igloos {
		if ig.LegalHold || s.DeleteIgloo == nil || !slices.Contains([]string{"queued", "running", "stopped", "saved", "archived", "error"}, ig.Status) {
			continue // deleting already, or held since; the next pass looks again
		}
		if err := s.DeleteIgloo(ctx, ig.ID.String(), audit.Event{Details: map[string]any{"reason": "the owner's data is being erased"}}); err != nil {
			slog.WarnContext(ctx, "an erased person's igloo could not be deleted", "event", "privacy.erase_igloo_failed", "igloo_id", ig.ID.String(), "error", err.Error())
		}
	}
	if out.IgloosLeft = len(igloos); out.IgloosLeft > 0 {
		return out, nil
	}
	now := s.now().UTC()
	cert := map[string]any{
		"user_id": row.UserID.String(), "requested_at": row.RequestedAt.Time.UTC(), "erased_at": now,
		"deleted":  []string{"account", "identities", "directory record", "sessions", "command-line sign-ins", "SSH keys", "group memberships", "role assignments", "notifications", "personal secrets", "data access grants and requests", "download requests and decisions", "hosted sites", "site visits"},
		"retained": Retained, "data_key": "destroyed",
	}
	if row.RequestedBy.Valid {
		cert["requested_by"] = row.RequestedBy.String()
	}
	body, err := json.Marshal(cert)
	if err != nil {
		return out, err
	}
	if err := s.unstage(ctx, row.UserID); err != nil {
		return out, err
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		if err := q.DeletePersonDirectoryRecord(ctx, store.DeletePersonDirectoryRecordParams{UserID: row.UserID, InUse: true}); err != nil {
			return fmt.Errorf("privacy: erase the directory record: %w", err)
		}
		if err := ErasePerson(ctx, q, row.UserID); err != nil {
			return fmt.Errorf("privacy: erase person: %w", err)
		}
		if err := q.FinishErasure(ctx, store.FinishErasureParams{UserID: row.UserID, Now: pgtype.Timestamptz{Time: now, Valid: true}, Certificate: body}); err != nil {
			return err
		}
		// The certificate of erasure (spec §21.1).
		return s.log.Record(ctx, tx, audit.Event{Action: "privacy.erase", TargetType: "user", TargetID: row.UserID.String(), Outcome: audit.Success, Details: cert})
	})
	if err != nil {
		return out, err
	}
	out.FinishedAt, out.Certificate = &now, body
	return out, nil
}

func erasureOf(r store.PrivacyErasure) Erasure {
	e := Erasure{UserID: r.UserID.String(), RequestedAt: r.RequestedAt.Time, Certificate: r.Certificate}
	if r.RequestedBy.Valid {
		e.RequestedBy = r.RequestedBy.String()
	}
	if r.FinishedAt.Valid {
		e.FinishedAt = &r.FinishedAt.Time
	}
	return e
}

// Erasures lists the newest erasure requests.
func (s *Service) Erasures(ctx context.Context) ([]Erasure, error) {
	rows, err := store.New(s.pool).Erasures(ctx, 200)
	if err != nil {
		return nil, fmt.Errorf("privacy: erasures: %w", err)
	}
	out := make([]Erasure, len(rows))
	for i, r := range rows {
		out[i] = erasureOf(r)
	}
	return out, nil
}

// Erasure returns the erasure asked for a person, if any.
func (s *Service) Erasure(ctx context.Context, userID string) (Erasure, bool, error) {
	var id pgtype.UUID
	if id.Scan(userID) != nil {
		return Erasure{}, false, nil
	}
	row, err := store.New(s.pool).GetErasure(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Erasure{}, false, nil
	}
	if err != nil {
		return Erasure{}, false, fmt.Errorf("privacy: erasure: %w", err)
	}
	return erasureOf(row), true, nil
}
