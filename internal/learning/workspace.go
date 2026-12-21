package learning

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Walkthrough is a tutorial inside the workspace (spec §29.3 in-workspace
// tutorials): a VS Code walkthrough, or the notebooks or R Markdown files in
// ~/tutorials. The agent reports its steps, so Learn shows them too.
type Walkthrough struct {
	ID    string     `json:"id"`
	Title string     `json:"title"`
	App   string     `json:"app"` // the workspace app it runs in
	Steps []WalkStep `json:"steps"`
}

// WalkStep is one step of a walkthrough.
type WalkStep struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Walkthroughs are the in-workspace tutorials, as clients/ ships them; the
// ids must match the VS Code extension's walkthrough steps and the files in
// ~/tutorials.
var Walkthroughs = []Walkthrough{
	{ID: "vscode-start", Title: "Get started in your igloo (VS Code)", App: "vscode", Steps: []WalkStep{
		{"terminal", "The terminal and your files"}, {"git", "Commit and push through Iglu"}, {"data", "Query a data source with iglu-data"},
		{"site", "Start a site and name it"}, {"help", "Ask for help"}}},
	{ID: "jupyter-start", Title: "Notebooks in your igloo (JupyterLab)", App: "jupyterlab", Steps: []WalkStep{
		{"basics", "Notebook basics"}, {"demo-data", "Load the demo data"}, {"charting", "Make a chart"},
		{"schedule", "Schedule a notebook as a job"}, {"share", "Share a dashboard as a site"}}},
	{ID: "rstudio-start", Title: "R in your igloo (RStudio)", App: "rstudio", Steps: []WalkStep{
		{"basics", "R Markdown basics"}, {"demo-data", "Load the demo data"}, {"charting", "Make a chart"},
		{"schedule", "Schedule a report as a job"}, {"share", "Share a dashboard as a site"}}},
}

// WalkthroughStep says whether a walkthrough has that step.
func WalkthroughStep(walkthrough, step string) bool {
	i := slices.IndexFunc(Walkthroughs, func(w Walkthrough) bool { return w.ID == walkthrough })
	return i >= 0 && slices.ContainsFunc(Walkthroughs[i].Steps, func(s WalkStep) bool { return s.ID == step })
}

// WorkspaceSteps is the steps a person has done in each walkthrough, from
// the agent's reports (audited as tutorial.workspace_step).
func (p *Progress) WorkspaceSteps(ctx context.Context, userID string) (map[string][]string, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return nil, fmt.Errorf("learning: workspace steps: %w", err)
	}
	rows, err := store.New(p.pool).WorkspaceStepsOf(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("learning: workspace steps: %w", err)
	}
	out := map[string][]string{}
	for _, r := range rows {
		if w, s, ok := strings.Cut(r, "/"); ok && WalkthroughStep(w, s) {
			out[w] = append(out[w], s)
		}
	}
	return out, nil
}
