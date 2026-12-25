package igloos

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// editorInfo is what the editor extensions in t, a running igloo, read on the agent's socket
// (spec §12.20): no credentials, and deep links for every action with side
// effects, so those run in the browser under the user's own session.
func (r *Reconciler) editorInfo(ctx context.Context, t store.ReconcileTargetsRow, settings []byte) (agentapi.EditorInfo, error) {
	size, err := readSizes(settings)
	if err != nil {
		return agentapi.EditorInfo{}, err
	}
	var apps appsRecord
	if len(t.AppsJson) > 0 {
		if err := json.Unmarshal(t.AppsJson, &apps); err != nil {
			return agentapi.EditorInfo{}, err
		}
	}
	if len(apps.Apps) == 0 {
		apps.Apps = []string{"vscode"}
	}
	id := t.ID.String()
	page := r.svc.BaseURL + "/igloos/" + url.PathEscape(id)
	deep := func(action string) string { return page + "?action=" + action + "&source=editor" }
	info := agentapi.EditorInfo{
		IglooID: id, Name: t.Name, Status: "running", Template: t.TemplateID, TemplateVersion: t.TemplateVersion,
		Apps: apps.Apps, Cores: size.Cores, MemoryMB: size.MemoryMB, DiskGB: size.DiskGB,
		Links: agentapi.EditorLinks{
			Igloo: page + "?source=editor", Finish: deep("finish"), Settings: deep("settings"),
			SavePoints: deep("save-points"), Help: r.svc.BaseURL + "/?help=1&source=editor", HostPort: deep("host-port"), RenameSite: deep("rename-site"),
			Report: deep("report-problem"),
		},
		Sources: []agentapi.EditorSource{}, Ports: []agentapi.EditorPort{}, Sites: []agentapi.EditorSite{},
		Jobs: []agentapi.EditorJob{}, Tutorials: []agentapi.EditorTutorial{}, Discoverable: []agentapi.EditorDiscoverable{},
	}
	if r.notes != nil {
		info.TemplateUpdate = r.notes(t.TemplateID, t.TemplateVersion).Update
	}
	var v struct {
		Download string `json:"features.file_download"`
	}
	if err := json.Unmarshal(settings, &v); err != nil {
		return agentapi.EditorInfo{}, err
	}
	if v.Download != "" && v.Download != "off" {
		info.Links.Downloads = page + "?tab=downloads&source=editor"
	}
	idle, minutes, err := idleEnd(settings, t.LastActiveAt.Time)
	if err != nil {
		return agentapi.EditorInfo{}, err
	}
	if minutes > 0 {
		at := idle.UTC().Truncate(time.Second)
		info.IdleStopAt = &at
	}
	info.CommandsRecorded, err = r.svc.CommandAudit(ctx, store.Igloo{OwnerID: t.OwnerID, WorkspaceKind: t.WorkspaceKind, SettingsJson: settings})
	return info, err
}

// editorUnderReview tells the editors the igloo is under review, with no
// data sources left. The reconcile loop passes a quarantined igloo by, so it
// is said here; a release brings the full information back. It is only what
// the status bar shows, so a failure is logged.
func (s *Service) editorUnderReview(ctx context.Context, ig Igloo, agent Agent) {
	info, err := (&Reconciler{svc: s}).editorInfo(ctx, store.ReconcileTargetsRow{ID: ig.ID, OwnerID: ig.OwnerID, WorkspaceKind: ig.WorkspaceKind, Name: ig.Name,
		TemplateID: ig.TemplateID, TemplateVersion: ig.TemplateVersion, AppsJson: ig.AppsJson}, ig.SettingsJson)
	if err == nil {
		info.IdleStopAt, info.Status, info.Links.Downloads = nil, "quarantined", ""
		err = agent.SetEditor(ctx, info)
	}
	if err != nil {
		slog.WarnContext(ctx, "the editors were not told of a quarantine", "event", "igloo.editor_failed", "igloo_id", ig.ID.String(), "error", err.Error())
	}
}

// editor sends the editor information when the agent's copy differs, and
// counts an editor's Keep working as use of the igloo (spec §12.20).
func (r *Reconciler) editor(ctx context.Context, t store.ReconcileTargetsRow, agent Agent, settings []byte, st agentapi.Status) error {
	if k := st.KeptWorkingAt; k != nil && k.After(t.LastActiveAt.Time) {
		at := *k
		if now := r.svc.Now(); at.After(now) { // the igloo's clock may run ahead of Iglu's
			at = now
		}
		if err := store.New(r.svc.pool).MarkIglooUsed(ctx, store.MarkIglooUsedParams{ID: t.ID, At: pgtype.Timestamptz{Time: at, Valid: true}}); err != nil {
			return err
		}
		t.LastActiveAt.Time = at
	}
	info, err := r.editorInfo(ctx, t, settings)
	if err != nil {
		return err
	}
	if r.Data != nil {
		if info.Sources, err = r.Data.Editor(ctx, t.ID.String()); err != nil {
			return err
		}
		askable, err := r.Data.Askable(ctx, t.OwnerID.String(), t.ID.String())
		if err != nil {
			return err
		}
		page := r.svc.BaseURL + "/igloos/" + url.PathEscape(t.ID.String())
		for _, s := range askable {
			info.Discoverable = append(info.Discoverable, agentapi.EditorDiscoverable{Name: s.Name, Kind: s.Type, Environment: s.Environment,
				URL: page + "?action=request-access&data=" + url.QueryEscape(s.Slug) + "&source=editor"})
		}
	}
	if r.Learning != nil {
		if info.Tutorials, err = r.Learning.Required(ctx, t.OwnerID.String(), r.ents); err != nil {
			return err
		}
		for i, x := range info.Tutorials {
			info.Tutorials[i].URL = r.svc.BaseURL + "/learn/" + url.PathEscape(x.ID) + "?source=editor"
		}
	}
	sites, err := store.New(r.svc.pool).SitesOfIgloo(ctx, t.ID)
	if err != nil {
		return err
	}
	for _, site := range sites {
		// The main origin's open link signs the owner in to the site wherever it is served (spec §24.6).
		info.Sites = append(info.Sites, agentapi.EditorSite{Name: site.Name, State: site.State, URL: r.svc.BaseURL + "/sites/open?name=" + url.QueryEscape(site.Name)})
	}
	jobs, err := store.New(r.svc.pool).JobsOfIgloo(ctx, t.ID)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		one := agentapi.EditorJob{Name: j.Job.Name, LastResult: strings.ReplaceAll(j.LastStatus, "_", " "),
			RunURL: r.svc.BaseURL + "/igloos/" + url.PathEscape(t.ID.String()) + "?action=run-job&job=" + j.Job.ID.String() + "&source=editor"}
		if j.LastExitCode.Valid && j.LastExitCode.Int32 != 0 {
			one.LastResult += fmt.Sprintf(" (exit code %d)", j.LastExitCode.Int32)
		}
		if j.Job.Enabled && j.Job.NextRunAt.Valid {
			one.NextRun = new(j.Job.NextRunAt.Time.UTC())
		}
		info.Jobs = append(info.Jobs, one)
	}
	if info.IdleStopAt != nil {
		kept, err := r.svc.keptAwake(ctx, t.ID)
		if err != nil {
			return err
		}
		if kept {
			info.IdleStopAt = nil
		}
	}
	if agentapi.EditorHash(info) == st.EditorHash {
		return nil
	}
	return agent.SetEditor(ctx, info)
}
