package igloos

import (
	"context"
	"encoding/json"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// editorInfo is what the editor extensions in t read on the agent's socket
// (spec §12.20): no credentials, and deep links for every action with side
// effects, so those run in the browser under the user's own session.
func (r *Reconciler) editorInfo(t store.ReconcileTargetsRow, settings []byte) (agentapi.EditorInfo, error) {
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
		IglooID: id, Name: t.Name, Template: t.TemplateID, TemplateVersion: t.TemplateVersion,
		Apps: apps.Apps, Cores: size.Cores, MemoryMB: size.MemoryMB, DiskGB: size.DiskGB,
		Links: agentapi.EditorLinks{
			Igloo: page + "?source=editor", Finish: deep("finish"), Settings: deep("settings"),
			SavePoints: deep("save-points"), HostPort: deep("host-port"), RenameSite: deep("rename-site"),
		},
		Sources: []agentapi.EditorSource{}, Ports: []agentapi.EditorPort{}, Sites: []agentapi.EditorSite{},
		Jobs: []agentapi.EditorJob{}, Tutorials: []agentapi.EditorTutorial{}, Discoverable: []agentapi.EditorDiscoverable{},
	}
	if r.notes != nil {
		info.TemplateUpdate = r.notes(t.TemplateID, t.TemplateVersion).Update
	}
	idle, minutes, err := idleEnd(settings, t.LastActiveAt.Time)
	if err != nil {
		return agentapi.EditorInfo{}, err
	}
	if minutes > 0 {
		at := idle.UTC().Truncate(time.Second)
		info.IdleStopAt = &at
	}
	return info, nil
}

// editor sends the editor information when the agent's copy differs, and
// counts an editor's Keep working as use of the igloo (spec §12.20).
func (r *Reconciler) editor(ctx context.Context, t store.ReconcileTargetsRow, agent Agent, settings []byte, st agentapi.Status) error {
	if k := st.KeptWorkingAt; k != nil && k.After(t.LastActiveAt.Time) {
		at := *k
		if now := r.svc.Now(); at.After(now) { // the igloo's clock may run ahead of Iglu's
			at = now
		}
		if err := store.New(r.svc.pool).MarkIglooActive(ctx, store.MarkIglooActiveParams{ID: t.ID, At: pgtype.Timestamptz{Time: at, Valid: true}}); err != nil {
			return err
		}
		t.LastActiveAt.Time = at
	}
	info, err := r.editorInfo(t, settings)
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
	if info.IdleStopAt != nil {
		kept, err := store.New(r.svc.pool).IglooKeptAwake(ctx, t.ID)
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
