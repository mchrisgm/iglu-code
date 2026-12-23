package privacy

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/registry"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// RetentionKeys are the settings that say how long each type is kept, in
// the order My data and the inventory list them.
var RetentionKeys = []struct{ Type, Key string }{
	{AuditLog, "privacy.retention_audit_days"},
	{CommandEvents, "privacy.retention_command_events_days"},
	{Alerts, "privacy.retention_alerts_days"},
	{SessionRecordings, "privacy.retention_recordings_days"},
	{EdgeLogs, "privacy.retention_edge_logs_days"},
	{PlatformLogs, "privacy.retention_platform_logs_days"},
	{Notifications, "privacy.retention_notifications_days"},
	{JobRuns, "jobs.log_retention_days"},
	{Usage, "privacy.retention_usage_months"},
	{Downloads, "privacy.retention_downloads_days"},
	{InactiveViewers, "privacy.retention_inactive_viewers_days"},
	{SuspendedUsers, "privacy.pseudonymise_delay_days"},
}

// Period is one retention period as people read it.
type Period struct {
	Type  string `json:"type"`
	Key   string `json:"key"`
	Label string `json:"label"`
	Value int    `json:"value"`
	Unit  string `json:"unit"`
}

// Monitoring is what applies to one of a person's igloos (spec §21.1).
type Monitoring struct {
	IglooID          string `json:"igloo_id"`
	Name             string `json:"name"`
	CommandAudit     string `json:"command_audit"`
	SessionRecording string `json:"session_recording"`
	// LogReads is how often an admin opened its workspace logs, without
	// security investigations.
	LogReads int64 `json:"log_reads"`
}

// Location is where one store of personal data lives.
type Location struct {
	Store    string `json:"store"`
	Location string `json:"location"`
}

// MyData is what a person's My data page shows them.
type MyData struct {
	// Holds counts the records of each kind Iglu holds about them.
	Holds     map[string]int `json:"holds"`
	Igloos    []Monitoring   `json:"igloos"`
	Retention []Period       `json:"retention"`
	Locations []Location     `json:"locations"`
	NoticeURL string         `json:"notice_url"`
}

// Periods reads every retention period.
func (s *Service) Periods() ([]Period, error) {
	out := make([]Period, 0, len(RetentionKeys))
	for _, r := range RetentionKeys {
		d, _ := registry.Lookup(r.Key)
		n, err := s.setting(r.Key)
		if err != nil {
			return nil, err
		}
		out = append(out, Period{Type: r.Type, Key: r.Key, Label: d.Label, Value: n, Unit: d.Unit})
	}
	return out, nil
}

// MyData gathers a person's My data page.
func (s *Service) MyData(ctx context.Context, userID string) (MyData, error) {
	x, err := s.Collect(ctx, userID, true)
	if err != nil {
		return MyData{}, err
	}
	out := MyData{Holds: map[string]int{"audit_events": len(x.AuditEvents)}, Igloos: []Monitoring{}, Locations: []Location{}}
	for name, raw := range x.Sections {
		var list []json.RawMessage
		if json.Unmarshal(raw, &list) == nil {
			out.Holds[name] = len(list)
		} else {
			out.Holds[name] = 1
		}
	}
	var id pgtype.UUID
	_ = id.Scan(userID) // Collect checked it
	rows, err := store.New(s.pool).MyIglooMonitoring(ctx, id)
	if err != nil {
		return MyData{}, fmt.Errorf("privacy: monitoring: %w", err)
	}
	for _, r := range rows {
		out.Igloos = append(out.Igloos, Monitoring{IglooID: r.ID.String(), Name: r.Name, CommandAudit: r.CommandAudit, SessionRecording: r.SessionRecording, LogReads: r.LogReads})
	}
	if out.Retention, err = s.Periods(); err != nil {
		return MyData{}, err
	}
	if err := s.Settings.Decode("privacy.data_locations", &out.Locations); err != nil {
		return MyData{}, fmt.Errorf("privacy: data locations: %w", err)
	}
	if err := s.Settings.Decode("privacy.notice_url", &out.NoticeURL); err != nil {
		return MyData{}, fmt.Errorf("privacy: notice: %w", err)
	}
	return out, nil
}
