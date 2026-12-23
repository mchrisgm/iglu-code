package igloos

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// TimelineKinds are the igloo events an owner sees on the igloo page (spec
// §19.3): what was done to it and by whom, how it ended, settings and
// policy changes applied, repositories cloned, alerts its owner was told of,
// offers to someone else, team templates made of it. Provisioning's step timings
// stay out. A new kind is shown only once it is listed here.
var TimelineKinds = []string{
	"action.start", "action.stop", "action.restart", "action.finish", "action.park", "action.autosave",
	"action.snapshot", "action.save_point.delete", "action.restore", "action.reset", "action.clone", "action.copy", "action.export", "action.pr_update", "action.delete",
	"action.done", "action.failed", "provision.failed", "agent.enrolled", "settings.edited", "reconcile.fixed",
	"clone.done", "clone.failed", "recovery.error", "action.runtime.upgrade", "placement", "moved", "action.move_off",
	"settings.imported", "settings.extensions", "settings.not_saved", "settings.failed", "dotfiles.applied", "dotfiles.failed",
	"alert.raised",
	"setup.step_ended", "setup.done", "setup.extensions",
	"action.transfer", "transfer.offered", "transfer.accepted", "transfer.declined", "transfer.withdrawn", "transfer.expired",
	"template.requested", "template.published",
}

// TimelineEntry is one event on an igloo's timeline. Only the fields its
// kind carries are set.
type TimelineEntry struct {
	ID   int64
	At   time.Time
	Kind string
	// By is the display name of whoever asked, for an action, an edit, an offer
	// or a team template, or who took the igloo over.
	By string
	// Action names the action a done or failed event ends.
	Action string
	// Error says why something failed, as the igloo showed it, or what an
	// alert noticed.
	Error string
	// Repo is the repository of a clone.
	Repo string
	// Keys are the settings an edit changed.
	Keys []string
	// What is what the reconcile loop put right, the rule an alert came from,
	// or the team template made of the igloo.
	What string
	// Installed and Skipped are the owner's editor extensions that an igloo
	// took and those its policy does not allow (spec §26.1).
	Installed, Skipped []string
	// NotInstalled are the extensions that did not install, with why.
	NotInstalled []ExtensionProblem
	// Script is the dotfiles script that ran, empty when the repository has
	// none, and Linked the files linked instead (spec §26.2).
	Script string
	Linked []string
	// Output is the end of what the script printed.
	Output string
	// Step is the repository's setup step that ended, and Result how (spec
	// §11.1). What it printed is read apart, by the owner alone.
	Step, Result string
}

// ExtensionProblem says why an extension did not install.
type ExtensionProblem struct{ ID, Error string }

// Timeline lists an igloo's events, newest first: at most limit, older than
// the event before (0 for the newest). The last page ends with a "created"
// entry, from the igloo itself, with no ID.
func (s *Service) Timeline(ctx context.Context, ig Igloo, before int64, limit int) ([]TimelineEntry, error) {
	rows, err := store.New(s.pool).IglooTimeline(ctx, store.IglooTimelineParams{
		IglooID: ig.ID, Kinds: TimelineKinds, Before: before, Lim: int32(limit), //nolint:gosec // the API caps limit at 200
	})
	if err != nil {
		return nil, err
	}
	out := make([]TimelineEntry, len(rows))
	for i, r := range rows {
		var d struct {
			Action, Error, Repo, What, Script, Output, Name, Result string
			Keys, Installed, Skipped, Linked                        []string
			Failed                                                  []ExtensionProblem
		}
		_ = json.Unmarshal(r.DataJson, &d) // Iglu writes these; a field it lacks stays empty
		e := TimelineEntry{ID: r.ID, At: r.Ts.Time, Kind: r.Kind, Action: d.Action, Error: d.Error, Repo: d.Repo, Keys: d.Keys, What: d.What,
			Installed: d.Installed, Skipped: d.Skipped, NotInstalled: d.Failed, Script: d.Script, Linked: d.Linked, Output: d.Output}
		if r.Kind == "setup.step_ended" {
			e.Step, e.Result, e.Output = d.Name, d.Result, ""
		}
		if strings.HasPrefix(r.Kind, "action.") && r.Kind != "action.done" && r.Kind != "action.failed" || r.Kind == "settings.edited" || r.Kind == "template.requested" || strings.HasPrefix(r.Kind, "transfer.") {
			e.By = r.ByName
		}
		out[i] = e
	}
	if len(rows) < limit {
		// The last page ends where the igloo began.
		out = append(out, TimelineEntry{At: ig.CreatedAt.Time, Kind: "created"})
	}
	return out, nil
}
