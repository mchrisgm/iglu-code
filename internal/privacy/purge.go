// Package privacy is Iglu's privacy and records tooling (spec §21.1): the
// nightly retention purge, subject access exports and erasure.
package privacy

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The data types Privacy & records sets a retention period for, as the
// purge report names them.
const (
	AuditLog          = "audit_log"
	CommandEvents     = "command_events"
	Alerts            = "alerts"
	SessionRecordings = "session_recordings"
	EdgeLogs          = "egress_edge_logs"
	PlatformLogs      = "platform_logs"
	Notifications     = "notifications"
	JobRuns           = "job_runs"
	Usage             = "usage_hourly"
	Downloads         = "download_ticket_metadata"
	InactiveViewers   = "inactive_viewers"
	SuspendedUsers    = "suspended_users"
)

const (
	batchSize = 5000
	// maxBatches bounds one type's share of a night; the rest waits for the
	// next night.
	maxBatches = 200
)

// Settings reads the retention settings at each run.
type Settings interface {
	Decode(key string, into any) error
}

// Service is the privacy tooling: the nightly retention purge, exports
// and erasure.
type Service struct {
	pool     *store.DB
	log      *audit.Log
	Settings Settings
	// AuditArchive is the folder purged audit events are archived to; with
	// none, audit events are kept.
	AuditArchive string
	// DeleteIgloo starts deleting an igloo, for an erasure; nil deletes none.
	DeleteIgloo func(ctx context.Context, id string, by audit.Event) error
	// Unstage deletes a download request's staged files, before an erased
	// person's requests go; nil leaves files for the downloads sweep to miss.
	Unstage func(ctx context.Context, requestID string) error
	// Staging is the download staging store, where exports wait to be
	// downloaded; empty refuses them.
	Staging string
	// AIHosts are the names and wildcard suffixes of the AI services, which
	// old egress counts keep for the AI usage report; nil keeps none.
	AIHosts func(context.Context) (hosts, suffixes []string, err error)
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// New returns a Service on pool that audits to log.
func New(pool *pgxpool.Pool, log *audit.Log, settings Settings) *Service {
	return &Service{pool: store.Route(pool), log: log, Settings: settings}
}

// Report is what one night's purge did: rows deleted or people
// pseudonymised per type, and why a type was left alone.
type Report struct {
	Day     string            `json:"day"`
	Counts  map[string]int64  `json:"counts"`
	Skipped map[string]string `json:"skipped,omitempty"`
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) setting(key string) (int, error) {
	var n int
	if err := s.Settings.Decode(key, &n); err != nil {
		return 0, fmt.Errorf("privacy: %s: %w", key, err)
	}
	return n, nil
}

// Nightly runs the purge once a day, from privacy.purge_hour (UTC); call it
// every few minutes. The instance that claims the day runs it.
func (s *Service) Nightly(ctx context.Context) error {
	hour, err := s.setting("privacy.purge_hour")
	if err != nil {
		return err
	}
	now := s.now().UTC()
	if now.Hour() < hour {
		return nil
	}
	day := pgtype.Date{Time: time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC), Valid: true}
	q := store.New(s.pool)
	claimed, err := q.ClaimPurgeRun(ctx, store.ClaimPurgeRunParams{Day: day, Now: pgtype.Timestamptz{Time: now, Valid: true}})
	if err != nil || claimed == 0 {
		return err
	}
	r, err := s.Run(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return q.FinishPurgeRun(ctx, store.FinishPurgeRunParams{Day: day, Now: pgtype.Timestamptz{Time: s.now(), Valid: true}, ReportJson: body})
}

// table is one purge query: it deletes up to max rows older than before.
type table func(ctx context.Context, q *store.Queries, before pgtype.Timestamptz, max int32) (int64, error)

// Run purges every type now and writes the report to the audit log
// (privacy.purge). A type that fails is reported and the rest still run.
func (s *Service) Run(ctx context.Context) (Report, error) {
	now := s.now().UTC()
	r := Report{Day: now.Format(time.DateOnly), Counts: map[string]int64{}, Skipped: map[string]string{}}
	q := store.New(s.pool)
	days := func(key string) (pgtype.Timestamptz, error) {
		n, err := s.setting(key)
		return pgtype.Timestamptz{Time: now.AddDate(0, 0, -n), Valid: true}, err
	}
	months, err := s.setting("privacy.retention_usage_months")
	if err != nil {
		return r, err
	}
	usageBefore := pgtype.Timestamptz{Time: now.AddDate(0, -months, 0), Valid: true}
	edge, err := days("privacy.retention_edge_logs_days")
	if err != nil {
		return r, err
	}
	platform, err := days("privacy.retention_platform_logs_days")
	if err != nil {
		return r, err
	}
	notices, err := days("privacy.retention_notifications_days")
	if err != nil {
		return r, err
	}
	downloads, err := days("privacy.retention_downloads_days")
	if err != nil {
		return r, err
	}
	commands, err := days("privacy.retention_command_events_days")
	if err != nil {
		return r, err
	}
	recordings, err := days("privacy.retention_recordings_days")
	if err != nil {
		return r, err
	}
	alerts, err := days("privacy.retention_alerts_days")
	if err != nil {
		return r, err
	}
	for _, job := range []struct {
		kind   string
		before pgtype.Timestamptz
		tables []table
	}{
		{CommandEvents, commands, []table{
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeCommandEvents(ctx, store.PurgeCommandEventsParams{Before: b, MaxRows: m})
			},
		}},
		{SessionRecordings, recordings, []table{ // their files follow within a minute (desktop.Tend)
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeDesktopSessions(ctx, store.PurgeDesktopSessionsParams{Before: b, MaxRows: m})
			},
		}},
		{Alerts, alerts, []table{
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeAlerts(ctx, store.PurgeAlertsParams{Before: b, MaxRows: m})
			},
		}},
		{EdgeLogs, edge, []table{
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeSiteHours(ctx, store.PurgeSiteHoursParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeSiteViewers(ctx, store.PurgeSiteViewersParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeEgressDecisions(ctx, store.PurgeEgressDecisionsParams{Before: b, MaxRows: m})
			},
			s.rollUpEgress,
		}},
		{PlatformLogs, platform, []table{
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgePlatformLogs(ctx, store.PurgePlatformLogsParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeProblemDiagnostics(ctx, store.PurgeProblemDiagnosticsParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, _ pgtype.Timestamptz, _ int32) (int64, error) {
				return q.PurgeProblemDrafts(ctx)
			},
		}},
		{Notifications, notices, []table{
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeNotifications(ctx, store.PurgeNotificationsParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeReminders(ctx, store.PurgeRemindersParams{Before: b, MaxRows: m})
			},
		}},
		{Downloads, downloads, []table{
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeDownloadRequests(ctx, store.PurgeDownloadRequestsParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeProblemReports(ctx, store.PurgeProblemReportsParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeTicketLinks(ctx, store.PurgeTicketLinksParams{Before: b, MaxRows: m})
			},
		}},
		{Usage, usageBefore, []table{
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeEgressUsageHours(ctx, store.PurgeEgressUsageHoursParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeDataUsage(ctx, store.PurgeDataUsageParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeUsageHourly(ctx, store.PurgeUsageHourlyParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeDataIssues(ctx, store.PurgeDataIssuesParams{Before: b, MaxRows: m})
			},
			func(ctx context.Context, q *store.Queries, b pgtype.Timestamptz, m int32) (int64, error) {
				return q.PurgeTunnels(ctx, store.PurgeTunnelsParams{Before: b, MaxRows: m})
			},
		}},
	} {
		for _, t := range job.tables {
			n, err := batches(ctx, q, t, job.before)
			r.Counts[job.kind] += n
			if err != nil {
				r.Skipped[job.kind] = "failed"
				slog.ErrorContext(ctx, "privacy purge failed", "event", "privacy.purge_failed", "type", job.kind, "error", err.Error())
				break
			}
		}
	}
	if err := s.people(ctx, now, &r); err != nil {
		return r, err
	}
	if err := s.auditEvents(ctx, &r); err != nil {
		return r, err
	}
	if len(r.Skipped) == 0 {
		r.Skipped = nil
	}
	details := map[string]any{"counts": r.Counts}
	if r.Skipped != nil {
		details["skipped"] = r.Skipped
	}
	if err := s.log.Write(ctx, audit.Event{Action: "privacy.purge", TargetType: "privacy", TargetID: r.Day, Outcome: audit.Success, Details: details}); err != nil {
		return r, fmt.Errorf("privacy: audit the purge report: %w", err)
	}
	return r, nil
}

// rollUpEgress replaces old per-minute counts of where igloos connected with
// hourly ones that name only AI services.
func (s *Service) rollUpEgress(ctx context.Context, q *store.Queries, before pgtype.Timestamptz, most int32) (int64, error) {
	p := store.RollUpEgressUsageParams{Before: before, MaxRows: most, Hosts: []string{}, Suffixes: []string{}}
	if s.AIHosts != nil {
		var err error
		if p.Hosts, p.Suffixes, err = s.AIHosts(ctx); err != nil {
			return 0, err
		}
	}
	return q.RollUpEgressUsage(ctx, p)
}

func batches(ctx context.Context, q *store.Queries, t table, before pgtype.Timestamptz) (int64, error) {
	var total int64
	for range maxBatches {
		n, err := t(ctx, q, before, batchSize)
		total += n
		if err != nil || n < batchSize {
			return total, err
		}
	}
	return total, nil
}

// people deletes viewer accounts unused for privacy.retention_inactive_viewers_days
// and suspended people past identity.suspended_delete_days plus
// privacy.pseudonymise_delay_days, destroying their data keys. Whoever an
// erasure would refuse stays, for the same reasons, until those are settled.
func (s *Service) people(ctx context.Context, now time.Time, r *Report) error {
	inactive, err := s.setting("privacy.retention_inactive_viewers_days")
	if err != nil {
		return err
	}
	suspended, err := s.setting("identity.suspended_delete_days")
	if err != nil {
		return err
	}
	delay, err := s.setting("privacy.pseudonymise_delay_days")
	if err != nil {
		return err
	}
	q := store.New(s.pool)
	r.Counts[InactiveViewers], r.Counts[SuspendedUsers] = 0, 0
	for range maxBatches {
		due, err := q.ExpiredPeople(ctx, store.ExpiredPeopleParams{
			InactiveBefore:  pgtype.Timestamptz{Time: now.AddDate(0, 0, -inactive), Valid: true},
			SuspendedBefore: pgtype.Timestamptz{Time: now.AddDate(0, 0, -suspended-delay), Valid: true},
			MaxRows:         batchSize,
		})
		if err != nil {
			return fmt.Errorf("privacy: expired people: %w", err)
		}
		erased := 0
		for _, person := range due {
			held, err := s.Blockers(ctx, person.ID.String())
			if err != nil {
				return err
			}
			if len(held) > 0 {
				slog.InfoContext(ctx, "an expired account is kept", "event", "privacy.person_kept", "user_id", person.ID.String(), "reason", held[0].Code)
				continue
			}
			if err := s.unstage(ctx, person.ID); err != nil {
				return err
			}
			if err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return ErasePerson(ctx, store.New(tx), person.ID) }); err != nil {
				slog.WarnContext(ctx, "an expired account could not be deleted", "event", "privacy.person_kept", "user_id", person.ID.String(), "error", err.Error())
				continue
			}
			erased++
			if person.Suspended {
				r.Counts[SuspendedUsers]++
			} else {
				r.Counts[InactiveViewers]++
			}
		}
		if len(due) < batchSize || erased == 0 {
			return nil
		}
	}
	return nil
}

// unstage deletes the staged files of a person's download requests, which
// erasing the person deletes (D-507).
func (s *Service) unstage(ctx context.Context, id pgtype.UUID) error {
	if s.Unstage == nil {
		return nil
	}
	staged, err := store.New(s.pool).StagedDownloadsOf(ctx, id)
	if err != nil {
		return fmt.Errorf("privacy: staged downloads: %w", err)
	}
	for _, r := range staged {
		if err := s.Unstage(ctx, r.String()); err != nil {
			return fmt.Errorf("privacy: unstage download: %w", err)
		}
	}
	return nil
}

// ErasePerson deletes a person's account in q's transaction. Their
// identities, sessions, memberships, notifications and data key go with it
// (the data key is what crypto-shreds their audit entries, which then show a
// former user); role assignments, which name them by text, and the invitation
// they came in with are deleted here.
func ErasePerson(ctx context.Context, q *store.Queries, id pgtype.UUID) error {
	if err := q.DeletePersonRoleAssignments(ctx, id.String()); err != nil {
		return err
	}
	if err := q.DeletePersonInvitations(ctx, id); err != nil {
		return err
	}
	if err := q.DeletePersonDirectoryRecord(ctx, store.DeletePersonDirectoryRecordParams{UserID: id}); err != nil {
		return err
	}
	n, err := q.DeletePerson(ctx, id)
	if err == nil && n == 0 {
		err = pgx.ErrNoRows
	}
	return err
}

// auditEvents archives and deletes audit events past
// privacy.retention_audit_days, but only from a whole chain: a broken one is
// evidence and stays as it is.
func (s *Service) auditEvents(ctx context.Context, r *Report) error {
	if s.AuditArchive == "" {
		r.Skipped[AuditLog] = "no archive folder (AUDIT_ARCHIVE_DIR)"
		return nil
	}
	days, err := s.setting("privacy.retention_audit_days")
	if err != nil {
		return err
	}
	v, err := s.log.Verify(ctx)
	if err != nil {
		return fmt.Errorf("privacy: verify the audit chain: %w", err)
	}
	if v.BrokenAt != 0 {
		r.Skipped[AuditLog] = "the audit chain is broken"
		return nil
	}
	n, err := s.log.Purge(ctx, days, s.AuditArchive)
	if err != nil {
		return fmt.Errorf("privacy: purge audit events: %w", err)
	}
	r.Counts[AuditLog] = int64(n)
	return nil
}

// Run is one night's purge as Admin → Privacy shows it.
type Run struct {
	Day        time.Time
	StartedAt  time.Time
	FinishedAt *time.Time
	Report     json.RawMessage
}

// Runs lists the last 30 nights' purges, newest first.
func (s *Service) Runs(ctx context.Context) ([]Run, error) {
	rows, err := store.New(s.pool).LatestPurgeRuns(ctx, 30)
	if err != nil {
		return nil, fmt.Errorf("privacy: purge runs: %w", err)
	}
	out := make([]Run, len(rows))
	for i, r := range rows {
		out[i] = Run{Day: r.Day.Time, StartedAt: r.StartedAt.Time, Report: r.ReportJson}
		if r.FinishedAt.Valid {
			out[i].FinishedAt = &r.FinishedAt.Time
		}
	}
	return out, nil
}
