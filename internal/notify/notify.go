// Package notify keeps in-app notifications (spec §22): notices for one
// person each, a count of unread ones, and kinds a person has muted.
// Critical kinds cannot be muted.
package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// The kinds of notice. More arrive with the features that send them.
const (
	AccessRequestPending  = "access_request.pending"
	AccessRequestDecided  = "access_request.decided"
	DataRequestPending    = "data_request.pending"
	DataRequestDecided    = "data_request.decided"
	DataGrantChanged      = "data_grant.changed"
	DataAttachmentChanged = "data_attachment.changed"
	ChangeRequestPending  = "change_request.pending"
	ChangeRequestDecided  = "change_request.decided"
	AccessReviewDue       = "access_review.due"
	RoleActivated         = "role.activated"
	RoleExpiring          = "role.expiring"
	GrantExpiring         = "grant.expiring"
	SecretExpiring        = "secret.expiring"
	AuditChainBroken      = "alert.audit_chain"
	BreakGlassUsed        = "alert.break_glass"
	DeviceNew             = "device.new"
	HomeBackupFailed      = "home.backup_failed"
	CompanySignInChanged  = "alert.company_sign_in"
	DirectoryTrouble      = "alert.scim_directory"
	DirectoryLeavers      = "alert.scim_leavers"
	TemplateVulnerable    = "alert.template_vulnerable"
	ChangeApprovalAlert   = "alert.change_approval"
	DriveUnavailable      = "alert.drive_unavailable"
	IglooReady            = "igloo.ready"
	IglooError            = "igloo.error"
	IglooTightened        = "igloo.settings_tightened"
	IglooRestartNeeded    = "igloo.restart_needed"
	IglooExpiring         = "igloo.expiring"
	IglooTemplateBlocked  = "igloo.template_blocked"
	IglooUpdateAvailable  = "igloo.update_available"
	IglooPatched          = "igloo.patched"
	IglooMoved            = "igloo.moved"
	IglooCloneFailed      = "igloo.clone_failed"
	IglooSetupFailed      = "igloo.setup_failed"
	IglooPRClosed         = "igloo.pr_closed"
	IglooRuntimeFallback  = "igloo.runtime_fallback"
	IglooRuntimeBlocked   = "igloo.runtime_blocked"
	IglooArchive          = "igloo.archive"
	IglooIdleSoon         = "igloo.idle_soon"
	IglooIdleStopped      = "igloo.idle_stopped"
	IglooAdminMessage     = "igloo.admin_message"
	IglooDuplicated       = "igloo.duplicated"
	IglooExported         = "igloo.exported"
	IglooRestored         = "igloo.restored"
	WhatsNew              = "iglu.whats_new"
	IglooTransfer         = "igloo.transfer"
	IglooWorkspaceLogs    = "igloo.workspace_logs"
	TeamTemplateApproval  = "team_template.approval"
	TeamTemplateDecided   = "team_template.decided"
	TeamTemplateBlocked   = "team_template.deprecated"
	IglooSupportAccess    = "igloo.support_access"
	IglooShared           = "igloo.shared"
	CollabInvited         = "collab.invited"
	CollabDecided         = "collab.decided"
	IglooEmergencyStop    = "igloo.emergency_stop"
	IglooHostMaintenance  = "igloo.host_maintenance"
	SiteChanged           = "site.changed"
	SiteExpiring          = "site.expiring"
	SiteInspected         = "site.inspected"
	IglooAdmission        = "igloo.admission"
	IglooFinishAsked      = "igloo.finish_asked"
	CrossingPending       = "barrier.crossing_pending"
	CrossingDecided       = "barrier.crossing_decided"
	CommandsAsked         = "privacy.command_request"
	CommandsDecided       = "privacy.command_decision"
	BarrierAttempts       = "alert.barrier_attempts"
	BarrierReport         = "barrier.report"
	BarrierSuspended      = "barrier.suspended"
	DownloadPending       = "download.pending"
	DownloadDecided       = "download.decided"
	DownloadTaken         = "download.taken"
	GroupQuotaHigh        = "alert.group_quota"
	BudgetAlert           = "alert.budget"
	BudgetTopUpPending    = "budget.top_up_pending"
	BudgetTopUpDecided    = "budget.top_up_decided"
	IglooBudgetStopped    = "igloo.budget_stopped"
	IglooGPUSoon          = "igloo.gpu_soon"
	IglooGPUStopped       = "igloo.gpu_stopped"
	AddressPoolFull       = "alert.address_pool"
	IglooMisplaced        = "alert.igloo_misplaced"
	ArchiveFailed         = "alert.archive_failed"
	TrainingDue           = "training.due"
	TrainingOverdue       = "training.overdue"
	JobFinished           = "job.finished"
	JobFailed             = "job.failed"
	ProblemReported       = "problem_report.new"
	ProblemClosed         = "problem_report.closed"
	AlertRaised           = "alert.raised"
	AlertCritical         = "alert.critical"
	IglooAlert            = "igloo.alert"
)

// Kind describes one kind of notice for the mute settings.
type Kind struct {
	ID    string
	Label string
	// Critical notices arrive whatever is muted.
	Critical bool
}

// Kinds lists every kind, in the order the settings show them.
var Kinds = []Kind{
	{AccessRequestPending, "Access requests waiting for your decision", false},
	{AccessRequestDecided, "Decisions on your access requests", false},
	{DataRequestPending, "Data access requests waiting for your decision", false},
	{DataRequestDecided, "Decisions on your data access requests", false},
	{DataGrantChanged, "Data access an owner gives you or takes away", false},
	{DataAttachmentChanged, "Data that stops or starts working in your igloos", false},
	{ChangeRequestPending, "Changes waiting for your approval", false},
	{ChangeRequestDecided, "Decisions on the changes you proposed", false},
	{AccessReviewDue, "Access reviews waiting for your decisions", false},
	{RoleActivated, "Admin roles activated", false},
	{RoleExpiring, "Roles about to end", false},
	{GrantExpiring, "Temporary access about to end", false},
	{SecretExpiring, "Your personal secrets about to expire", false},
	{IglooReady, "A new igloo ready to open", false},
	{IglooError, "An igloo stopped with an error", false},
	{IglooRestored, "An igloo put back from a backup", false},
	{IglooTightened, "Igloo settings tightened after your access changed", false},
	{IglooRestartNeeded, "An igloo needs a restart to take new limits", false},
	{IglooExpiring, "An igloo about to reach its lifetime", false},
	{IglooTemplateBlocked, "An igloo built from a blocked template", false},
	{IglooUpdateAvailable, "A newer template version for an igloo", false},
	{IglooPatched, "Security updates installed in an igloo, or not", false},
	{IglooMoved, "A work folder copied to a new igloo, or not", false},
	{IglooCloneFailed, "A repository that could not be cloned", false},
	{IglooSetupFailed, "A repository's setup step that failed", false},
	{IglooPRClosed, "A pull request igloo stopped because its pull request closed", false},
	{IglooRuntimeFallback, "A repository pinning a language version that is not allowed", false},
	{IglooRuntimeBlocked, "A blocked language version in an igloo, and its switch", false},
	{IglooArchive, "A saved igloo about to move to the archive, or an archived one about to be deleted", false},
	{IglooIdleSoon, "An idle igloo about to be stopped", false},
	{IglooIdleStopped, "An igloo stopped for being idle", false},
	{IglooAdminMessage, "Messages from administrators about your igloos", false},
	{IglooDuplicated, "An administrator duplicating your igloo", true},
	{IglooExported, "An administrator exporting your work", true},
	{IglooTransfer, "Igloos offered or given to you, and what became of the ones you offered", false},
	{TeamTemplateApproval, "A team template waiting for your answer, as an owner of a group", false},
	{TeamTemplateDecided, "What became of a team template you made", false},
	{TeamTemplateBlocked, "A team template to make again, because the template below it was blocked or a scan found something", false},
	{IglooWorkspaceLogs, "An administrator reading your igloo's logs", true},
	{IglooSupportAccess, "An administrator looking into your igloo to help you", true},
	{IglooShared, "Someone sharing an igloo's files with you", false},
	{CollabInvited, "An invitation to work or watch in someone's igloo", false},
	{CollabDecided, "What became of an invitation of yours that needed approval", false},
	{IglooEmergencyStop, "An emergency stop of your igloos", true},
	{IglooHostMaintenance, "A running igloo about to restart on another server", true},
	{JobFinished, "A job of yours that finished", false},
	{JobFailed, "A job of yours that failed, was cancelled or did not run", false},
	{IglooAlert, "An anomaly rule that noticed something about your igloos", false},
	{SiteChanged, "A hosted site narrowed, suspended or taken offline", false},
	{SiteExpiring, "A hosted site about to end", false},
	{SiteInspected, "An administrator opening your hosted site", true},
	{IglooAdmission, "An igloo that waited too long for capacity", false},
	{IglooFinishAsked, "A team's owner asking you to finish in an igloo", false},
	{DownloadPending, "Download requests waiting for your decision", false},
	{DownloadDecided, "Decisions on your download requests", false},
	{DownloadTaken, "Files downloaded from your igloo", false},
	{CrossingPending, "Barrier crossings waiting for your decision", false},
	{CrossingDecided, "Decisions on your barrier crossings", false},
	{WhatsNew, "What is new after Iglu was upgraded", false},
	{ProblemReported, "Problems people report, when they make no ticket", false},
	{ProblemClosed, "What became of a problem you reported", false},
	{CommandsAsked, "Requests to export typed commands, waiting for your answer", false},
	{CommandsDecided, "Answers to your requests to export typed commands", false},
	{BarrierAttempts, "Someone information barriers keep stopping", false},
	{AlertRaised, "Alerts from anomaly rules", false},
	{AlertCritical, "Critical alerts from anomaly rules", true},
	{BarrierReport, "People on both sides of a barrier, and what a barrier cuts off that was shared before", false},
	{BarrierSuspended, "Something of yours a new information barrier keeps people from", false},
	{GroupQuotaHigh, "A team you look after using almost all of a pooled quota", false},
	{BudgetAlert, "A team's monthly budget passing one of its alert percentages", false},
	{BudgetTopUpPending, "Budget top-ups waiting for your decision", false},
	{BudgetTopUpDecided, "Decisions on the budget top-ups you asked for", false},
	{IglooBudgetStopped, "An igloo stopped because its team's budget is used up", false},
	{IglooGPUSoon, "An igloo that must give its GPU back soon", false},
	{IglooGPUStopped, "An igloo stopped to free its GPU", false},
	{TrainingDue, "Required training due to be taken again", false},
	{TrainingOverdue, "Your required training, or a team member's, overdue", false},
	{TemplateVulnerable, "A template version deprecated after a vulnerability scan", false},
	{AuditChainBroken, "A broken audit chain", true},
	{BreakGlassUsed, "The break-glass account switched on or used", true},
	{DeviceNew, "A new device opening Iglu at home", true},
	{HomeBackupFailed, "A daily backup of Iglu at home that failed", false},
	{CompanySignInChanged, "Another provider made the company sign-in", true},
	{DirectoryTrouble, "The identity provider sending nothing by SCIM, or its token about to expire", false},
	{DirectoryLeavers, "The firm's SCIM directory suspending many people at once, or one of the last admins", true},
	{ChangeApprovalAlert, "Unreviewed emergency changes, or too few approvers", true},
	{DriveUnavailable, "A network drive you own that stopped answering for 10 minutes", true},
	{AddressPoolFull, "No free addresses left for new igloos", false},
	{IglooMisplaced, "An igloo Proxmox restarted on a node Iglu would not have chosen", false},
	{ArchiveFailed, "An igloo that could not be archived, or an archive that could not be removed", false},
}

func kind(id string) (Kind, bool) {
	for _, k := range Kinds {
		if k.ID == id {
			return k, true
		}
	}
	return Kind{}, false
}

// Notice is what to tell people. Name people by name in Title or Body only
// when every recipient may know it.
type Notice struct {
	Kind  string
	Title string
	Body  string
	// Link is a path inside Iglu, such as /requests, or empty.
	Link string
	// Severity is info or warning; a critical kind is always critical.
	Severity string
	// Asks is the kind of request (ticketing.AccessRequest and so on) that the
	// notice asks its readers to decide, if any. Nobody hears of those that
	// only their ticket decides (spec §13.5).
	Asks string
}

// Notification is a notice as its recipient reads it.
type Notification struct {
	ID        string
	Kind      string
	Title     string
	Body      string
	Link      string
	Severity  string
	CreatedAt time.Time
	ReadAt    *time.Time
}

// Service stores and reads notices.
type Service struct {
	pool *store.DB
	// InTicket says whether only its ticket decides a kind of request; nil
	// without ticketing.
	InTicket func(ctx context.Context, kind string) (bool, error)
}

// New returns a Service.
func New(pool *pgxpool.Pool) *Service { return &Service{pool: store.Route(pool)} }

// ErrInvalid means a notice or a mute names something Iglu does not allow.
var ErrInvalid = errors.New("notify: invalid")

func uuids(ids []string) ([]pgtype.UUID, error) {
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		var u pgtype.UUID
		if err := u.Scan(id); err != nil {
			return nil, fmt.Errorf("%w: id %q", ErrInvalid, id)
		}
		out = append(out, u)
	}
	return out, nil
}

// Send gives n to each listed person who is active and has not muted its
// kind, and returns how many got it.
func (s *Service) Send(ctx context.Context, users []string, n Notice) (int, error) {
	if s.elsewhere(ctx, n) {
		return 0, nil
	}
	sent := 0
	// A transaction of its own, so that a notice that fails does not take the
	// change it is about with it (store.WithTx).
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		sent, err = send(ctx, store.New(tx), users, n)
		return err
	})
	return sent, err
}

// elsewhere says whether n asks for a decision that is made in a ticket.
func (s *Service) elsewhere(ctx context.Context, n Notice) bool {
	if n.Asks == "" || s.InTicket == nil {
		return false
	}
	in, err := s.InTicket(ctx, n.Asks)
	if err != nil { // better one notice too many
		slog.WarnContext(ctx, "it is not known where a request is decided", "event", "notify.ticketing_failed", "kind", n.Asks, "error", err.Error())
	}
	return in
}

// SendOnce sends n unless a notice with the same key was sent before, and
// says whether it sent it. The key and the notices are written together, so
// two instances running the same timed pass send it once.
func (s *Service) SendOnce(ctx context.Context, key string, users []string, n Notice) (bool, error) {
	if s.elsewhere(ctx, n) {
		return false, nil
	}
	sent := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		claimed, err := q.ClaimReminder(ctx, key)
		if err != nil || claimed == 0 {
			return err
		}
		sent = true
		_, err = send(ctx, q, users, n)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("notify: send once %s: %w", key, err)
	}
	return sent, nil
}

func send(ctx context.Context, q *store.Queries, users []string, n Notice) (int, error) {
	k, ok := kind(n.Kind)
	switch {
	case !ok:
		return 0, fmt.Errorf("%w: unknown kind %q", ErrInvalid, n.Kind)
	case n.Title == "":
		return 0, fmt.Errorf("%w: no title", ErrInvalid)
	case n.Link != "" && (len(n.Link) < 2 || n.Link[0] != '/' || n.Link[1] == '/'): // as the table checks it
		return 0, fmt.Errorf("%w: link %q is not a page of Iglu", ErrInvalid, n.Link)
	}
	severity := n.Severity
	if k.Critical {
		severity = "critical"
	} else if severity != "warning" {
		severity = "info"
	}
	ids, err := uuids(users)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	sent, err := q.InsertNotifications(ctx, store.InsertNotificationsParams{
		Kind: n.Kind, Title: cut(n.Title, 200), Body: cut(n.Body, 2000), Link: n.Link, Severity: severity, UserIds: ids,
	})
	if err != nil {
		return 0, fmt.Errorf("notify: send %s: %w", n.Kind, err)
	}
	return int(sent), nil
}

// cut shortens text to limit characters, the most the notifications table
// takes: senders build notices from what people typed, and one refused row
// would lose the notice for everyone.
func cut(text string, limit int) string {
	if r := []rune(text); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return text
}

// List returns up to limit of a person's notices, newest first, older than
// the notice before ("" for the newest).
func (s *Service) List(ctx context.Context, user, before string, limit int) ([]Notification, error) {
	ids, err := uuids([]string{user})
	if err != nil {
		return nil, err
	}
	var cursor pgtype.UUID
	if before != "" {
		if err := cursor.Scan(before); err != nil {
			return nil, fmt.Errorf("%w: cursor %q", ErrInvalid, before)
		}
	}
	rows, err := store.New(s.pool).NotificationsOf(ctx, store.NotificationsOfParams{UserID: ids[0], Before: cursor, MaxRows: int32(min(max(limit, 1), 200))}) // #nosec G115 -- clamped to 1..200
	if err != nil {
		return nil, fmt.Errorf("notify: list: %w", err)
	}
	out := make([]Notification, 0, len(rows))
	for _, r := range rows {
		n := Notification{ID: r.ID.String(), Kind: r.Kind, Title: r.Title, Body: r.Body, Link: r.Link, Severity: r.Severity, CreatedAt: r.CreatedAt.Time}
		if r.ReadAt.Valid {
			n.ReadAt = &r.ReadAt.Time
		}
		out = append(out, n)
	}
	return out, nil
}

// Unread counts a person's unread notices.
func (s *Service) Unread(ctx context.Context, user string) (int, error) {
	ids, err := uuids([]string{user})
	if err != nil {
		return 0, err
	}
	n, err := store.New(s.pool).UnreadNotifications(ctx, ids[0])
	if err != nil {
		return 0, fmt.Errorf("notify: unread: %w", err)
	}
	return int(n), nil
}

// MarkRead marks the listed notices of a person read, or all of them when
// none are listed, and returns how many changed.
func (s *Service) MarkRead(ctx context.Context, user string, notices []string) (int, error) {
	owner, err := uuids([]string{user})
	if err != nil {
		return 0, err
	}
	ids, err := uuids(notices)
	if err != nil {
		return 0, err
	}
	n, err := store.New(s.pool).MarkNotificationsRead(ctx, store.MarkNotificationsReadParams{UserID: owner[0], Ids: ids})
	if err != nil {
		return 0, fmt.Errorf("notify: mark read: %w", err)
	}
	return int(n), nil
}

// Mutes lists the kinds a person has muted.
func (s *Service) Mutes(ctx context.Context, user string) ([]string, error) {
	ids, err := uuids([]string{user})
	if err != nil {
		return nil, err
	}
	kinds, err := store.New(s.pool).NotificationMutes(ctx, ids[0])
	if err != nil {
		return nil, fmt.Errorf("notify: mutes: %w", err)
	}
	return kinds, nil
}

// SetMute mutes or unmutes a kind for a person. Critical kinds cannot be muted.
func (s *Service) SetMute(ctx context.Context, user, id string, muted bool) error {
	k, ok := kind(id)
	if !ok || k.Critical {
		return fmt.Errorf("%w: kind %q cannot be muted", ErrInvalid, id)
	}
	ids, err := uuids([]string{user})
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	if muted {
		err = q.MuteNotifications(ctx, store.MuteNotificationsParams{UserID: ids[0], Kind: id})
	} else {
		err = q.UnmuteNotifications(ctx, store.UnmuteNotificationsParams{UserID: ids[0], Kind: id})
	}
	if err != nil {
		return fmt.Errorf("notify: mute: %w", err)
	}
	return nil
}

// OwnersOfGroupsOf lists the active owners of a person's groups, apart from
// them: who decides their access requests first (spec §5.5).
func (s *Service) OwnersOfGroupsOf(ctx context.Context, user string) ([]string, error) {
	ids, err := uuids([]string{user})
	if err != nil {
		return nil, err
	}
	rows, err := store.New(s.pool).OwnersOfGroupsOf(ctx, ids[0])
	if err != nil {
		return nil, fmt.Errorf("notify: owners: %w", err)
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.String())
	}
	return out, nil
}
