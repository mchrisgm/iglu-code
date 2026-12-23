package api

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/roles"
)

// ListApprovals is My approvals (spec §16.2, §28): everything that waits for
// the caller's decision, whatever it is about.
func (s *Server) ListApprovals(ctx context.Context, _ ListApprovalsRequestObject) (ListApprovalsResponseObject, error) {
	session, ok := currentSession(ctx)
	if !ok {
		return ListApprovals401JSONResponse{unauthenticated}, nil
	}
	items, err := s.approvals(ctx, session)
	if err != nil {
		return nil, err
	}
	return ListApprovals200JSONResponse{Approvals: items}, nil
}

// approvals gathers what the caller may decide now, oldest first. Each kind
// asks the rule its own page and decision use, so nothing is listed that the
// caller could not decide.
func (s *Server) approvals(ctx context.Context, session identity.Session) ([]Approval, error) {
	out := []Approval{}
	if s.accessRequests != nil {
		open, err := s.accessRequests.Pending(ctx, s.decider(session))
		if err != nil {
			return nil, err
		}
		for _, p := range open {
			subject := p.Field
			if d, ok := registry.Lookup(p.Field); ok {
				subject = d.Label
			}
			out = append(out, Approval{Kind: ApprovalKindAccess, Id: uuidOf(p.ID), Requester: p.User, Subject: subject, Reason: p.Justification, CreatedAt: p.CreatedAt, Link: "/requests"})
		}
	}
	if s.dataAccess != nil {
		queue, err := s.dataToDecide(ctx, session)
		if err != nil {
			return nil, err
		}
		rows, err := s.dataRequests(ctx, queue)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			out = append(out, Approval{Kind: ApprovalKindData, Id: r.Id, Requester: r.Requester.Name, Subject: r.SourceName, Reason: r.Justification, CreatedAt: r.CreatedAt, Link: "/requests"})
		}
	}
	if s.downloads != nil {
		by, err := s.downloadApprover(ctx, session)
		if err != nil {
			return nil, err
		}
		all, err := s.downloads.Approvals(ctx, by)
		if err != nil {
			return nil, err
		}
		for _, a := range all {
			if a.Status == "pending" && !a.DecidedByMe && a.ExpiresAt.After(time.Now()) {
				kind, subject := ApprovalKindDownload, fmt.Sprintf("%d from %s", a.FileCount, a.IglooName)
				switch {
				case a.Kind == downloads.Duplicate:
					kind, subject = ApprovalKindDuplicate, a.IglooName
				case a.Kind == downloads.Work:
					kind, subject = ApprovalKindExport, a.IglooName
				case a.SiteID != "":
					kind, subject = ApprovalKindPublish, a.SiteName
				}
				out = append(out, Approval{Kind: kind, Id: uuidOf(a.ID), Requester: a.RequesterName, Subject: subject,
					Reason: a.Justification, CreatedAt: a.CreatedAt, Link: "/approvals/downloads/" + a.ID})
			}
		}
	}
	if s.igloos != nil {
		offers, err := s.igloos.OffersOf(ctx, session.UserID)
		if err != nil {
			return nil, err
		}
		for _, o := range offers {
			if o.TransferOffer.ToUserID.String() == session.UserID && !igloos.HandingOver(o) {
				id := o.TransferOffer.ID.String()
				out = append(out, Approval{Kind: ApprovalKindTransfer, Id: uuidOf(id), Requester: o.ByName, Subject: o.IglooName,
					Reason: o.TransferOffer.Message, CreatedAt: o.TransferOffer.CreatedAt.Time, Link: "/?transfer=" + id})
			}
		}
	}
	if s.igloos != nil {
		manager, err := s.managesTemplates(ctx, session)
		if err != nil {
			return nil, err
		}
		publishes, err := s.igloos.Publishes(ctx, session.UserID, manager)
		if err != nil {
			return nil, err
		}
		for _, x := range publishes {
			if len(x.AnswerFor(session.UserID, manager)) > 0 {
				id := x.ID.String()
				out = append(out, Approval{Kind: ApprovalKindTemplate, Id: uuidOf(id), Requester: x.By, Subject: x.Name, Reason: x.VersionNote,
					CreatedAt: x.CreatedAt.Time, Link: "/team-templates?publish=" + id})
			}
		}
	}
	if s.changes != nil {
		if viewer := s.changeViewer(ctx); viewer.approves {
			list, err := s.changes.List(ctx, changes.Filter{Status: changes.Pending, NotAuthor: session.UserID}, 200)
			if err != nil {
				return nil, err
			}
			for _, cr := range list {
				if row := viewer.row(cr); row.CanDecide {
					out = append(out, Approval{Kind: ApprovalKindChange, Id: row.Id, Requester: cr.Author, Subject: row.Operation, Reason: cr.Reason, CreatedAt: cr.CreatedAt, Link: "/admin/changes/" + cr.ID})
				}
			}
		}
	}
	if s.barriers != nil && s.roles != nil {
		held, err := s.roles.Effective(ctx, session.UserID, session.Admin())
		if err != nil {
			return nil, err
		}
		if held.Authorize("barriers.cross_approve", roles.Resource{}).Allowed {
			all, err := s.barriers.Crossings(ctx, "")
			if err != nil {
				return nil, err
			}
			for _, c := range all {
				if c.Status == "pending" && c.User != session.UserID && c.Counterpart != session.UserID {
					out = append(out, Approval{Kind: ApprovalKindCrossing, Id: uuidOf(c.ID), Requester: c.UserName, Subject: c.Barrier, Reason: c.Reason, CreatedAt: c.CreatedAt, Link: "/admin/barriers"})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b Approval) int { return cmp.Compare(a.CreatedAt.Unix(), b.CreatedAt.Unix()) })
	return s.decidedHere(ctx, out)
}
