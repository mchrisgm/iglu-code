// Package quotas keeps pooled team quotas (spec §5.8): limits a group and
// every group below it share, checked up a billing group's chain.
package quotas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Limits are a group's pooled limits; nil means no pooled limit.
type Limits struct {
	RunningCores, RunningMemoryGB, RunningIgloos, TotalDiskGB, GPUs, TeamTemplates, Sites *int
}

// Quota is a group's limits as stored. Version 0 means the group has none yet.
type Quota struct {
	Group, GroupName string
	Limits
	Version   int
	UpdatedBy string
	UpdatedAt time.Time
	// ChangeRequest is the change request that last set it, if any.
	ChangeRequest string
}

// Usage is what a group and the groups below it use now.
type Usage struct {
	RunningCores, RunningMemoryMB, RunningIgloos, TotalDiskGB, GPUs, Sites int
}

// Problem is a refusal the caller can show.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "quotas: " + p.Code + ": " + p.Message }

var (
	errStale   = &Problem{Code: "conflict", Message: "Someone changed these quotas since you read them. Load them again and redo your change."}
	errNoGroup = &Problem{Code: "not_found", Message: "There is no group with that id."}
)

// Service reads and writes pooled quotas.
type Service struct{ db store.DBTX }

// New returns the service; its writes join a request's transaction.
func New(pool *pgxpool.Pool) *Service { return &Service{db: store.Route(pool)} }

func key(id string) (pgtype.UUID, bool) {
	var k pgtype.UUID
	return k, k.Scan(id) == nil
}

func num(v pgtype.Int4) *int {
	if !v.Valid {
		return nil
	}
	n := int(v.Int32)
	return &n
}

func col(v *int) pgtype.Int4 {
	if v == nil {
		return pgtype.Int4{}
	}
	return pgtype.Int4{Int32: int32(*v), Valid: true} //nolint:gosec // validated 0 to 1,000,000 below
}

func quotaOf(q store.GroupQuota) Quota {
	out := Quota{Group: q.GroupID.String(), Version: int(q.Version), UpdatedAt: q.UpdatedAt.Time, Limits: Limits{
		RunningCores: num(q.RunningCores), RunningMemoryGB: num(q.RunningMemoryGb), RunningIgloos: num(q.RunningIgloos),
		TotalDiskGB: num(q.TotalDiskGb), GPUs: num(q.Gpus), TeamTemplates: num(q.TeamTemplates), Sites: num(q.Sites)}}
	if q.UpdatedBy.Valid {
		out.UpdatedBy = q.UpdatedBy.String()
	}
	if q.ChangeRequestID.Valid {
		out.ChangeRequest = q.ChangeRequestID.String()
	}
	return out
}

// Get returns a group's quota: version 0 and no limits when it has none.
func (s *Service) Get(ctx context.Context, group string) (Quota, error) {
	k, ok := key(group)
	if !ok {
		return Quota{}, errNoGroup
	}
	q, err := store.New(s.db).GroupQuota(ctx, k)
	if errors.Is(err, pgx.ErrNoRows) {
		return Quota{Group: group}, nil
	}
	if err != nil {
		return Quota{}, fmt.Errorf("quotas: get: %w", err)
	}
	return quotaOf(q), nil
}

// List returns every group with a pooled quota, by group name.
func (s *Service) List(ctx context.Context) ([]Quota, error) {
	rows, err := store.New(s.db).GroupQuotas(ctx)
	if err != nil {
		return nil, fmt.Errorf("quotas: list: %w", err)
	}
	out := make([]Quota, len(rows))
	for i, r := range rows {
		out[i] = quotaOf(r.GroupQuota)
		out[i].GroupName = r.GroupName
	}
	return out, nil
}

// MaxLimit bounds every limit, far above any real team.
const MaxLimit = 1_000_000

// Put sets a group's limits at the version read (0 for a group with none).
func (s *Service) Put(ctx context.Context, group string, version int, l Limits, by string) (Quota, error) {
	k, ok := key(group)
	if !ok {
		return Quota{}, errNoGroup
	}
	for field, v := range map[string]*int{"running_cores": l.RunningCores, "running_memory_gb": l.RunningMemoryGB, "running_igloos": l.RunningIgloos,
		"total_disk_gb": l.TotalDiskGB, "gpus": l.GPUs, "team_templates": l.TeamTemplates, "sites": l.Sites} {
		if v != nil && (*v < 0 || *v > MaxLimit) {
			return Quota{}, &Problem{Code: "invalid", Field: field, Message: "Give a whole number from 0 to 1,000,000, or leave it empty for no pooled limit."}
		}
	}
	who, _ := key(by)
	q := store.New(s.db)
	var row store.GroupQuota
	var err error
	if version == 0 {
		row, err = q.InsertGroupQuota(ctx, store.InsertGroupQuotaParams{GroupID: k, RunningCores: col(l.RunningCores), RunningMemoryGb: col(l.RunningMemoryGB),
			RunningIgloos: col(l.RunningIgloos), TotalDiskGb: col(l.TotalDiskGB), Gpus: col(l.GPUs), TeamTemplates: col(l.TeamTemplates), Sites: col(l.Sites), UpdatedBy: who})
	} else {
		row, err = q.UpdateGroupQuota(ctx, store.UpdateGroupQuotaParams{GroupID: k, Version: int32(version), RunningCores: col(l.RunningCores), //nolint:gosec // a stored version
			RunningMemoryGb: col(l.RunningMemoryGB), RunningIgloos: col(l.RunningIgloos), TotalDiskGb: col(l.TotalDiskGB), Gpus: col(l.GPUs),
			TeamTemplates: col(l.TeamTemplates), Sites: col(l.Sites), UpdatedBy: who})
	}
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Quota{}, errStale
	case errors.As(err, &pg) && pg.Code == "23503":
		return Quota{}, errNoGroup
	case err != nil:
		return Quota{}, fmt.Errorf("quotas: put: %w", err)
	}
	return quotaOf(row), nil
}

// FallbackBillingGroup is the billing group of someone whose cores no group
// grants: one of their own groups, a pooled one first, or "" with none (spec
// §5.8).
func (s *Service) FallbackBillingGroup(ctx context.Context, user string) (string, error) {
	k, ok := key(user)
	if !ok {
		return "", nil
	}
	g, err := store.New(s.db).FallbackBillingGroup(ctx, k)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("quotas: billing group: %w", err)
	}
	return g.String(), nil
}

// BillingChoices are the groups user is in, by name (spec §14.2).
func (s *Service) BillingChoices(ctx context.Context, user string) ([]store.BillingChoicesRow, error) {
	k, ok := key(user)
	if !ok {
		return nil, nil
	}
	all, err := store.New(s.db).BillingChoices(ctx, k)
	if err != nil {
		return nil, fmt.Errorf("quotas: billing choices: %w", err)
	}
	return all, nil
}

// Usage is what the group and every group below it use now.
func (s *Service) Usage(ctx context.Context, group string) (Usage, error) {
	k, ok := key(group)
	if !ok {
		return Usage{}, errNoGroup
	}
	u, err := store.New(s.db).GroupQuotaUsage(ctx, k)
	if err != nil {
		return Usage{}, fmt.Errorf("quotas: usage: %w", err)
	}
	return Usage{RunningCores: int(u.RunningCores), RunningMemoryMB: int(u.RunningMemoryMb), RunningIgloos: int(u.RunningIgloos),
		TotalDiskGB: int(u.TotalDiskGb), GPUs: int(u.Gpus), Sites: int(u.Sites)}, nil
}

// TeamIgloo is one of a team's running igloos, for its owners (spec §5.8).
type TeamIgloo struct {
	ID, Name, Owner, OwnerName string
	Cores, MemoryMB            int
	// ActiveAt is when it was last used, or started if later.
	ActiveAt time.Time
}

// Running lists the running igloos billed to the group or a group below it,
// longest idle first.
func (s *Service) Running(ctx context.Context, group string) ([]TeamIgloo, error) {
	k, ok := key(group)
	if !ok {
		return nil, errNoGroup
	}
	rows, err := store.New(s.db).GroupRunningIgloos(ctx, k)
	if err != nil {
		return nil, fmt.Errorf("quotas: running igloos: %w", err)
	}
	out := make([]TeamIgloo, 0, len(rows))
	for _, r := range rows {
		var size struct {
			Cores    int `json:"igloos.cores"`
			MemoryMB int `json:"igloos.memory_mb"`
		}
		_ = json.Unmarshal(r.SettingsJson, &size) // written by Iglu; a missing size shows as 0
		out = append(out, TeamIgloo{ID: r.ID.String(), Name: r.Name, Owner: r.OwnerID.String(), OwnerName: r.OwnerName,
			Cores: size.Cores, MemoryMB: size.MemoryMB, ActiveAt: r.ActiveAt.Time})
	}
	return out, nil
}

// Team is the cores pool that leaves the least room up a billing group's
// chain, for the new-igloo dialog's "Team: 48 of 64 cores in use" line.
type Team struct {
	Group, GroupName string
	CoresUsed, Limit int
}

// TightestCores returns the pool with the least room for cores from the group
// up, or nil when no group on the way caps cores.
func (s *Service) TightestCores(ctx context.Context, group string) (*Team, error) {
	k, ok := key(group)
	if !ok {
		return nil, errNoGroup
	}
	q := store.New(s.db)
	chain, err := q.QuotaChain(ctx, k) // its row lock lasts this one statement outside a transaction
	if err != nil {
		return nil, fmt.Errorf("quotas: chain: %w", err)
	}
	var best *Team
	for _, c := range chain {
		if !c.GroupQuota.RunningCores.Valid {
			continue
		}
		u, err := q.GroupQuotaUsage(ctx, c.GroupQuota.GroupID)
		if err != nil {
			return nil, fmt.Errorf("quotas: usage: %w", err)
		}
		t := Team{Group: c.GroupQuota.GroupID.String(), GroupName: c.GroupName, CoresUsed: int(u.RunningCores), Limit: int(c.GroupQuota.RunningCores.Int32)}
		if best == nil || t.Limit-t.CoresUsed < best.Limit-best.CoresUsed {
			best = &t
		}
	}
	return best, nil
}
