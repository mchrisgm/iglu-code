package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"

	"github.com/mchrisgm/iglu-code/internal/accessrequests"
	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// The tools of iglu mcp (spec §26.4). Each answers in types of its own that
// name every field an assistant gets, so that a field added to a page is not
// sent to an AI service unnoticed. None of them has credentials, file names or
// contents, a job's command, or other people's names.

type noArguments struct{}

type iglooArgument struct {
	Igloo string `json:"igloo" jsonschema:"The igloo's name or id."`
}

type jobArgument struct {
	Job string `json:"job" jsonschema:"The job's name or id."`
}

func mcpTexts(name, title, description string) McpTool {
	return McpTool{Name: name, Title: title, Description: description}
}

var mcpTools = []mcpTool{
	mcpRead(mcpTool{McpTool: mcpTexts("list_igloos", "List igloos", "List the person's own igloos with their status.")}, nil, listIgloosTool),
	mcpRead(mcpTool{McpTool: mcpTexts("igloo_status", "Igloo status", "Tell how one of the person's igloos is: its status, repositories, running jobs, and why it waits or failed.")}, nil, iglooStatusTool),
	mcpRead(mcpTool{McpTool: mcpTexts("list_sites", "List sites", "List the sites served by the person's igloos, and the sites others shared with them.")}, nil, listSitesTool),
	mcpRead(mcpTool{McpTool: mcpTexts("list_jobs", "List jobs", "List the jobs in the person's igloos, with their schedule, next run and last result.")}, nil, listJobsTool),
	mcpRead(mcpTool{McpTool: mcpTexts("list_data_sources", "List data sources", "List the data sources the person may use or ask for, and the access they have. It describes the sources only; the data in them cannot be read here.")}, nil, listDataSourcesTool),
	mcpRead(mcpTool{McpTool: mcpTexts("my_quota", "My quota", "Tell how many igloos the person has and runs, how many they may, and how many cores their team uses.")}, nil, myQuotaTool),
	mcpRead(mcpTool{McpTool: mcpTexts("search", "Search Iglu", "Search what the person can see in Iglu by name: igloos, sites, jobs, data sources, projects, repositories, templates and help pages.")},
		func(p map[string]*jsonschema.Schema) {
			for _, t := range mcpSearchTypes {
				p["type"].Enum = append(p["type"].Enum, string(t))
			}
			p["query"].MinLength, p["query"].MaxLength = new(1), new(200)
		}, searchTool),
	mcpRead(mcpTool{McpTool: mcpTexts("list_tutorials", "List tutorials", "List Iglu's tutorials and how far the person is with each.")}, nil, listTutorialsTool),
	mcpAction(mcpTool{McpTool: mcpTexts("start_igloo", "Start an igloo", "Start one of the person's stopped igloos, or resume a saved one.")}, nil, startIglooTool),
	mcpAction(mcpTool{asks: true, McpTool: withDestructive(mcpTexts("finish_igloo", "Finish work in an igloo", "Save one of the person's running igloos and stop it. The preview lists repositories with unpushed work and running jobs."))},
		func(p map[string]*jsonschema.Schema) {
			p["jobs"].Enum = []any{"wait", "cancel"}
			p["note"].MaxLength = new(200)
		}, finishIglooTool),
	mcpAction(mcpTool{McpTool: mcpTexts("run_job", "Run a job", "Run one of the person's saved jobs now, as it is saved in Iglu. It starts the job's igloo if that is not running.")}, nil, runJobTool),
	mcpAction(mcpTool{asks: true, McpTool: mcpTexts("request_access", "Request access", "Ask for access to a data source, or for a feature or limit that the person's policies do not give them. Someone else decides.")},
		func(p map[string]*jsonschema.Schema) {
			p["mode"].Enum = []any{"read", "write"}
			p["days"].Minimum = new(1.0)
			p["justification"].MinLength = new(1)
		}, requestAccessTool),
	mcpRead(mcpTool{work: true, McpTool: mcpTexts("igloo_options", "What an igloo can have", "List what create_igloo takes for this person: the templates and languages they may use, and each setting with its starting value and what they may have at most.")}, nil, iglooOptionsTool),
	mcpAction(mcpTool{work: true, unkept: []string{"settings"}, McpTool: mcpTexts("create_igloo", "Create an igloo", "Make an igloo for the person and start it. It takes a minute or more: igloo_status tells when it runs.")},
		func(p map[string]*jsonschema.Schema) {
			p["name"].Pattern = "^[a-z0-9][a-z0-9-]{1,62}[a-z0-9]$"
			p["description"].MaxLength = new(500)
			p["repos"].MaxItems = new(10)
			p["repos"].Items.Properties["provider"].Enum = []any{"github", "azure_devops"}
		}, createIglooTool),
	mcpRead(mcpTool{work: true, McpTool: mcpTexts("list_files", "List files", "List one folder of an igloo."+inWork)}, nil, listFilesTool),
	mcpRead(mcpTool{work: true, McpTool: mcpTexts("read_file", "Read a file", "Read a text file in an igloo, up to its first 128 KB, with passwords and tokens shown as "+agentapi.Masked+". For more of a larger one, or to search, use run_command."+inWork)},
		func(p map[string]*jsonschema.Schema) {
			p["from_line"].Minimum, p["lines"].Minimum, p["lines"].Maximum = new(1.0), new(1.0), new(5000.0)
		}, readFileTool),
	mcpAction(mcpTool{work: true, unkept: []string{"content"}, McpTool: withDestructive(mcpTexts("write_file", "Write a file", "Write a whole text file in an igloo, up to 512 KB. It makes the file and its folders, or replaces what the file had."+inWork))}, nil, writeFileTool),
	mcpAction(mcpTool{work: true, unkept: []string{"old_text", "new_text"}, McpTool: mcpTexts("edit_file", "Edit a file", "Replace text in a file in an igloo. The old text must be in the file exactly once, unless all is true."+inWork)},
		func(p map[string]*jsonschema.Schema) { p["old_text"].MinLength = new(1) }, editFileTool),
	mcpAction(mcpTool{work: true, McpTool: withDestructive(mcpTexts("run_command", "Run a command", "Run a shell command line in an igloo, as the igloo's user, with no input: with bash, or in a Windows igloo (workspace_kind vm_windows) with Windows PowerShell 5.1. It answers with the output once the command ends. One that takes longer than wait_seconds goes on: read it with command_output, or end it with stop_command."+inWork))},
		func(p map[string]*jsonschema.Schema) {
			p["command"].MinLength, p["command"].MaxLength = new(1), new(60_000)
			p["timeout_minutes"].Minimum, p["timeout_minutes"].Maximum = new(1.0), new(60.0)
			p["wait_seconds"].Minimum, p["wait_seconds"].Maximum = new(0.0), new(45.0)
		}, runCommandTool),
	mcpRead(mcpTool{work: true, McpTool: mcpTexts("command_output", "Output of a command", "Read what a command of run_command wrote since, and whether it has ended. Commands are kept for a day.")},
		func(p map[string]*jsonschema.Schema) {
			p["from"].Minimum = new(0.0)
			p["wait_seconds"].Minimum, p["wait_seconds"].Maximum = new(0.0), new(45.0)
		}, commandOutputTool),
	mcpAction(mcpTool{work: true, McpTool: mcpTexts("stop_command", "Stop a command", "End a command of run_command that still runs.")}, nil, stopCommandTool),
	mcpRead(mcpTool{work: true, McpTool: mcpTexts("find_operations", "Find what else Iglu can do", "Search the operations of Iglu's API for what has no tool of its own: publishing sites, sharing, transferring, copying and deleting igloos, jobs, templates, projects, data access, administration and the rest.")}, nil, findOperationsTool),
	mcpRead(mcpTool{work: true, McpTool: mcpTexts("describe_operation", "Describe an operation", "Tell what an operation does, what it takes and what it answers. Read it before call_operation.")}, nil, describeOperationTool),
	mcpAction(mcpTool{work: true, asks: true, unkept: []string{"body", "headers"}, McpTool: withDestructive(mcpTexts("call_operation", "Call an operation", "Call an operation of Iglu's API as the person. One that only reads answers at once. One that changes something gives a preview first."))}, nil, callOperationTool),
	mcpRead(mcpTool{needsLogs: true, McpTool: mcpTexts("job_log_tail", "End of a job's log", "Read the last 200 lines a job run wrote, with passwords and tokens masked. The job's igloo must be running.")}, nil, jobLogTailTool),
}

func withDestructive(t McpTool) McpTool { t.Destructive = true; return t }

// mcpWait is why an igloo has to wait.
type mcpWait struct {
	Action   string    `json:"action"`
	Position int       `json:"position"`
	Reason   string    `json:"reason"`
	Until    time.Time `json:"until"`
}

// mcpIgloo is an igloo in a list.
type mcpIgloo struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description,omitempty"`
	Status       string    `json:"status"`
	StatusDetail string    `json:"status_detail,omitempty"`
	Template     string    `json:"template_id"`
	Kind         string    `json:"workspace_kind"`
	JobsRunning  int       `json:"jobs_running,omitempty"`
	Waiting      *mcpWait  `json:"waiting,omitempty"`
}

func (s *Server) mcpIgloos(ctx context.Context) ([]mcpIgloo, error) {
	list, err := handled[struct{ Igloos []mcpIgloo }](ctx, s.ListIgloos, ListIgloosResponseObject.VisitListIgloosResponse, ListIgloosRequestObject{})
	return list.Igloos, err
}

// ownIgloo finds one of the person's igloos by its name, in any case, or id.
func (s *Server) ownIgloo(ctx context.Context, named string) (mcpIgloo, error) {
	list, err := s.mcpIgloos(ctx)
	if err != nil {
		return mcpIgloo{}, err
	}
	for _, ig := range list {
		if strings.EqualFold(ig.Name, named) || strings.EqualFold(ig.ID.String(), named) {
			return ig, nil
		}
	}
	return mcpIgloo{}, refuse(http.StatusNotFound, "not_found", "The person has no igloo with that name. list_igloos lists the ones they have.")
}

func listIgloosTool(s *Server, ctx context.Context, _ identity.Session, _ noArguments) (any, error) {
	list, err := s.mcpIgloos(ctx)
	return map[string]any{"igloos": list}, err
}

func iglooStatusTool(s *Server, ctx context.Context, _ identity.Session, in iglooArgument) (any, error) {
	ig, err := s.ownIgloo(ctx, in.Igloo)
	if err != nil {
		return nil, err
	}
	type status struct {
		mcpIgloo
		StatusAt        time.Time  `json:"status_at"`
		Error           string     `json:"error,omitempty"`
		HostUnavailable bool       `json:"host_unavailable,omitempty"`
		FinishAfterJobs bool       `json:"finish_after_jobs,omitempty"`
		IdleStopAt      *time.Time `json:"idle_stop_at,omitempty"`
		Repos           []struct {
			Provider string `json:"provider"`
			Repo     string `json:"repo"`
			Branch   string `json:"branch,omitempty"`
		} `json:"repos"`
		Address string `json:"address"`
	}
	out, err := handled[status](ctx, s.GetIgloo, GetIglooResponseObject.VisitGetIglooResponse, GetIglooRequestObject{Id: ig.ID})
	out.Address = s.address(ctx) + "/igloos/" + ig.ID.String()
	return out, err
}

func listSitesTool(s *Server, ctx context.Context, _ identity.Session, _ noArguments) (any, error) {
	type site struct {
		Name     string `json:"name"`
		Address  string `json:"address"`
		Type     string `json:"type,omitempty"`
		Exposure string `json:"exposure"`
		State    string `json:"state,omitempty"`
		Igloo    string `json:"igloo,omitempty"`
	}
	mine, err := handled[struct {
		Igloos []struct {
			Name  string
			Sites []site
		}
	}](ctx, s.ListCliIgloos, ListCliIgloosResponseObject.VisitListCliIgloosResponse, ListCliIgloosRequestObject{})
	if err != nil {
		return nil, err
	}
	shared, err := handled[struct{ Sites []site }](ctx, s.ListSharedSites, ListSharedSitesResponseObject.VisitListSharedSitesResponse, ListSharedSitesRequestObject{})
	own := []site{}
	for _, ig := range mine.Igloos {
		for _, one := range ig.Sites {
			one.Igloo = ig.Name
			own = append(own, one)
		}
	}
	return map[string]any{"own": own, "shared_with_me": append([]site{}, shared.Sites...)}, err
}

// mcpJob is a job as a list shows it. Its command, variables and parameters
// stay out: people put secrets in them.
type mcpJob struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	IglooID   uuid.UUID  `json:"igloo_id"`
	Igloo     string     `json:"igloo_name,omitempty"`
	IglooIs   string     `json:"igloo_status,omitempty"`
	Type      string     `json:"type"`
	Cron      string     `json:"cron,omitempty"`
	TZ        string     `json:"tz,omitempty"`
	Enabled   bool       `json:"enabled"`
	NextRunAt *time.Time `json:"next_run_at,omitempty"`
	LastRun   *mcpRun    `json:"last_run,omitempty"`
}

type mcpRun struct {
	ID       uuid.UUID  `json:"id"`
	Status   string     `json:"status"`
	Reason   string     `json:"reason,omitempty"`
	QueuedAt time.Time  `json:"queued_at"`
	EndedAt  *time.Time `json:"ended_at,omitempty"`
	ExitCode *int       `json:"exit_code,omitempty"`
}

func (s *Server) mcpJobs(ctx context.Context) ([]mcpJob, error) {
	list, err := handled[struct{ Jobs []mcpJob }](ctx, s.ListMyJobs, ListMyJobsResponseObject.VisitListMyJobsResponse, ListMyJobsRequestObject{})
	return list.Jobs, err
}

// oneJob finds one of the person's jobs by its name, in any case, or id. Two
// igloos can each have a job of that name.
func (s *Server) oneJob(ctx context.Context, named string) (mcpJob, error) {
	list, err := s.mcpJobs(ctx)
	if err != nil {
		return mcpJob{}, err
	}
	var found []mcpJob
	for _, j := range list {
		if strings.EqualFold(j.ID.String(), named) {
			return j, nil
		}
		if strings.EqualFold(j.Name, named) {
			found = append(found, j)
		}
	}
	switch len(found) {
	case 0:
		return mcpJob{}, refuse(http.StatusNotFound, "not_found", "The person has no job with that name. list_jobs lists the ones they have.")
	case 1:
		return found[0], nil
	}
	return mcpJob{}, refuse(http.StatusConflict, "ambiguous", "%d of the person's jobs have that name. Call again with the job's id, which list_jobs gives.", len(found))
}

func listJobsTool(s *Server, ctx context.Context, _ identity.Session, _ noArguments) (any, error) {
	list, err := s.mcpJobs(ctx)
	return map[string]any{"jobs": list}, err
}

func listDataSourcesTool(s *Server, ctx context.Context, _ identity.Session, _ noArguments) (any, error) {
	type source struct {
		Slug           string `json:"slug"`
		Name           string `json:"name"`
		Description    string `json:"description,omitempty"`
		Type           string `json:"type"`
		Environment    string `json:"environment"`
		Classification string `json:"classification"`
		Docs           string `json:"docs_url,omitempty"`
		Grant          *struct {
			Mode      string    `json:"mode"`
			ExpiresAt time.Time `json:"expires_at"`
		} `json:"grant,omitempty"`
		PendingRequest string `json:"pending_request,omitempty"`
		Options        []struct {
			Mode             string `json:"mode"`
			RequiresApproval string `json:"requires_approval"`
			MaxGrantDays     int    `json:"max_grant_days"`
		} `json:"options"`
	}
	list, err := handled[struct{ Sources []source }](ctx, s.ListMyDataSources, ListMyDataSourcesResponseObject.VisitListMyDataSourcesResponse, ListMyDataSourcesRequestObject{})
	return map[string]any{"data_sources": list.Sources}, err
}

func myQuotaTool(s *Server, ctx context.Context, _ identity.Session, _ noArguments) (any, error) {
	return handled[struct {
		Counts struct {
			Igloos     int `json:"igloos"`
			MaxIgloos  int `json:"max_igloos"`
			Running    int `json:"running"`
			MaxRunning int `json:"max_running"`
		} `json:"counts"`
		Team *struct {
			CoresUsed  int `json:"cores_used"`
			CoresLimit int `json:"cores_limit"`
			Group      struct {
				Name string `json:"name"`
			} `json:"group"`
		} `json:"team,omitempty"`
	}](ctx, s.GetIglooChoices, GetIglooChoicesResponseObject.VisitGetIglooChoicesResponse, GetIglooChoicesRequestObject{})
}

// mcpSearchTypes leave out people and what only admins find.
var mcpSearchTypes = []SearchType{SearchTypeIgloo, SearchTypeSite, SearchTypeJob, SearchTypeDataSource, SearchTypeProject, SearchTypeRepo, SearchTypeTemplate, SearchTypeHelp}

func searchTool(s *Server, ctx context.Context, _ identity.Session, in struct {
	Query string `json:"query" jsonschema:"What to look for."`
	Type  string `json:"type,omitempty" jsonschema:"Only this type."`
}) (any, error) {
	p := SearchParams{Q: &in.Query, Limit: new(10)}
	if in.Type != "" {
		p.Type = new(SearchType(in.Type))
	}
	type result struct {
		Type     SearchType `json:"type"`
		ID       string     `json:"id"`
		Title    string     `json:"title"`
		Subtitle string     `json:"subtitle,omitempty"`
		Status   string     `json:"status,omitempty"`
		Address  string     `json:"address,omitempty"`
	}
	found, err := handled[struct {
		Groups []struct {
			Type    SearchType
			Results []result
		}
	}](ctx, s.Search, SearchResponseObject.VisitSearchResponse, SearchRequestObject{Params: p})
	out := []result{}
	for _, g := range found.Groups {
		if slices.Contains(mcpSearchTypes, g.Type) {
			out = append(out, g.Results...)
		}
	}
	return map[string]any{"results": out}, err
}

func listTutorialsTool(s *Server, ctx context.Context, _ identity.Session, _ noArguments) (any, error) {
	return handled[struct {
		Tutorials []struct {
			ID          string `json:"id"`
			Title       string `json:"title"`
			Summary     string `json:"summary,omitempty"`
			DurationMin int    `json:"duration_min"`
			Steps       int    `json:"steps"`
			Progress    *struct {
				Status   string     `json:"status"`
				Step     int        `json:"step"`
				PassedAt *time.Time `json:"passed_at,omitempty"`
			} `json:"progress,omitempty"`
		} `json:"tutorials"`
	}](ctx, s.ListTutorials, ListTutorialsResponseObject.VisitListTutorialsResponse, ListTutorialsRequestObject{})
}

func startIglooTool(s *Server, ctx context.Context, _ identity.Session, in iglooArgument) (mcpPlan, error) {
	ig, err := s.ownIgloo(ctx, in.Igloo)
	if err != nil {
		return mcpPlan{}, err
	}
	what := map[string]string{
		"stopped":  "Start " + ig.Name + ".",
		"saved":    "Resume " + ig.Name + " from its save point.",
		"archived": "Resume " + ig.Name + " from its archive. This may take a few minutes.",
	}[ig.Status]
	if what == "" {
		return mcpPlan{}, refuse(http.StatusConflict, "busy", "%s is %s. Only a stopped, saved or archived igloo can be started.", ig.Name, ig.Status)
	}
	return mcpPlan{
		preview: map[string]any{"does": what, "igloo": ig},
		settled: []string{ig.ID.String(), ig.Status},
		do: func(ctx context.Context) (any, error) {
			got, err := handled[mcpIgloo](ctx, s.StartIgloo, StartIglooResponseObject.VisitStartIglooResponse, StartIglooRequestObject{Id: ig.ID})
			return map[string]any{"igloo": got}, err
		},
	}, nil
}

func finishIglooTool(s *Server, ctx context.Context, session identity.Session, in struct {
	Igloo   string `json:"igloo" jsonschema:"The igloo's name or id."`
	Note    string `json:"note,omitempty" jsonschema:"A note to keep with the save point."`
	Jobs    string `json:"jobs,omitempty" jsonschema:"What to do with running jobs: wait finishes the igloo once they have ended, cancel ends them now. Needed when the preview lists running jobs."`
	Replace string `json:"replace,omitempty" jsonschema:"The name of a save point to delete for the new one. Needed when the igloo keeps as many as the person may have."`
}) (mcpPlan, error) {
	ig, err := s.ownIgloo(ctx, in.Igloo)
	if err != nil {
		return mcpPlan{}, err
	}
	if ig.Status != "running" {
		return mcpPlan{}, refuse(http.StatusConflict, "busy", "%s is %s. Only a running igloo can be finished.", ig.Name, ig.Status)
	}
	type repo struct {
		Dir       string `json:"dir"`
		Branch    string `json:"branch"`
		Changed   int    `json:"changed"`
		Unpushed  int    `json:"unpushed"`
		Elsewhere int    `json:"elsewhere"`
	}
	work, err := handled[struct {
		Checked bool
		Repos   []repo
	}](ctx, s.GetUnsavedWork, GetUnsavedWorkResponseObject.VisitGetUnsavedWorkResponse, GetUnsavedWorkRequestObject{Id: ig.ID})
	if err != nil {
		return mcpPlan{}, err
	}
	var running []mcpJob
	jobs, err := s.mcpJobs(ctx)
	if err != nil {
		return mcpPlan{}, err
	}
	for _, j := range jobs {
		if j.IglooID == ig.ID && j.LastRun != nil && j.LastRun.EndedAt == nil {
			running = append(running, j)
		}
	}
	points, full, err := s.mcpSavePoints(ctx, session, ig)
	if err != nil {
		return mcpPlan{}, err
	}

	preview := map[string]any{"does": "Save " + ig.Name + " and stop it. Everything in it is kept, and what runs in it ends.", "igloo": ig}
	settled := []string{ig.ID.String(), ig.Status}
	if !work.Checked {
		preview["warning"] = "Iglu could not check the igloo for unpushed work."
	}
	if len(work.Repos) > 0 {
		preview["unpushed_repos"] = work.Repos
		preview["warning"] = "These repositories hold work that is on no server but this one. A save point is not a backup."
		for _, r := range work.Repos {
			settled = append(settled, r.Dir, r.Branch) // the counts move while somebody types
		}
	}
	if len(running) > 0 {
		type row struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		}
		var rows []row
		for _, j := range running {
			rows = append(rows, row{j.Name, j.LastRun.Status})
			settled = append(settled, j.LastRun.ID.String())
		}
		preview["running_jobs"] = rows
		switch in.Jobs {
		case "wait":
			preview["does"] = "Save " + ig.Name + " and stop it once its running jobs have ended."
		case "cancel":
			preview["does"] = "Cancel the running jobs, then save " + ig.Name + " and stop it."
		default:
			return mcpPlan{}, refuse(http.StatusConflict, "jobs_running", "%s is running jobs: %s. Ask the person, then call again with jobs set to wait or cancel.", ig.Name, strings.Join(names(rows, func(r row) string { return r.Name }), ", "))
		}
	}
	if in.Replace != "" {
		preview["deletes_save_point"] = in.Replace
	} else if full {
		return mcpPlan{}, refuse(http.StatusConflict, "save_points_full", "%s keeps as many save points as the person may have: %s. Ask the person which to delete, then call again with its name as replace.", ig.Name, strings.Join(points, ", "))
	}
	return mcpPlan{
		preview: preview,
		settled: settled,
		do: func(ctx context.Context) (any, error) {
			body := FinishIglooJSONRequestBody{Note: optional(in.Note), Replace: optional(in.Replace), SaveAnyway: new(true)}
			if in.Jobs != "" {
				body.Jobs = new(FinishIglooJSONBodyJobs(in.Jobs))
			}
			got, err := handled[mcpIgloo](ctx, s.FinishIgloo, FinishIglooResponseObject.VisitFinishIglooResponse, FinishIglooRequestObject{Id: ig.ID, Body: &body})
			return map[string]any{"igloo": got}, err
		},
	}, nil
}

func names[T any](of []T, name func(T) string) []string {
	out := make([]string, len(of))
	for i, one := range of {
		out[i] = name(one)
	}
	return out
}

// mcpSavePoints are the igloo's named save points, and whether another needs
// one of them deleted.
func (s *Server) mcpSavePoints(ctx context.Context, session identity.Session, ig mcpIgloo) (points []string, full bool, err error) {
	keep := 0
	on, err := s.igloos.Get(ctx, ig.ID.String())
	if err == nil {
		keep, err = s.savePointsMax(ctx, on)
	}
	if err != nil || keep <= 0 {
		return nil, false, err
	}
	list, err := handled[struct {
		SavePoints []struct {
			Name string `json:"name"`
			Note string `json:"note"`
			Kind string `json:"kind"`
		} `json:"save_points"`
	}](ctx, s.ListSavePoints, ListSavePointsResponseObject.VisitListSavePointsResponse, ListSavePointsRequestObject{Id: ig.ID})
	for _, p := range list.SavePoints {
		if p.Kind == "save" {
			text := p.Name
			if p.Note != "" {
				text += " (" + p.Note + ")"
			}
			points = append(points, text)
		}
	}
	return points, len(points) >= keep, err
}

func runJobTool(s *Server, ctx context.Context, _ identity.Session, in jobArgument) (mcpPlan, error) {
	j, err := s.oneJob(ctx, in.Job)
	if err != nil {
		return mcpPlan{}, err
	}
	does := fmt.Sprintf("Run the job %s in %s now.", j.Name, j.Igloo)
	if j.IglooIs != "running" {
		does = fmt.Sprintf("Start %s, which is %s, and run the job %s in it.", j.Igloo, j.IglooIs, j.Name)
	}
	settled := []string{j.ID.String(), j.IglooIs}
	if j.LastRun != nil {
		settled = append(settled, j.LastRun.ID.String())
	}
	return mcpPlan{
		preview: map[string]any{"does": does, "job": j},
		settled: settled,
		do: func(ctx context.Context) (any, error) {
			run, err := handled[mcpRun](ctx, s.RunJob, RunJobResponseObject.VisitRunJobResponse, RunJobRequestObject{Job: j.ID})
			return map[string]any{"run": run}, err
		},
	}, nil
}

func requestAccessTool(s *Server, ctx context.Context, _ identity.Session, in struct {
	DataSource    string `json:"data_source,omitempty" jsonschema:"The slug of a data source from list_data_sources. Give this or feature."`
	Mode          string `json:"mode,omitempty" jsonschema:"For a data source: read (the default) or write."`
	Feature       string `json:"feature,omitempty" jsonschema:"The key of a feature or limit, such as igloos.max_running_igloos. An unknown one is answered with the list."`
	Value         any    `json:"value,omitempty" jsonschema:"For a feature: the value asked for, such as true or 4."`
	Days          int    `json:"days" jsonschema:"For how many days."`
	Justification string `json:"justification" jsonschema:"Why the person needs it, for whoever decides."`
}) (mcpPlan, error) {
	if (in.DataSource == "") == (in.Feature == "") {
		return mcpPlan{}, refuse(http.StatusBadRequest, "bad_arguments", "Give either data_source or feature.")
	}
	asks := map[string]any{"days": in.Days, "justification": in.Justification}
	type outcome struct {
		ID     uuid.UUID `json:"id"`
		Status string    `json:"status"`
	}
	if in.DataSource != "" {
		if in.Mode == "" {
			in.Mode = "read"
		}
		asks["data_source"], asks["mode"] = in.DataSource, in.Mode
		return mcpPlan{
			preview: map[string]any{"does": fmt.Sprintf("Ask for %s access to the data source %s for %d days.", in.Mode, in.DataSource, in.Days), "request": asks},
			do: func(ctx context.Context) (any, error) {
				got, err := handled[outcome](ctx, s.CreateDataAccessRequest, CreateDataAccessRequestResponseObject.VisitCreateDataAccessRequestResponse,
					CreateDataAccessRequestRequestObject{Body: &CreateDataAccessRequestJSONRequestBody{Source: in.DataSource, Mode: DataAccessRequestDraftMode(in.Mode), Days: &in.Days, Justification: in.Justification}})
				return map[string]any{"request": got}, err
			},
		}, nil
	}
	known := definitions(accessrequests.Requestable).Settings
	i := slices.IndexFunc(known, func(d SettingDefinition) bool { return d.Key == in.Feature })
	if i < 0 {
		return mcpPlan{}, refuse(http.StatusNotFound, "unknown_feature", "There is no such feature to ask for. These can be asked for: %s.", strings.Join(names(known, func(d SettingDefinition) string { return d.Key }), ", "))
	}
	if in.Value == nil {
		return mcpPlan{}, refuse(http.StatusBadRequest, "bad_arguments", "Give the value to ask for. %s: %s", known[i].Label, known[i].Help)
	}
	value, err := json.Marshal(in.Value)
	if err != nil {
		return mcpPlan{}, err
	}
	asks["feature"], asks["value"] = in.Feature, in.Value
	return mcpPlan{
		preview: map[string]any{"does": fmt.Sprintf("Ask for %s (%s) to be %s for %d days.", known[i].Label, in.Feature, value, in.Days), "request": asks},
		do: func(ctx context.Context) (any, error) {
			got, err := handled[outcome](ctx, s.CreateAccessRequest, CreateAccessRequestResponseObject.VisitCreateAccessRequestResponse,
				CreateAccessRequestRequestObject{Body: &CreateAccessRequestJSONRequestBody{Field: in.Feature, Value: in.Value, Days: in.Days, Justification: in.Justification}})
			return map[string]any{"request": got}, err
		},
	}, nil
}

// maxLogLine is how much of one line of a log an assistant gets.
const maxLogLine = 2000

func jobLogTailTool(s *Server, ctx context.Context, _ identity.Session, in struct {
	Job string `json:"job" jsonschema:"The job's name or id."`
	Run string `json:"run,omitempty" jsonschema:"The id of one of its runs. The last run when left out."`
}) (any, error) {
	j, err := s.oneJob(ctx, in.Job)
	if err != nil {
		return nil, err
	}
	id := in.Run
	if id == "" && j.LastRun != nil {
		id = j.LastRun.ID.String()
	}
	if id == "" {
		return nil, refuse(http.StatusNotFound, "no_log", "%s has not run yet.", j.Name)
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil, refusedErr{noJobRun}
	}
	r, of, ig, no, err := s.ownRun(ctx, id)
	if err != nil {
		return nil, err
	}
	if no != nil {
		return nil, refusedErr{*no}
	}
	switch {
	case of.ID.String() != j.ID.String():
		return nil, refusedErr{noJobRun}
	case downloads.LevelOf(ig.SettingsJson) != "on": // the log leaves the igloo, as a saved one does
		return nil, refuse(http.StatusForbidden, "download_off", "%s does not allow downloads without approval, so its logs can only be read in Iglu.", ig.Name)
	case ig.Status != "running":
		return nil, refuse(http.StatusConflict, "not_running", "The log is kept in %s, which is %s. Start it to read the log.", ig.Name, ig.Status)
	}
	lines := []string{}
	if r.SentAt.Valid { // else nothing ran, so nothing was written
		if lines, err = s.logTail(ctx, ig, id); err != nil {
			return nil, err
		}
	}
	return map[string]any{"job": j.Name, "run": id, "status": r.Status, "lines": lines}, nil
}

// logTail is the last lines of a run's output, masked once more: the agent
// masks the secrets it knows, this what looks like one.
func (s *Server) logTail(ctx context.Context, ig igloos.Igloo, run string) ([]string, error) {
	agent, err := s.igloos.AgentOf(ig)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	lines := []string{}
	err = agent.LogStream(ctx, agentapi.JobUnit(run), time.Time{}, false, func(l agentapi.LogLine) error {
		text := agentapi.MaskLog(l.Msg)
		if r := []rune(text); len(r) > maxLogLine {
			text = string(r[:maxLogLine]) + " [cut]"
		}
		if lines = append(lines, text); len(lines) > agentapi.LogBacklog {
			lines = lines[1:]
		}
		return nil
	})
	if no := (*agentapi.Refused)(nil); errors.As(err, &no) {
		return nil, refuse(http.StatusNotFound, "no_log", "The log of this run is no longer in the igloo.")
	}
	return lines, err
}
