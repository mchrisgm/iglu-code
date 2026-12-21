package downloads

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/entitlements"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Policy returns a person's download approval rules and the groups whose
// policies set their file download to approval (from the entitlement steps).
type Policy func(ctx context.Context, userID string) (Rules, []string, error)

// approvers resolves a request's approver rules to people (spec §16.2 step
// 5): the line manager, owners of the groups that set approval (or, when the
// global default did, of the requester's own groups), the members of named
// groups, holders of named roles, and named people. Never the requester.
func (s *Service) approvers(ctx context.Context, requester string, rules Rules, groups []pgtype.UUID) ([]pgtype.UUID, error) {
	q := store.New(s.pool)
	in := store.DownloadApproverCandidatesParams{RequesterID: pgUUID(requester), OwnerGroups: []pgtype.UUID{}, MemberGroups: []pgtype.UUID{},
		UserIds: []pgtype.UUID{}, Logins: []string{}}
	var roleNames []string
	for _, a := range rules.Approvers {
		kind, value, _ := strings.Cut(a, ":")
		switch kind {
		case "line_manager":
			in.LineManager = true
		case "group_owners":
			owners := groups
			if len(owners) == 0 {
				own, err := q.GroupsHeldBy(ctx, in.RequesterID)
				if err != nil {
					return nil, fmt.Errorf("downloads: the requester's groups: %w", err)
				}
				owners = own
			}
			in.OwnerGroups = append(in.OwnerGroups, owners...)
		case "group":
			in.MemberGroups = append(in.MemberGroups, pgUUID(value))
		case "role":
			roleNames = append(roleNames, value)
		case "user":
			if id := pgUUID(value); id.Valid {
				in.UserIds = append(in.UserIds, id)
			} else {
				in.Logins = append(in.Logins, strings.ToLower(value))
			}
		}
	}
	people, err := q.DownloadApproverCandidates(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("downloads: approvers: %w", err)
	}
	if len(roleNames) > 0 {
		roles, err := q.RoleIDsByName(ctx, roleNames)
		if err != nil {
			return nil, fmt.Errorf("downloads: approver roles: %w", err)
		}
		// shortcut: only holders of a role for the whole firm; a holder scoped to the requester's cost centre or group is not asked yet (#299).
		holders, err := q.RoleHolders(ctx, store.RoleHoldersParams{RoleIds: roles, At: pgtype.Timestamptz{Time: s.Now(), Valid: true}})
		if err != nil {
			return nil, fmt.Errorf("downloads: approver roles: %w", err)
		}
		for _, h := range holders {
			if h.ID != in.RequesterID {
				people = append(people, h.ID)
			}
		}
	}
	seen := map[pgtype.UUID]bool{}
	out := people[:0]
	for _, p := range people {
		if seen[p] {
			continue
		}
		seen[p] = true
		if s.Across != nil {
			if across, err := s.Across(ctx, requester, p.String()); err != nil {
				return nil, fmt.Errorf("downloads: approver barriers: %w", err)
			} else if across {
				continue // a request is never routed across an information barrier (§5.9)
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// PolicyFrom reads a person's entitlements: the merged download_approval
// rules, and each policy step that offered approval for features.file_download.
func PolicyFrom(forUser func(context.Context, string) (map[string]entitlements.Field, error)) Policy {
	return func(ctx context.Context, userID string) (Rules, []string, error) {
		var rules Rules
		held, err := forUser(ctx, userID)
		if err != nil {
			return rules, nil, err
		}
		if err := json.Unmarshal(held["features.download_approval"].Value, &rules); err != nil {
			return rules, nil, fmt.Errorf("download_approval: %w", err)
		}
		var out []string
		for _, step := range held["features.file_download"].Steps {
			if step.GroupID != "" && string(step.Value) == `"approval"` && !slices.Contains(out, step.GroupID) {
				out = append(out, step.GroupID)
			}
		}
		return rules, out, nil
	}
}

// Approval is a request as one of its approvers sees it in My approvals.
type Approval struct {
	Request
	DecidedByMe bool
}

// Approvals returns the requests a person may decide, waiting ones first.
func (s *Service) Approvals(ctx context.Context, userID string) ([]Approval, error) {
	rows, err := store.New(s.pool).DownloadApprovals(ctx, pgUUID(userID))
	if err != nil {
		return nil, fmt.Errorf("downloads: approvals: %w", err)
	}
	out := make([]Approval, 0, len(rows))
	for _, r := range rows {
		if barred, err := s.barred(ctx, r.DownloadRequest.RequesterID.String(), userID); err != nil {
			return nil, err
		} else if barred {
			continue
		}
		out = append(out, Approval{Request: requestOf(r.DownloadRequest, r.RequesterName), DecidedByMe: r.DecidedByMe})
	}
	return out, nil
}

// barred says whether a barrier has come to stand between a request's
// requester and one of its approvers, who were fixed when it was made (§5.9).
func (s *Service) barred(ctx context.Context, requester, approver string) (bool, error) {
	if s.Across == nil {
		return false, nil
	}
	across, err := s.Across(ctx, requester, approver)
	if err != nil {
		return false, fmt.Errorf("downloads: approver barriers: %w", err)
	}
	return across, nil
}

// IsApprover says whether a person may decide a request.
func (s *Service) IsApprover(ctx context.Context, requestID, userID string) (bool, error) {
	ok, err := store.New(s.pool).IsDownloadApprover(ctx, store.IsDownloadApproverParams{RequestID: pgUUID(requestID), UserID: pgUUID(userID)})
	if err != nil {
		return false, fmt.Errorf("downloads: approver: %w", err)
	}
	if !ok {
		return false, nil
	}
	req, err := s.Get(ctx, requestID)
	if err != nil {
		return false, err
	}
	barred, err := s.barred(ctx, req.RequesterID, userID)
	return !barred && err == nil, err
}

// GroupStats is one group's download requests in a period (spec §16.3).
type GroupStats struct {
	GroupID, GroupName                                  string
	Requests, Approved, Rejected, Expired, AutoApproved int
	MedianApproval                                      time.Duration
}

// Report counts requests since a time by the groups that set approval.
func (s *Service) Report(ctx context.Context, since time.Time) ([]GroupStats, error) {
	rows, err := store.New(s.pool).DownloadReport(ctx, pgtype.Timestamptz{Time: since, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("downloads: report: %w", err)
	}
	out := make([]GroupStats, len(rows))
	for i, r := range rows {
		out[i] = GroupStats{GroupName: r.GroupName, Requests: int(r.Requests), Approved: int(r.Approved), Rejected: int(r.Rejected), Expired: int(r.Expired),
			AutoApproved: int(r.AutoApproved), MedianApproval: time.Duration(r.MedianSeconds * float64(time.Second))}
		if r.GroupID.Valid {
			out[i].GroupID = r.GroupID.String()
		}
	}
	return out, nil
}

// ToDecide counts the pending requests a person may still decide.
func (s *Service) ToDecide(ctx context.Context, userID string) (int, error) {
	requesters, err := store.New(s.pool).DownloadRequestersToDecide(ctx, pgUUID(userID))
	if err != nil {
		return 0, fmt.Errorf("downloads: to decide: %w", err)
	}
	n := 0
	for _, r := range requesters {
		barred, err := s.barred(ctx, r.String(), userID)
		if err != nil {
			return 0, err
		}
		if !barred {
			n++
		}
	}
	return n, nil
}
