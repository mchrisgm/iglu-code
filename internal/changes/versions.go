package changes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Version is one immutable copy of a versioned object (spec §13.2).
type Version struct {
	Number int
	// JSON is the object as the change left it; nil for the version a
	// delete made. The history list leaves it out.
	JSON            json.RawMessage
	Deleted         bool
	ChangeRequestID string
	AppliedAt       time.Time
	AppliedBy       string
}

// Keep stores the object after an applied change as its next version, and
// returns the number. Run it in the transaction that applied the change.
// changeRequest is empty for a change that needed no request.
func (s *Service) Keep(ctx context.Context, objectType, objectID string, after json.RawMessage, changeRequest, appliedBy string) (int, error) {
	p := store.InsertObjectVersionParams{ObjectType: objectType, ObjectID: objectID}
	if len(after) > 0 && string(after) != "null" {
		p.Json = after
	}
	for dst, src := range map[*pgtype.UUID]string{&p.ChangeRequestID: changeRequest, &p.AppliedBy: appliedBy} {
		if src == "" {
			continue
		}
		if err := dst.Scan(src); err != nil {
			return 0, fmt.Errorf("changes: keep a version: %w", err)
		}
	}
	n, err := store.New(s.db).InsertObjectVersion(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("changes: keep a version: %w", err)
	}
	return int(n), nil
}

// History lists an object's versions, newest first, without their content.
func (s *Service) History(ctx context.Context, objectType, objectID string) ([]Version, error) {
	rows, err := store.New(s.db).ObjectVersions(ctx, store.ObjectVersionsParams{ObjectType: objectType, ObjectID: objectID})
	if err != nil {
		return nil, fmt.Errorf("changes: history: %w", err)
	}
	out := make([]Version, 0, len(rows))
	for _, r := range rows {
		out = append(out, version(r.Version, nil, r.Deleted, r.ChangeRequestID, r.AppliedAt, r.AppliedByName))
	}
	return out, nil
}

// VersionOf returns one version with its content, or ErrNotFound.
func (s *Service) VersionOf(ctx context.Context, objectType, objectID string, number int) (Version, error) {
	if number < 1 || number > 1<<30 {
		return Version{}, ErrNotFound
	}
	r, err := store.New(s.db).ObjectVersion(ctx, store.ObjectVersionParams{ObjectType: objectType, ObjectID: objectID, Version: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return Version{}, ErrNotFound
	}
	if err != nil {
		return Version{}, fmt.Errorf("changes: version: %w", err)
	}
	return version(r.Version, r.Json, r.Json == nil, r.ChangeRequestID, r.AppliedAt, r.AppliedByName), nil
}

func version(n int32, raw []byte, deleted bool, cr pgtype.UUID, at pgtype.Timestamptz, by string) Version {
	v := Version{Number: int(n), JSON: raw, Deleted: deleted, AppliedAt: at.Time, AppliedBy: by}
	if cr.Valid {
		v.ChangeRequestID = cr.String()
	}
	return v
}
