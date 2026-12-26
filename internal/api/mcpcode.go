package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/downloads"
	"github.com/mchrisgm/iglu-code/internal/identity"
	"github.com/mchrisgm/iglu-code/internal/igloos"
)

// The tools with which an assistant makes an igloo and works in it as its
// person (extension spec §53).

func iglooOptionsTool(s *Server, ctx context.Context, session identity.Session, _ noArguments) (any, error) {
	type template struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Kind        string   `json:"kind"`
		Status      string   `json:"status"`
		Apps        []string `json:"apps"`
		Allowed     bool     `json:"allowed"`
	}
	choices, err := handled[struct {
		Templates []template
		Languages []struct {
			Lang     string `json:"lang"`
			Default  string `json:"default,omitempty"`
			Versions []struct {
				Version string `json:"version"`
				Status  string `json:"status"`
			} `json:"versions"`
		}
		Fields []struct {
			Key, Label, Help, Unit string
			Allowed                []string
		}
		Counts struct {
			Igloos     int `json:"igloos"`
			MaxIgloos  int `json:"max_igloos"`
			Running    int `json:"running"`
			MaxRunning int `json:"max_running"`
		}
	}](ctx, s.GetIglooChoices, GetIglooChoicesResponseObject.VisitGetIglooChoicesResponse, GetIglooChoicesRequestObject{})
	if err != nil {
		return nil, err
	}
	start, err := handled[struct{ Settings map[string]any }](ctx, s.ValidateSettings, ValidateSettingsResponseObject.VisitValidateSettingsResponse,
		ValidateSettingsRequestObject{Body: &ValidateSettingsJSONRequestBody{Settings: map[string]any{}}})
	if err != nil {
		return nil, err
	}
	ents, err := s.entitlements.For(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	type setting struct {
		Key     string          `json:"key"`
		Label   string          `json:"label"`
		Help    string          `json:"help"`
		Unit    string          `json:"unit,omitempty"`
		Values  []string        `json:"values,omitempty"`
		Start   any             `json:"start"`
		Allowed json.RawMessage `json:"allowed,omitempty"`
	}
	settings := make([]setting, len(choices.Fields))
	for i, f := range choices.Fields {
		settings[i] = setting{Key: f.Key, Label: f.Label, Help: f.Help, Unit: f.Unit, Values: f.Allowed, Start: start.Settings[f.Key], Allowed: ents[f.Key].Value}
	}
	return map[string]any{
		"templates": slices.DeleteFunc(choices.Templates, func(t template) bool { return !t.Allowed || t.Status == "blocked" }),
		"languages": choices.Languages, "settings": settings, "counts": choices.Counts,
	}, nil
}

func createIglooTool(s *Server, _ context.Context, _ identity.Session, in struct {
	Name        string `json:"name" jsonschema:"Lower-case letters, digits and hyphens. No other igloo of the person's may have it."`
	Template    string `json:"template" jsonschema:"The id of a template from igloo_options."`
	Description string `json:"description,omitempty" jsonschema:"What the igloo is for."`
	Repos       []struct {
		Provider string `json:"provider" jsonschema:"Where the repository is."`
		Repo     string `json:"repo" jsonschema:"Its full name, such as team/app. The operation listRepos lists the person's."`
		Branch   string `json:"branch,omitempty" jsonschema:"The branch to check out. Its default branch when left out."`
	} `json:"repos,omitempty" jsonschema:"Repositories to clone into the work folder. Left out, the igloo starts empty."`
	Settings  map[string]any    `json:"settings,omitempty" jsonschema:"Settings by their key from igloo_options, for those that must differ from their starting value."`
	Languages map[string]string `json:"languages,omitempty" jsonschema:"Versions by language, from igloo_options. Left out, the igloo gets every language's default."`
	Project   string            `json:"project,omitempty" jsonschema:"The id of the project that the igloo is for."`
}) (mcpPlan, error) {
	body := CreateIglooJSONRequestBody{Name: in.Name, TemplateId: in.Template, Description: optional(in.Description), Settings: in.Settings}
	if body.Settings == nil {
		body.Settings = map[string]any{}
	}
	if in.Languages != nil {
		body.Runtimes = &in.Languages
	}
	if len(in.Repos) > 0 {
		repos := make([]CloneRequest, len(in.Repos))
		for i, r := range in.Repos {
			repos[i] = CloneRequest{Provider: SourceProvider(r.Provider), Repo: r.Repo, Branch: optional(r.Branch)}
		}
		body.Repos = &repos
	}
	if in.Project != "" {
		id, err := uuid.Parse(in.Project)
		if err != nil {
			return mcpPlan{}, refuse(http.StatusBadRequest, "bad_arguments", "project is a project's id, which the operation listProjects gives.")
		}
		body.Project = &id
	}
	return mcpPlan{do: func(ctx context.Context) (any, error) {
		got, err := handled[mcpIgloo](ctx, s.CreateIgloo, CreateIglooResponseObject.VisitCreateIglooResponse, CreateIglooRequestObject{Body: &body})
		return map[string]any{"igloo": got, "address": s.address(ctx) + "/igloos/" + got.ID.String()}, err
	}}, nil
}

// inWork is the end of the descriptions of the tools that take a path.
const inWork = " A path is relative to the work folder /home/dev/work, or begins with /home/dev/. In a Windows igloo those are " + agentapi.WindowsHome + `\work and ` + agentapi.WindowsHome + `\.`

const devHome = "/home/dev"

// inHome is a path in an igloo as the agent takes it, in both kinds of igloo:
// relative to dev's home, with slashes.
func inHome(p string) (string, error) {
	if rest, tilde := strings.CutPrefix(p, "~"); tilde && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
		p = devHome + strings.ReplaceAll(rest, `\`, "/")
	}
	full := agentapi.InWork(p)
	if full == devHome {
		return ".", nil
	}
	rel, ok := strings.CutPrefix(full, devHome+"/")
	if !ok || strings.ContainsRune(rel, 0) {
		return "", refuse(http.StatusBadRequest, "bad_path", "%s is outside the igloo's home folder. Files elsewhere are reached with run_command.", truncate(p, 200))
	}
	return rel, nil
}

// atHome is a path in an igloo's home as the programs in it have it.
func atHome(ig igloos.Igloo, rel string) string {
	if ig.WorkspaceKind == igloos.KindWindowsVM {
		return strings.ReplaceAll(path.Join(agentapi.WindowsHome, rel), "/", `\`)
	}
	return path.Join(devHome, rel)
}

// workIn is the agent of one of the person's own igloos, for an assistant that
// works in it, and counts it as used.
func (s *Server) workIn(ctx context.Context, named string) (igloos.Igloo, igloos.Agent, error) {
	one, err := s.ownIgloo(ctx, named)
	if err != nil {
		return igloos.Igloo{}, nil, err
	}
	ig, err := s.igloos.Get(ctx, one.ID.String())
	switch {
	case err != nil:
		return ig, nil, err
	case ig.Status != "running" || ig.Ip == nil || ig.NetworkCutAt.Valid:
		return ig, nil, refuse(http.StatusConflict, "not_running", "%s is %s. Files and commands need a running igloo.", ig.Name, ig.Status)
	case downloads.LevelOf(ig.SettingsJson) != "on": // what an assistant reads leaves the igloo
		return ig, nil, refuse(http.StatusForbidden, "download_off", "%s does not allow downloads without approval, so an assistant may not work in it.", ig.Name)
	}
	agent, err := s.igloos.AgentOf(ig)
	if err == nil {
		err = s.igloos.Used(ctx, ig)
	}
	return ig, agent, err
}

// agentSaid is an agent's refusal in words for an assistant.
func agentSaid(ctx context.Context, err error) error {
	no, ok := errors.AsType[*agentapi.Refused](err)
	switch {
	case err == nil:
		return nil
	case !ok:
		slog.WarnContext(ctx, "an igloo's agent did not answer an assistant", "event", "mcp.agent_failed", "error", err.Error())
		return refusedErr{agentUnanswered}
	case no.Status == http.StatusNotFound && strings.HasPrefix(no.Message, "404 page"):
		return refuse(http.StatusConflict, "agent_old", "This igloo's agent is too old for that. Iglu updates it by itself; an admin sees how far that is in Admin.")
	case no.Status/100 == 5 && no.Status != http.StatusInsufficientStorage:
		return refusedErr{agentUnanswered}
	}
	code := map[int]string{http.StatusNotFound: "not_found", http.StatusForbidden: "forbidden", http.StatusConflict: "conflict"}[no.Status]
	if code == "" {
		code = "bad_arguments"
	}
	return refuse(no.Status, code, "Nothing was done: %s.", strings.TrimSuffix(no.Message, "."))
}

func listFilesTool(s *Server, ctx context.Context, _ identity.Session, in struct {
	Igloo  string `json:"igloo" jsonschema:"The igloo's name or id."`
	Folder string `json:"folder,omitempty" jsonschema:"The folder. The work folder when left out."`
}) (any, error) {
	rel, err := inHome(in.Folder)
	if err != nil {
		return nil, err
	}
	ig, agent, err := s.workIn(ctx, in.Igloo)
	if err != nil {
		return nil, err
	}
	list, err := agent.Files(ctx, rel)
	if err != nil {
		return nil, agentSaid(ctx, err)
	}
	return map[string]any{"folder": atHome(ig, rel), "entries": list.Entries, "truncated": list.Truncated}, nil
}

func readFileTool(s *Server, ctx context.Context, _ identity.Session, in struct {
	Igloo    string `json:"igloo" jsonschema:"The igloo's name or id."`
	Path     string `json:"path" jsonschema:"The file."`
	FromLine int    `json:"from_line,omitempty" jsonschema:"The first line to read, from 1."`
	Lines    int    `json:"lines,omitempty" jsonschema:"How many lines to read. 2000 when left out."`
}) (any, error) {
	rel, err := inHome(in.Path)
	if err != nil {
		return nil, err
	}
	ig, agent, err := s.workIn(ctx, in.Igloo)
	if err != nil {
		return nil, err
	}
	f, err := agent.File(ctx, rel)
	if err != nil {
		return nil, agentSaid(ctx, err)
	}
	if f.Binary {
		return nil, refuse(http.StatusConflict, "binary", "%s is not a text file. It has %d bytes.", atHome(ig, rel), f.Size)
	}
	lines := strings.SplitAfter(agentapi.MaskLog(f.Text), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	most := in.Lines
	if most == 0 {
		most = 2000
	}
	from := min(max(in.FromLine, 1)-1, len(lines))
	to := min(from+most, len(lines))
	return map[string]any{"path": atHome(ig, rel), "size": f.Size, "from_line": from + 1, "to_line": to, "lines": len(lines), "text": strings.Join(lines[from:to], ""),
		"only_start_of_file": f.Truncated}, nil
}

func (s *Server) changeFile(ctx context.Context, igloo, named string, c agentapi.FileChange) (mcpPlan, error) {
	rel, err := inHome(named)
	if err != nil {
		return mcpPlan{}, err
	}
	// What read_file left out must not replace what it stands for.
	if strings.Contains(c.New, agentapi.Masked) {
		return mcpPlan{}, refuse(http.StatusBadRequest, "masked", "Nothing was changed: the new text has %s, which read_file shows in place of a password or token. Change only the lines around it with edit_file.", agentapi.Masked)
	}
	c.Path = rel
	return mcpPlan{do: func(ctx context.Context) (any, error) {
		ig, agent, err := s.workIn(ctx, igloo)
		if err != nil {
			return nil, err
		}
		got, err := agent.ChangeFile(ctx, c)
		out := map[string]any{"path": atHome(ig, got.Path), "size": got.Size}
		if got.Replaced > 0 {
			out["replaced"] = got.Replaced
		}
		return out, agentSaid(ctx, err)
	}}, nil
}

func writeFileTool(s *Server, ctx context.Context, _ identity.Session, in struct {
	Igloo   string `json:"igloo" jsonschema:"The igloo's name or id."`
	Path    string `json:"path" jsonschema:"The file."`
	Content string `json:"content" jsonschema:"All of the file's text."`
}) (mcpPlan, error) {
	return s.changeFile(ctx, in.Igloo, in.Path, agentapi.FileChange{New: in.Content})
}

func editFileTool(s *Server, ctx context.Context, _ identity.Session, in struct {
	Igloo   string `json:"igloo" jsonschema:"The igloo's name or id."`
	Path    string `json:"path" jsonschema:"The file."`
	OldText string `json:"old_text" jsonschema:"The text to replace, exactly as it is in the file, with its spaces and line breaks."`
	NewText string `json:"new_text" jsonschema:"The text to put there."`
	All     bool   `json:"all,omitempty" jsonschema:"Replace it everywhere in the file."`
}) (mcpPlan, error) {
	return s.changeFile(ctx, in.Igloo, in.Path, agentapi.FileChange{Old: in.OldText, New: in.NewText, All: in.All})
}

// commandWait is how long a call waits for a command when the assistant does
// not say. Many assistants give a tool one minute.
const commandWait = 45

func runCommandTool(s *Server, _ context.Context, session identity.Session, in struct {
	Igloo          string `json:"igloo" jsonschema:"The igloo's name or id."`
	Command        string `json:"command" jsonschema:"The command line, for bash, or for Windows PowerShell 5.1 in a Windows igloo."`
	Folder         string `json:"folder,omitempty" jsonschema:"Where to run it: the work folder, or one in it."`
	TimeoutMinutes int    `json:"timeout_minutes,omitempty" jsonschema:"When to end it if it still runs. 10 when left out."`
	WaitSeconds    *int   `json:"wait_seconds,omitempty" jsonschema:"How long this call waits for the end. 45 when left out. Use a few seconds for a server that is to keep running."`
}) (mcpPlan, error) {
	rel, err := inHome(in.Folder)
	if err != nil {
		return mcpPlan{}, err
	}
	start := agentapi.JobStart{ID: uuid.NewString(), Workdir: path.Join(devHome, rel), TimeoutSeconds: 600}
	if in.TimeoutMinutes > 0 {
		start.TimeoutSeconds = in.TimeoutMinutes * 60
	}
	return mcpPlan{do: func(ctx context.Context) (any, error) {
		ig, agent, err := s.workIn(ctx, in.Igloo)
		if err != nil {
			return nil, err
		}
		start.Argv = agentapi.ShellCommand(ig.WorkspaceKind == igloos.KindWindowsVM, in.Command)
		if err := agentapi.CheckJobCommand(start.Argv, start.Workdir, nil); err != nil {
			return nil, refuse(http.StatusBadRequest, "bad_arguments", "Nothing was run: %s.", err.Error())
		}
		start.MemoryBytes = igloos.JobMemory(ig.SettingsJson)
		if start.KeepLogDays, err = s.keepLogDays(ctx, session.UserID); err != nil {
			return nil, err
		}
		if err := agent.StartCommand(ctx, start); err != nil {
			return nil, agentSaid(ctx, err)
		}
		return awaitCommand(ctx, agent, start.ID, 0, in.WaitSeconds)
	}}, nil
}

// keepLogDays is how long the igloos of owner keep the output of what ran in
// them: as long as jobs' logs, which are beside it. 0 keeps all of it, for a
// legal hold.
func (s *Server) keepLogDays(ctx context.Context, owner string) (int, error) {
	list, err := s.igloos.Of(ctx, owner)
	if err != nil || slices.ContainsFunc(list, func(ig igloos.Igloo) bool { return ig.LegalHold }) {
		return 0, err
	}
	days := 30
	if s.settings != nil {
		err = s.settings.Decode("jobs.log_retention_days", &days)
	}
	return days, err
}

type commandArgument struct {
	Igloo   string `json:"igloo" jsonschema:"The igloo's name or id."`
	Command string `json:"command" jsonschema:"The command's id, which run_command gave."`
}

func commandOutputTool(s *Server, ctx context.Context, _ identity.Session, in struct {
	commandArgument
	From        int64 `json:"from,omitempty" jsonschema:"Where to go on: next of the last answer. From the start when left out."`
	WaitSeconds *int  `json:"wait_seconds,omitempty" jsonschema:"How long to wait for the command to end. 45 when left out."`
}) (any, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	_, agent, err := s.workIn(ctx, in.Igloo)
	if err != nil {
		return nil, err
	}
	return awaitCommand(ctx, agent, in.Command, in.From, in.WaitSeconds)
}

func (c commandArgument) check() error {
	if !agentapi.JobRunID.MatchString(c.Command) {
		return refuse(http.StatusBadRequest, "bad_arguments", "command is the id that run_command gave, not a command line.")
	}
	return nil
}

// awaitCommand reads a command's output once it has ended, or wait seconds
// are over.
func awaitCommand(ctx context.Context, agent igloos.Agent, id string, from int64, wait *int) (any, error) {
	seconds := commandWait
	if wait != nil {
		seconds = *wait
	}
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	for pause := 100 * time.Millisecond; ; pause = min(2*pause, 2*time.Second) {
		st, err := agent.CommandState(ctx, id, from)
		if err != nil {
			return nil, agentSaid(ctx, err)
		}
		left := time.Until(deadline)
		if !st.Running || left <= 0 {
			out := struct {
				Command string `json:"command"`
				agentapi.CommandState
				Then string `json:"then,omitempty"`
			}{Command: id, CommandState: st}
			if st.Running {
				out.Then = "It still runs. Call command_output with this command, and from set to next."
			}
			return out, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(pause, left)):
		}
	}
}

func stopCommandTool(s *Server, _ context.Context, _ identity.Session, in commandArgument) (mcpPlan, error) {
	if err := in.check(); err != nil {
		return mcpPlan{}, err
	}
	return mcpPlan{do: func(ctx context.Context) (any, error) {
		_, agent, err := s.workIn(ctx, in.Igloo)
		if err != nil {
			return nil, err
		}
		if err := agent.StopCommand(ctx, in.Command); err != nil {
			return nil, agentSaid(ctx, err)
		}
		return awaitCommand(ctx, agent, in.Command, 0, new(15))
	}}, nil
}
