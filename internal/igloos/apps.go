package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/audit"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// Apps are the workspace apps, in the order the spec lists them (§12.15).
var Apps = []string{"vscode", "jupyterlab", "rstudio", "terminal", "desktop"}

// checkApps refuses an app list that is empty, repeats an app or names one
// Iglu does not know.
func checkApps(apps []string) error {
	if len(apps) == 0 {
		return fmt.Errorf("igloos: a template ships at least one workspace app")
	}
	for i, a := range apps {
		if !slices.Contains(Apps, a) || slices.Contains(apps[:i], a) {
			return fmt.Errorf("igloos: %q is not a workspace app, or is listed twice", a)
		}
	}
	return nil
}

// AppsOf are the apps an igloo runs, the first being the one Open opens
// (spec §12.15): the igloo's workspace.apps setting, its workspace.default_app
// first, less what the template does not ship and, unless features.terminal
// is on, the terminal. An igloo whose setting names none gets code-server
// (D-432). Windows always has its desktop, and the setting chooses nothing there
// (D-925).
func AppsOf(settings []byte, shipped []string) []string {
	var s struct {
		Apps     []string `json:"workspace.apps"`
		Default  string   `json:"workspace.default_app"`
		Terminal bool     `json:"features.terminal"` // off unless set, as its registry default
	}
	_ = json.Unmarshal(settings, &s) // settings were checked when stored
	if len(s.Apps) == 0 {
		s.Apps = []string{"vscode"}
	}
	if slices.Contains(shipped, "desktop") {
		s.Apps, s.Default = []string{"desktop", "terminal"}, ""
	}
	if i := slices.Index(s.Apps, s.Default); i > 0 {
		s.Apps = append([]string{s.Default}, slices.Delete(slices.Clone(s.Apps), i, i+1)...)
	}
	out := []string{}
	for _, a := range s.Apps {
		if !slices.Contains(shipped, a) || slices.Contains(out, a) || a == "terminal" && !s.Terminal {
			continue
		}
		out = append(out, a)
	}
	return out
}

// appsRecord is igloos.apps_json: the request the agent last applied and
// each app's health as last reported.
type appsRecord struct {
	agentapi.AppsRequest
	States []agentapi.AppState `json:"states"`
}

// appsRequest is what the igloo's settings ask of its apps. JupyterLab,
// RStudio and code-server allow downloads only when they are fully on:
// with approval the only way out is the Downloads panel (§16).
func appsRequest(settings []byte, shipped []string) agentapi.AppsRequest {
	var v struct {
		Download string `json:"features.file_download"`
		Upload   string `json:"features.file_upload"`
	}
	_ = json.Unmarshal(settings, &v) // settings were checked when stored
	return agentapi.AppsRequest{Apps: AppsOf(settings, shipped), FileDownloads: v.Download == "on", FileUploads: v.Upload == "on"}
}

// applyApps brings the igloo's apps in line with its settings (spec
// §12.15). always pushes even when nothing changed, as after a start;
// otherwise an unchanged request only records the apps' health from st,
// the agent's status this pass. Each app added or removed is audited.
func (s *Service) applyApps(ctx context.Context, id pgtype.UUID, agent Agent, settings []byte, always bool, st agentapi.Status) error {
	q := store.New(s.pool)
	row, err := q.IglooApps(ctx, id)
	if err != nil {
		return err
	}
	var was appsRecord
	_ = json.Unmarshal(row.AppsJson, &was) // '[]' before the first push
	req := appsRequest(settings, row.TemplateApps)
	now := appsRecord{AppsRequest: req}
	if always || !reflect.DeepEqual(was.AppsRequest, req) {
		got, err := agent.ApplyApps(ctx, req)
		if err != nil {
			return fmt.Errorf("agent: %w", err)
		}
		now.States = got.Apps
	} else if now.States = st.Apps; reflect.DeepEqual(now.States, was.States) {
		return nil
	}
	for _, a := range now.States {
		if !a.Active && !slices.Contains(failing(was.States), a.App) {
			slog.WarnContext(ctx, "a workspace app is not running", "event", "igloo.app_down", "igloo_id", id.String(), "app", a.App, "error", a.Error)
		}
	}
	// Added by an edit: at the first start R is among the chosen languages.
	// shortcut: a failed install is not retried until RStudio is added again.
	if !always && slices.Contains(req.Apps, "rstudio") && !slices.Contains(was.Apps, "rstudio") {
		if err := s.ensureR(ctx, id); err != nil {
			slog.WarnContext(ctx, "R could not be installed for RStudio", "event", "igloo.r_failed", "igloo_id", id.String(), "error", err.Error())
		}
	}
	raw, err := json.Marshal(now)
	if err != nil {
		return err
	}
	if err := q.SetIglooApps(ctx, store.SetIglooAppsParams{ID: id, AppsJson: raw}); err != nil {
		return err
	}
	for _, change := range []struct {
		action   string
		from, to []string
	}{{"igloo.app.add", was.Apps, req.Apps}, {"igloo.app.remove", req.Apps, was.Apps}} {
		for _, a := range change.to {
			if slices.Contains(change.from, a) || len(was.Apps) == 0 && change.action == "igloo.app.add" && always {
				continue // the first push after a build is the igloo's creation, already audited
			}
			if err := s.audit.Write(ctx, audit.Event{Action: change.action, TargetType: "igloo", TargetID: id.String(), Outcome: audit.Success,
				Details: map[string]any{"app": a, "owner": row.OwnerID.String()}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureR installs the newest allowed R in an igloo that has none, since
// RStudio cannot start without it (spec §12.15). With no R offered it does
// nothing; the dialog says so.
func (s *Service) ensureR(ctx context.Context, id pgtype.UUID) error {
	ig, err := store.New(s.pool).IglooByID(ctx, id)
	if err != nil {
		return err
	}
	st, err := s.languageState(ctx, ig)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(st.installed, func(r store.IglooRuntimeVersionsRow) bool { return r.Lang == "r" }) {
		return nil
	}
	for _, o := range st.offers {
		if o.Lang == "r" {
			return s.installDefault(ctx, ig, "r", o.Versions[0].Version, "policy")
		}
	}
	return nil
}

// failing are the apps that were not running.
func failing(states []agentapi.AppState) []string {
	out := []string{}
	for _, a := range states {
		if !a.Active {
			out = append(out, a.App)
		}
	}
	return out
}
