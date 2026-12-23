package privacy

import (
	"context"
	"testing"

	"github.com/mchrisgm/iglu-code/internal/audit"
)

func TestMyDataShowsHoldingsMonitoringAndRetention(t *testing.T) {
	pool, log := privacyDB(t)
	ctx := context.Background()
	ana := row(t, pool, `INSERT INTO users (display_name) VALUES ('Ana') RETURNING id::text`)
	igloo := row(t, pool, `INSERT INTO igloos (owner_id, name, status, settings_json) VALUES ($1, 'work', 'stopped', '{"audit.command_audit":"commands"}') RETURNING id::text`, ana)
	row(t, pool, `INSERT INTO notifications (user_id, kind, title) VALUES ($1, 'x.y', 'a'), ($1, 'x.y', 'b') RETURNING id::text`, ana)
	for _, investigation := range []string{"false", "true"} {
		if err := log.Write(ctx, audit.Event{Action: "workspace_logs.open", TargetType: "igloo", TargetID: igloo, Outcome: audit.Success,
			Details: map[string]any{"security_investigation": investigation == "true"}}); err != nil {
			t.Fatal(err)
		}
	}
	svc := New(pool, log, defaults{"privacy.notice_url": "https://firm.example/privacy",
		"privacy.data_locations": []map[string]string{{"store": "Database", "location": "PostgreSQL on db1, London"}}})
	got, err := svc.MyData(ctx, ana)
	if err != nil {
		t.Fatal(err)
	}
	if got.Holds["notifications"] != 2 || got.Holds["profile"] != 1 || got.Holds["igloos"] != 1 {
		t.Errorf("holds = %v", got.Holds)
	}
	if len(got.Igloos) != 1 || got.Igloos[0].IglooID != igloo || got.Igloos[0].CommandAudit != "commands" || got.Igloos[0].SessionRecording != "off" {
		t.Errorf("igloos = %+v", got.Igloos)
	}
	if got.Igloos[0].LogReads != 1 {
		t.Errorf("log reads = %d, want 1: an investigation is not told to the owner (§19.5)", got.Igloos[0].LogReads)
	}
	if len(got.Retention) != len(RetentionKeys) || got.Retention[0].Value != 2555 || got.Retention[0].Label == "" {
		t.Errorf("retention = %+v", got.Retention)
	}
	if got.NoticeURL != "https://firm.example/privacy" || len(got.Locations) != 1 || got.Locations[0].Store != "Database" {
		t.Errorf("notice %q, locations %+v", got.NoticeURL, got.Locations)
	}
}
