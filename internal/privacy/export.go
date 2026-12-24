package privacy

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Export is a subject access bundle (spec §21.1): the person's records in
// Iglu's tables and the audit events where they acted or were the target.
type Export struct {
	GeneratedAt time.Time                  `json:"generated_at"`
	Subject     string                     `json:"subject"`
	Sections    map[string]json.RawMessage `json:"sections"`
	AuditEvents []AuditEvent               `json:"audit_events"`
	// NotIncluded says what the bundle leaves out, and why.
	NotIncluded map[string]string `json:"not_included"`

	files map[string]string // more files of the zip: where each one's content is, by name
}

// AuditEvent is an audit event as the bundle shows it.
type AuditEvent struct {
	ID         int64           `json:"id"`
	TS         time.Time       `json:"ts"`
	Actor      string          `json:"actor"`
	Action     string          `json:"action"`
	TargetType string          `json:"target_type,omitempty"`
	TargetID   string          `json:"target_id,omitempty"`
	Outcome    string          `json:"outcome"`
	IP         string          `json:"ip,omitempty"`
	UserAgent  string          `json:"user_agent,omitempty"`
	Details    json.RawMessage `json:"details,omitempty"`
}

// sectionOrder is the order the summary shows the sections in.
var sectionOrder = []string{"profile", "identities", "directory_records", "groups", "groups_owned", "projects", "roles", "role_activations", "overrides", "access_grants", "invitation",
	"sessions", "cli_sign_ins", "ssh_keys", "tunnels", "editor_settings", "dotfiles", "igloos", "shares", "collaborations", "support_access", "transfer_offers", "igloo_exports", "team_templates", "template_requests", "template_decisions", "saved_configurations", "jobs", "job_runs", "downloads", "download_decisions", "tickets", "problem_reports", "tutorials", "training_due", "onboarding", "search",
	"access_requests", "change_requests", "barrier_crossings", "access_reviews", "data_access_requests", "data_access_grants",
	"personal_secrets", "data_sign_ins", "data_credentials_issued", "azure_devops_link", "sign_in_test", "ai_policy_acknowledgements",
	CommandEvents, SessionRecordings, Alerts, "sign_in_places", "usage", "metered", "connection_log", "data_usage", "notifications", "muted_notifications", "hosted_sites", "sites_visited"}

// ErrNoPerson is returned for a user ID with no account.
var ErrNoPerson = fmt.Errorf("privacy: no such person")

// Collect gathers a person's bundle. self is a person's own download from My
// data, which never holds command logs or session recordings; an officer's
// export holds them only once a command auditor co-approves.
//
// shortcut: the bundle is built in memory; stream the audit events into the
// zip if one person's trail outgrows a request's memory.
func (s *Service) Collect(ctx context.Context, userID string, self bool) (Export, error) {
	var id pgtype.UUID
	if id.Scan(userID) != nil {
		return Export{}, ErrNoPerson
	}
	raw, err := store.New(s.pool).PersonalData(ctx, id)
	if err != nil {
		return Export{}, fmt.Errorf("privacy: collect: %w", err)
	}
	x := Export{GeneratedAt: time.Now().UTC(), Subject: userID, AuditEvents: []AuditEvent{}}
	if err := json.Unmarshal(raw, &x.Sections); err != nil {
		return Export{}, fmt.Errorf("privacy: collect: %w", err)
	}
	if string(x.Sections["profile"]) == "null" {
		return Export{}, ErrNoPerson
	}
	seen := map[int64]bool{}
	add := func(e audit.Entry) error {
		// The reason of a read may name an investigation the person must not learn of.
		if self && e.ActorUserID != userID && (strings.HasPrefix(e.Action, "command_audit.") || strings.HasPrefix(e.Action, "session_recording.")) {
			return nil
		}
		if !seen[e.ID] {
			seen[e.ID] = true
			x.AuditEvents = append(x.AuditEvents, AuditEvent{ID: e.ID, TS: e.TS, Actor: e.ActorName, Action: e.Action,
				TargetType: e.TargetType, TargetID: e.TargetID, Outcome: e.Outcome, IP: e.IP, UserAgent: e.UserAgent, Details: e.Details})
		}
		return nil
	}
	for _, f := range []audit.Filter{{Actor: userID}, {TargetType: "user", TargetID: userID}} {
		if err := s.log.Each(ctx, f, add); err != nil {
			return Export{}, fmt.Errorf("privacy: collect audit events: %w", err)
		}
	}
	sort.Slice(x.AuditEvents, func(i, j int) bool { return x.AuditEvents[i].ID < x.AuditEvents[j].ID })
	x.NotIncluded = map[string]string{
		CommandEvents:     "Included only with a command auditor's co-approval.",
		SessionRecordings: "Included only with a command auditor's co-approval.",
		"open_alerts":     "An alert about the person that is still open is not listed, nor are the notes on closed ones. The security team has both.",
		// A download of the files is subject to the person's file_download.
		"editor_settings_files": "The text of synced editor settings may hold tokens. The person sees it on Profile, under Editor settings.",
	}
	if self {
		x.NotIncluded[CommandEvents] = "Command logs are never part of your own download."
		x.NotIncluded[SessionRecordings] = "Session recordings are never part of your own download."
		x.NotIncluded["command_audit"] = "If a command auditor read your commands or played a recording of your desktop, that is not listed here. Ask your privacy officer."
	}
	return x, nil
}

// IncludeCommands adds what the person typed in igloos, which a command
// auditor agreed to. leftOut names what did not fit, if anything.
func (x *Export) IncludeCommands(commands json.RawMessage, leftOut string) {
	x.Sections[CommandEvents] = commands
	delete(x.NotIncluded, CommandEvents)
	if leftOut != "" {
		x.NotIncluded[CommandEvents] = leftOut
	}
}

// IncludeRecordings adds the person's recorded desktops, which a command
// auditor agreed to: the list, and the recordings themselves as files of the
// zip. leftOut names what is not there, if anything.
func (x *Export) IncludeRecordings(sessions json.RawMessage, files map[string]string, leftOut string) {
	x.Sections[SessionRecordings], x.files = sessions, files
	delete(x.NotIncluded, SessionRecordings)
	if leftOut != "" {
		x.NotIncluded[SessionRecordings] = leftOut
	}
}

// WriteZip writes the bundle as export.json and a readable summary.html, with
// the files that belong to it.
func WriteZip(w io.Writer, x Export) error {
	z := zip.NewWriter(w)
	f, err := z.Create("export.json")
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(x); err != nil {
		return err
	}
	if f, err = z.Create("summary.html"); err != nil {
		return err
	}
	if err := Summary(f, x); err != nil {
		return err
	}
	for name, path := range x.files {
		if err := addFile(z, name, path); err != nil {
			return err
		}
	}
	return z.Close()
}

func addFile(z *zip.Writer, name, path string) error {
	from, err := os.Open(path) //nolint:gosec // G304: a recording Iglu made
	if err != nil {
		return err
	}
	defer func() { _ = from.Close() }()
	to, err := z.Create(name)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, from)
	return err
}

// grid is one section as rows of cells under its columns.
type grid struct {
	Name    string
	Columns []string
	Rows    [][]string
}

// tableOf lays out a section: an object is one row, an array of objects
// one row each, an array of plain values one column.
func tableOf(name string, raw json.RawMessage) grid {
	t := grid{Name: name}
	var rows []map[string]any
	var one map[string]any
	var plain []any
	switch {
	case json.Unmarshal(raw, &one) == nil && one != nil:
		rows = []map[string]any{one}
	case json.Unmarshal(raw, &rows) == nil:
	case json.Unmarshal(raw, &plain) == nil:
		t.Columns = []string{"value"}
		for _, v := range plain {
			t.Rows = append(t.Rows, []string{cell(v)})
		}
		return t
	}
	cols := map[string]bool{}
	for _, r := range rows {
		for k := range r {
			cols[k] = true
		}
	}
	for k := range cols {
		t.Columns = append(t.Columns, k)
	}
	sort.Strings(t.Columns)
	for _, r := range rows {
		line := make([]string, len(t.Columns))
		for i, c := range t.Columns {
			line[i] = cell(r[c])
		}
		t.Rows = append(t.Rows, line)
	}
	return t
}

func cell(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

var summary = template.Must(template.New("summary").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Personal data held by Iglu</title>
<style>body{font:14px/1.5 system-ui,sans-serif;margin:2rem;color:#0b1b33}table{border-collapse:collapse;margin:0 0 1.5rem}
th,td{border:1px solid #c9d6e3;padding:.25rem .5rem;text-align:left;vertical-align:top}th{background:#eef4fa}h2{margin-top:2rem}</style></head>
<body><h1>Personal data held by Iglu</h1>
<p>Person {{.Subject}}, generated {{.GeneratedAt.Format "2006-01-02 15:04 UTC"}}. The file export.json beside this one holds the same data in full.</p>
{{range .Tables}}<h2>{{.Name}}</h2>{{if .Rows}}<table><tr>{{range .Columns}}<th>{{.}}</th>{{end}}</tr>
{{range .Rows}}<tr>{{range .}}<td>{{.}}</td>{{end}}</tr>
{{end}}</table>{{else}}<p>None.</p>{{end}}
{{end}}<h2>Not included</h2><ul>{{range $k, $v := .NotIncluded}}<li><b>{{$k}}</b>: {{$v}}</li>{{end}}</ul>
</body></html>
`))

// Summary writes the readable HTML summary of the bundle.
func Summary(w io.Writer, x Export) error {
	var tables []grid
	for _, name := range sectionOrder {
		if raw, ok := x.Sections[name]; ok {
			tables = append(tables, tableOf(name, raw))
		}
	}
	events, err := json.Marshal(x.AuditEvents)
	if err != nil {
		return err
	}
	tables = append(tables, tableOf("audit_events", events))
	return summary.Execute(w, map[string]any{"Subject": x.Subject, "GeneratedAt": x.GeneratedAt, "Tables": tables, "NotIncluded": x.NotIncluded})
}
