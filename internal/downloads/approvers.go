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
// policies set field, such as features.file_download, to approval (from the
// entitlement steps).
type Policy func(ctx context.Context, userID, field string) (Rules, []string, error)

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
	if len(roleNames) > 0 && s.Holders != nil {
		holders, err := s.Holders(ctx, roleNames, requester)
		if err != nil {
			return nil, fmt.Errorf("downloads: approver roles: %w", err)
		}
		for _, h := range holders {
			if h != requester {
				people = append(people, pgUUID(h))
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

// enoughApprovers is approvers, or a Problem when they are too few to give
// the approvals a request needs.
func (s *Service) enoughApprovers(ctx context.Context, requester string, rules Rules, groups []pgtype.UUID, needed int) ([]pgtype.UUID, error) {
	people, err := s.approvers(ctx, requester, rules, groups)
	switch {
	case err != nil:
		return nil, err
	case len(people) == 0:
		return nil, &Problem{Code: "no_approvers", Message: "No one can approve your downloads: your policy names approvers who are not in Iglu. Ask an admin to check the download approval settings."}
	case len(people) < needed:
		return nil, &Problem{Code: "no_approvers", Message: fmt.Sprintf("Your download needs %d approvals, but your policy names only %d person who can give one. Ask an admin to check the download approval settings.", needed, len(people))}
	}
	return people, nil
}

// PolicyFrom reads a person's entitlements: the merged download_approval
// rules, and each policy step that offered approval for the field asked about.
func PolicyFrom(forUser func(context.Context, string) (map[string]entitlements.Field, error)) Policy {
	return func(ctx context.Context, userID, field string) (Rules, []string, error) {
		var rules Rules
		held, err := forUser(ctx, userID)
		if err != nil {
			return rules, nil, err
		}
		if err := json.Unmarshal(held["features.download_approval"].Value, &rules); err != nil {
			return rules, nil, fmt.Errorf("download_approval: %w", err)
		}
		var out []string
		for _, step := range held[field].Steps {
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

// Approver is someone deciding download requests.
type Approver struct {
	UserID string
	// Any says whether they may decide this person's requests whoever the
	// policy names (downloads.approve_any over them); nil when they may not.
	Any func(ctx context.Context, requester string) (bool, error)
	// Ticket says that it was decided in a ticketing tool, which chooses who
	// may (spec §13.5), and that this is the whole decision. UserID is "" for
	// someone Iglu does not know.
	Ticket bool
}

// may says whether the approver may decide a request of requester's that
// names them or not. A barrier that has come to stand between the two since
// rules it out (§5.9).
func (s *Service) may(ctx context.Context, by Approver, requester string, named bool) (bool, error) {
	if requester == by.UserID {
		return false, nil
	}
	if by.Ticket {
		return true, nil
	}
	if !named {
		if by.Any == nil {
			return false, nil
		}
		if ok, err := by.Any(ctx, requester); err != nil || !ok {
			return false, err
		}
	}
	if s.Across == nil {
		return true, nil
	}
	across, err := s.Across(ctx, requester, by.UserID)
	if err != nil {
		return false, fmt.Errorf("downloads: approver barriers: %w", err)
	}
	return !across, nil
}

// Approvals returns the requests a person may decide, waiting ones first.
func (s *Service) Approvals(ctx context.Context, by Approver) ([]Approval, error) {
	rows, err := store.New(s.pool).DownloadApprovals(ctx, store.DownloadApprovalsParams{UserID: pgUUID(by.UserID), AnyRequest: by.Any != nil})
	if err != nil {
		return nil, fmt.Errorf("downloads: approvals: %w", err)
	}
	out := make([]Approval, 0, len(rows))
	for _, r := range rows {
		if may, err := s.may(ctx, by, r.DownloadRequestsBrief.RequesterID.String(), r.Named); err != nil {
			return nil, err
		} else if !may {
			continue
		}
		out = append(out, Approval{Request: requestOf(store.DownloadRequest(r.DownloadRequestsBrief), r.RequesterName), DecidedByMe: r.DecidedByMe})
	}
	return out, nil
}

// IsApprover says whether a person may decide a request.
func (s *Service) IsApprover(ctx context.Context, req Request, by Approver) (bool, error) {
	named, err := store.New(s.pool).IsDownloadApprover(ctx, store.IsDownloadApproverParams{RequestID: pgUUID(req.ID), UserID: pgUUID(by.UserID)})
	if err != nil {
		return false, fmt.Errorf("downloads: approver: %w", err)
	}
	return s.may(ctx, by, req.RequesterID, named)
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
