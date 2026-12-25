package downloads

import (
	"archive/tar"
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/metrics"
	"github.com/mchrisgm/iglu-code/internal/notify"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Decision is one approver's say on a request.
type Decision struct {
	ApproverID, ApproverName, Comment string
	Approve                           bool
	At                                time.Time
}

// Decisions returns a request's decisions, oldest first.
func (s *Service) Decisions(ctx context.Context, id string) ([]Decision, error) {
	rows, err := store.New(s.pool).DownloadDecisions(ctx, pgUUID(id))
	if err != nil {
		return nil, fmt.Errorf("downloads: decisions: %w", err)
	}
	out := make([]Decision, len(rows))
	for i, r := range rows {
		out[i] = Decision{ApproverID: r.ApproverID.String(), ApproverName: r.ApproverName, Comment: r.Comment, Approve: r.Approve, At: r.DecidedAt.Time}
	}
	return out, nil
}

// Decide records an approver's decision (spec §16.2 step 6). One rejection
// rejects the request; it is approved once approvals_needed distinct
// approvers have approved it. Requesters never decide their own.
func (s *Service) Decide(ctx context.Context, id string, by Approver, approve bool, comment string) (Request, error) {
	approver := by.UserID
	comment = strings.TrimSpace(comment)
	if len(comment) > 2000 {
		return Request{}, invalid("comment", "Keep the comment to 2,000 characters.")
	}
	if !approve && comment == "" {
		return Request{}, invalid("comment", "Say why you reject it, so the requester knows what to change.")
	}
	err := s.inTx(ctx, func(q *store.Queries) error {
		row, err := q.LockDownloadRequest(ctx, pgUUID(id))
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoRequest
		}
		if err != nil {
			return err
		}
		if row.RequesterID.String() == approver {
			return &Problem{Code: "self_approval", Message: "You can't decide your own request."}
		}
		named, err := q.IsDownloadApprover(ctx, store.IsDownloadApproverParams{RequestID: row.ID, UserID: pgUUID(approver)})
		if err != nil {
			return err
		}
		may, err := s.may(ctx, by, row.RequesterID.String(), named)
		switch {
		case err != nil:
			return err
		case !may:
			return errNoRequest
		case row.Status == "pending" && !row.ExpiresAt.Time.After(s.Now()):
			return &Problem{Code: "decided", Message: "This request has expired."}
		case row.Status == "preparing":
			return &Problem{Code: "decided", Message: "Iglu is still making this export."}
		case row.Status != "pending":
			return &Problem{Code: "decided", Message: "This request is already " + row.Status + "."}
		}
		if approver != "" { // the request's ticket names someone Iglu does not know
			n, err := q.InsertDownloadDecision(ctx, store.InsertDownloadDecisionParams{RequestID: row.ID, ApproverID: pgUUID(approver), Approve: approve, Comment: comment})
			if err != nil {
				return err
			}
			if n == 0 && !by.Ticket {
				return &Problem{Code: "decided", Message: "You have already decided this request. A second approval must come from someone else."}
			}
		}
		if !approve {
			return q.DecideDownload(ctx, store.DecideDownloadParams{ID: row.ID, Status: "rejected"})
		}
		count, err := q.CountDownloadApprovals(ctx, row.ID)
		if err != nil || count < int64(row.ApprovalsNeeded) && !by.Ticket {
			return err
		}
		var rules Rules
		_ = requestRules(row, &rules)
		if row.SiteID.Valid {
			rules.LinkMaxUses = 1 // published once; until the link would expire, the sweep keeps trying
		}
		lasts := time.Duration(max(rules.LinkExpiryHours, 1)) * time.Hour
		if row.Kind == Duplicate {
			rules.LinkMaxUses, lasts = 1, duplicateFor
		}
		return q.DecideDownload(ctx, store.DecideDownloadParams{ID: row.ID, Status: "approved",
			LinkExpiresAt: pgtype.Timestamptz{Time: s.Now().Add(lasts), Valid: true},
			UsesLeft:      pgtype.Int4{Int32: int32(max(rules.LinkMaxUses, 1)), Valid: true}, //nolint:gosec // G115: a policy number, far below 2^31
		})
	})
	if err != nil {
		return Request{}, err
	}
	return s.Get(ctx, id)
}

// Decided does what follows from a decision that Decide saved: it publishes an
// approved site, or tells the requester. A request that needs another approval
// is left as it is.
func (s *Service) Decided(ctx context.Context, req Request, comment string) (Request, error) {
	settled := req.Status
	if settled != "approved" && settled != "rejected" {
		return req, nil
	}
	metrics.Downloads.WithLabelValues(settled).Inc()
	// The decision is saved; the rest must not depend on the caller staying connected.
	ctx = context.WithoutCancel(ctx)
	comment = strings.TrimSpace(comment)
	if settled == "approved" && req.SiteID != "" {
		if err := s.publish(ctx, req, comment); err != nil {
			slog.ErrorContext(ctx, "an approved site was not published; Iglu will try again", "event", "downloads.publish_failed", "request", req.ID, "error", err.Error())
		}
		return s.Get(ctx, req.ID)
	}
	if s.Notify != nil {
		n := notify.Notice{Kind: notify.DownloadDecided, Title: "Your download from " + req.IglooName + " was approved", Link: "/downloads", Body: comment}
		if settled == "rejected" {
			n.Title, n.Severity = "Your download from "+req.IglooName+" was rejected", "warning"
			if req.SiteID != "" {
				n.Title, n.Link = "Publishing your site "+req.SiteName+" was rejected", "/sites/"+req.SiteID
			}
		}
		if req.Kind == Work {
			n.Title = "Your export of " + req.IglooName + " was " + settled
		}
		if req.Kind == Duplicate {
			n.Title, n.Link = "You may duplicate "+req.IglooName, "/?duplicate="+req.IglooID
			if settled == "rejected" {
				n.Title = "You may not duplicate " + req.IglooName
			}
		}
		if _, nerr := s.Notify.Send(ctx, []string{req.RequesterID}, n); nerr != nil {
			slog.WarnContext(ctx, "a requester was not told of a decision", "event", "downloads.notify_failed", "error", nerr.Error())
		}
	}
	if settled == "rejected" {
		// Rejected files are kept 7 days (spec §16.2 step 8), then swept.
		slog.InfoContext(ctx, "a download request was rejected", "event", "downloads.rejected", "request", req.ID)
	}
	return req, nil
}

// publish puts an approved request's files on its site and tells the owner.
// When the site refuses them there is nothing more to wait for; after an
// error the files stay staged and the sweep tries again.
func (s *Service) publish(ctx context.Context, req Request, comment string) error {
	if s.Publish == nil {
		return errors.New("downloads: nothing to publish sites with")
	}
	files, w := io.Pipe()
	go func() { _ = w.CloseWithError(s.writeTar(w, req)) }()
	why, err := s.Publish(ctx, req, files)
	_ = files.Close() // ends the writer, whatever was read
	if err != nil {
		return err
	}
	if err := s.Unstage(ctx, req.ID); err != nil {
		return err
	}
	if s.Notify == nil {
		return nil
	}
	n := notify.Notice{Kind: notify.DownloadDecided, Title: "Your site " + req.SiteName + " was approved and is published", Body: comment, Link: "/sites/" + req.SiteID}
	if why != "" {
		n.Title, n.Body, n.Severity = "Your site "+req.SiteName+" was approved but could not be published", why, "warning"
	}
	if _, err := s.Notify.Send(ctx, []string{req.RequesterID}, n); err != nil {
		slog.WarnContext(ctx, "a requester was not told their site is published", "event", "downloads.notify_failed", "error", err.Error())
	}
	return nil
}

// writeTar sends a request's staged files under their own names.
func (s *Service) writeTar(w io.Writer, req Request) error {
	tw := tar.NewWriter(w)
	for i, f := range req.Files {
		if err := tw.WriteHeader(&tar.Header{Name: f.Path, Mode: 0o600, Size: f.Size, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		in, err := os.Open(filepath.Join(s.Dir, req.ID, strconv.Itoa(i))) //nolint:gosec // G304: a name Iglu made
		if err != nil {
			return fmt.Errorf("downloads: open staged file: %w", err)
		}
		_, err = io.Copy(tw, in)
		_ = in.Close()
		if err != nil {
			return err
		}
	}
	return tw.Close()
}

func requestRules(row store.DownloadRequest, rules *Rules) error {
	return json.Unmarshal(row.Rules, rules)
}

// Taken is an approved request's files, opened for one download.
type Taken struct {
	Request
	// Name is the file name to offer: the file's own, or igloo-<id>.zip.
	Name string
	// Last says this was the link's last use.
	Last bool
	open []*os.File
}

// Take uses a request's link once for its requester (spec §16.2 step 7): it
// must be approved, unexpired and have uses left. The files are opened first,
// so an instance without them (staged files live on the instance that staged
// them) fails without spending the link.
func (s *Service) Take(ctx context.Context, id, user string) (Taken, error) {
	req, err := s.Get(ctx, id)
	if err != nil {
		return Taken{}, err
	}
	var open []*os.File
	closeAll := func() {
		for _, f := range open {
			_ = f.Close()
		}
	}
	if req.Staged {
		for i := range req.Files {
			f, err := os.Open(filepath.Join(s.Dir, id, strconv.Itoa(i))) //nolint:gosec // G304: a name Iglu made
			if err != nil {
				closeAll()
				return Taken{}, fmt.Errorf("downloads: open staged file: %w", err)
			}
			open = append(open, f)
		}
	}
	row, err := store.New(s.pool).TakeDownload(ctx, store.TakeDownloadParams{ID: pgUUID(id), RequesterID: pgUUID(user),
		Now: pgtype.Timestamptz{Time: s.Now(), Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		closeAll()
		return Taken{}, &Problem{Code: "link_spent", Message: "This download link has expired or been used. Ask for the files again."}
	}
	if err != nil {
		closeAll()
		return Taken{}, fmt.Errorf("downloads: take: %w", err)
	}
	if req, err = s.Get(ctx, id); err != nil {
		closeAll()
		return Taken{}, err
	}
	t := Taken{Request: req, Last: row.UsesLeft.Int32 == 0, open: open}
	if len(req.Files) == 1 {
		t.Name = path.Base(req.Files[0].Path)
	} else {
		t.Name = "igloo-" + safeName(req.IglooName) + "-files.zip"
	}
	if req.Rules.NotifyOwner && s.Notify != nil {
		if _, nerr := s.Notify.Send(ctx, []string{req.RequesterID}, notify.Notice{Kind: notify.DownloadTaken, Title: "Files downloaded from " + req.IglooName,
			Body: fmt.Sprintf("%d file(s) were downloaded with your link. If this was not you, tell your admin.", len(req.Files)), Link: "/downloads"}); nerr != nil {
			slog.WarnContext(ctx, "an owner was not told of a download", "event", "downloads.notify_failed", "error", nerr.Error())
		}
	}
	return t, nil
}

// WriteTo sends the files: the one file as it is, several as a zip under
// their work-folder paths. It closes them.
func (t Taken) WriteTo(w io.Writer) (int64, error) {
	defer func() {
		for _, f := range t.open {
			_ = f.Close()
		}
	}()
	if len(t.open) == 1 {
		return io.Copy(w, t.open[0])
	}
	zw := zip.NewWriter(w)
	for i, file := range t.Files {
		out, err := zw.CreateHeader(&zip.FileHeader{Name: file.Path, Method: zip.Deflate})
		if err == nil {
			_, err = io.Copy(out, t.open[i])
		}
		if err != nil {
			return 0, err
		}
	}
	return 0, zw.Close()
}

// Unstage deletes a request's staged files once they may not be taken again.
func (s *Service) Unstage(ctx context.Context, id string) error {
	if err := os.RemoveAll(filepath.Join(s.Dir, id)); err != nil {
		return fmt.Errorf("downloads: delete staged files: %w", err)
	}
	return store.New(s.pool).UnstageDownload(ctx, pgUUID(id))
}

// Sweep expires requests without a decision (DOWNLOAD_REQUEST_TTL_HOURS) and
// what suspended people asked for or were given (spec §4), publishes approved
// sites that could not go online at once, and deletes staged
// files after download or expiry, and rejected ones after 7 days (spec §16.2
// steps 8 and 9). Request metadata is kept.
func (s *Service) Sweep(ctx context.Context) error {
	now := s.Now()
	q := store.New(s.pool)
	expired, err := q.ExpireDownloadRequests(ctx, pgtype.Timestamptz{Time: now, Valid: true})
	if err != nil {
		return fmt.Errorf("downloads: expire: %w", err)
	}
	metrics.Downloads.WithLabelValues("expired").Add(float64(len(expired)))
	for _, e := range expired {
		if e.Suspended {
			slog.InfoContext(ctx, "a suspended person's download request was ended", "event", "downloads.suspended", "request", e.ID.String())
			if s.Audit != nil {
				if err := s.Audit.Write(ctx, audit.Event{Action: "download.cancel", TargetType: "download", TargetID: e.ID.String(), Outcome: audit.Success,
					Details: map[string]any{"igloo": e.IglooID.String(), "igloo_name": e.IglooName, "requester": e.RequesterID.String(), "reason": "suspended"}}); err != nil {
					return err
				}
			}
			continue
		}
		if s.Notify != nil && !e.Gone {
			title, link := "Your download request expired", "/downloads"
			switch {
			case e.Kind == Duplicate:
				title, link = "Your request to duplicate "+e.IglooName+" expired", "/?duplicate="+e.IglooID.String()
			case e.Kind == Work:
				title = "Your request to export the work of " + e.IglooName + " expired"
			case e.SiteName != "":
				title = "Your request to publish " + e.SiteName + " expired"
			}
			_, _ = s.Notify.Send(ctx, []string{e.RequesterID.String()}, notify.Notice{Kind: notify.DownloadDecided, Title: title,
				Body: "No one decided it in time. Ask again if you still need it.", Link: link, Severity: "warning"})
		}
	}
	if err := s.loseExports(ctx); err != nil {
		return err
	}
	// Approved sites that could not go online when they were approved. One
	// staged on another instance is left for that instance.
	late, err := q.UnpublishedSiteRequests(ctx, pgtype.Timestamptz{Time: now, Valid: true})
	if err != nil {
		return fmt.Errorf("downloads: unpublished sites: %w", err)
	}
	for _, id := range late {
		req, err := s.Get(ctx, id.String())
		if err == nil {
			err = s.publish(ctx, req, "")
		}
		if err != nil {
			slog.WarnContext(ctx, "an approved site is still not published", "event", "downloads.publish_failed", "request", id.String(), "error", err.Error())
		}
	}
	spent, err := q.SpentDownloads(ctx, store.SpentDownloadsParams{Now: pgtype.Timestamptz{Time: now, Valid: true},
		RejectedBefore: pgtype.Timestamptz{Time: now.Add(-7 * 24 * time.Hour), Valid: true}})
	if err != nil {
		return fmt.Errorf("downloads: spent: %w", err)
	}
	for _, id := range spent {
		if err := s.Unstage(ctx, id.String()); err != nil {
			return err
		}
	}
	return nil
}

// safeName keeps letters, digits, dashes and dots of a name for a file name.
func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.':
			return r
		}
		return '-'
	}, s)
}
