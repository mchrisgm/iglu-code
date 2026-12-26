package api

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/igloos"
	"github.com/mchrisgm/iglu-code/internal/proxmox"
)

// did is what a tool answered, which must not be a refusal.
func did[T any](t *testing.T, c *mcp.ClientSession, tool string, args map[string]any) T {
	t.Helper()
	var out T
	text, failed := used(t, c, tool, args)
	if err := json.Unmarshal([]byte(text), &out); failed || err != nil {
		t.Fatalf("%s %v = %s", tool, args, text)
	}
	return out
}

// not is what a tool said when it refused.
func not(t *testing.T, c *mcp.ClientSession, tool string, args map[string]any, words string) {
	t.Helper()
	if text, failed := used(t, c, tool, args); !failed || !strings.Contains(text, words) {
		t.Errorf("%s %v = %s, want a refusal with %q", tool, args, text, words)
	}
}

func TestAnAssistantCodesInItsPersonsIgloo(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	id := jobIglooOf(t, s, pool, "on")
	disk := agentapi.NewFakeDisk()
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent { return agentapi.Fake{Disk: disk} }
	everyone(t, s, pool, map[string]string{"ai.mcp": `"full"`, "ai.mcp_calls_per_minute": "600"})
	c := assistant(t, s, bob, "mcp", "mcp:work")
	if c.InitializeResult().Instructions != mcpWorkInstructions {
		t.Errorf("it is told %q", c.InitializeResult().Instructions)
	}
	if _, err := pool.Exec(t.Context(), "UPDATE igloos SET last_active_at = now() - interval '3 hours'"); err != nil {
		t.Fatal(err)
	}

	in := func(more map[string]any) map[string]any { more["igloo"] = "bobs-on"; return more }
	type file struct {
		Path, Text      string
		Size, Lines     int
		From_line       int `json:"from_line"`
		To_line         int `json:"to_line"`
		Replaced        int
		OnlyStartOfFile bool `json:"only_start_of_file"`
	}
	if got := did[file](t, c, "write_file", in(map[string]any{"path": "app/main.py", "content": "import os\nprint('one')\nprint('one')\n"})); got.Path != "/home/dev/work/app/main.py" || got.Size != 36 {
		t.Errorf("written %+v", got)
	}
	not(t, c, "edit_file", in(map[string]any{"path": "app/main.py", "old_text": "'one'", "new_text": "'two'"}), "2 times")
	if got := did[file](t, c, "edit_file", in(map[string]any{"path": "/home/dev/work/app/main.py", "old_text": "'one'", "new_text": "'two'", "all": true})); got.Replaced != 2 {
		t.Errorf("edited %+v", got)
	}
	if got := did[file](t, c, "read_file", in(map[string]any{"path": "~/work/app/main.py", "from_line": 2, "lines": 1})); got.Text != "print('two')\n" || got.From_line != 2 || got.To_line != 2 || got.Lines != 3 || got.OnlyStartOfFile {
		t.Errorf("read %+v", got)
	}
	if got := did[struct {
		Folder  string
		Entries []agentapi.FileEntry
	}](t, c, "list_files", in(map[string]any{})); got.Folder != "/home/dev/work" || len(got.Entries) != 2 || got.Entries[0].Name != "app" {
		t.Errorf("listed %+v", got)
	}
	//nolint:gosec // G101: a made-up password, which must not be read back
	did[file](t, c, "write_file", in(map[string]any{"path": ".env", "content": "DB=postgres://etl:hunter2@db/x\nMODE=dev\n"}))
	secret := did[file](t, c, "read_file", in(map[string]any{"path": ".env"}))
	if strings.Contains(secret.Text, "hunter2") {
		t.Errorf("a password is shown: %q", secret.Text)
	}
	not(t, c, "write_file", in(map[string]any{"path": ".env", "content": strings.Replace(secret.Text, "dev", "test", 1)}), "in place of a password")
	did[file](t, c, "edit_file", in(map[string]any{"path": ".env", "old_text": "MODE=dev", "new_text": "MODE=test"}))
	not(t, c, "read_file", in(map[string]any{"path": "/etc/passwd"}), "outside the igloo's home folder")
	not(t, c, "read_file", in(map[string]any{"path": "../../../etc/passwd"}), "outside the igloo's home folder")
	not(t, c, "read_file", in(map[string]any{"path": "nothing"}), "no such file")

	type command struct {
		Command, Result, Output, Then string
		Running                       bool
		Exit_code                     *int `json:"exit_code"`
		Next                          int64
	}
	if got := did[command](t, c, "run_command", in(map[string]any{"command": "python app/main.py", "folder": "app"})); got.Running || got.Result != "succeeded" || *got.Exit_code != 0 || !strings.Contains(got.Output, "Working in /home/dev/work/app") {
		t.Errorf("ran %+v", got)
	}
	if got := did[command](t, c, "run_command", in(map[string]any{"command": "exit 3"})); got.Result != "failed" || *got.Exit_code != 3 {
		t.Errorf("failed %+v", got)
	}
	server := did[command](t, c, "run_command", in(map[string]any{"command": "sleep 60", "wait_seconds": 0}))
	if !server.Running || server.Then == "" || server.Exit_code != nil {
		t.Errorf("still runs %+v", server)
	}
	if got := did[command](t, c, "stop_command", in(map[string]any{"command": server.Command})); got.Running || got.Result != "cancelled" {
		t.Errorf("stopped %+v", got)
	}
	if got := did[command](t, c, "command_output", in(map[string]any{"command": server.Command, "from": 0})); got.Running || !strings.Contains(got.Output, "Terminated") {
		t.Errorf("its output %+v", got)
	}
	not(t, c, "command_output", in(map[string]any{"command": "ls -la"}), "not a command line")
	not(t, c, "run_command", in(map[string]any{"command": "ls", "folder": "/home/dev"}), "the work folder")

	// What it did is use of the igloo, and in the audit log without its text.
	var active bool
	if err := pool.QueryRow(t.Context(), "SELECT last_active_at > now() - interval '1 minute' FROM igloos WHERE id = $1", id).Scan(&active); err != nil || !active {
		t.Errorf("counted as use: %v, %v", active, err)
	}
	var kept string
	if err := pool.QueryRow(t.Context(), "SELECT string_agg(details_json::text, ' ') FROM audit_events WHERE action = 'mcp.call'").Scan(&kept); err != nil || strings.Contains(kept, "import os") || strings.Contains(kept, "'two'") ||
		!strings.Contains(kept, "(36 bytes)") || !strings.Contains(kept, "python app/main.py") {
		t.Errorf("audited %s, %v", kept, err)
	}

	// The igloo's own rules come first.
	for settings, words := range map[string]string{`{"features.file_download": "approval"}`: "does not allow downloads", `{"features.file_download": "off"}`: "does not allow downloads"} {
		if _, err := pool.Exec(t.Context(), "UPDATE igloos SET settings_json = $1", settings); err != nil {
			t.Fatal(err)
		}
		for tool, args := range map[string]map[string]any{"run_command": {"command": "ls"}, "read_file": {"path": "notes.md"}, "write_file": {"path": "x", "content": "x"}, "list_files": {}} {
			not(t, c, tool, in(args), words)
		}
	}
	for change, words := range map[string]string{"status = 'stopped'": "is stopped", "network_cut_at = now()": "need a running igloo"} {
		if _, err := pool.Exec(t.Context(), `UPDATE igloos SET settings_json = '{"features.file_download": "on"}', status = 'running', network_cut_at = NULL`); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(t.Context(), "UPDATE igloos SET "+change); err != nil {
			t.Fatal(err)
		}
		not(t, c, "run_command", in(map[string]any{"command": "ls"}), words)
	}
	// Nobody works in somebody else's.
	dave := assistant(t, s, signIn(t, s, "microsoft", "dave"), "mcp", "mcp:work")
	not(t, dave, "run_command", map[string]any{"igloo": id, "command": "ls"}, "no igloo with that name")
}

// keepsStart is a mock agent that says what it was asked to run.
type keepsStart struct {
	agentapi.Fake
	got *agentapi.JobStart
}

func (k keepsStart) StartCommand(ctx context.Context, j agentapi.JobStart) error {
	*k.got = j
	return k.Fake.StartCommand(ctx, j)
}

func TestAnAssistantCodesInAWindowsIgloo(t *testing.T) {
	s, pool := authServer(t)
	bob := signIn(t, s, "microsoft", "bob")
	jobIglooOf(t, s, pool, "on")
	disk, started := agentapi.NewFakeDisk(), agentapi.JobStart{}
	s.igloos.Dial = func(netip.AddrPort, string, string) igloos.Agent {
		return keepsStart{agentapi.Fake{Disk: disk}, &started}
	}
	everyone(t, s, pool, map[string]string{"ai.mcp": `"full"`, "ai.mcp_calls_per_minute": "600"})
	if _, err := pool.Exec(t.Context(), "UPDATE igloos SET workspace_kind = 'vm_windows'"); err != nil {
		t.Fatal(err)
	}
	c := assistant(t, s, bob, "mcp", "mcp:work")
	in := func(more map[string]any) map[string]any { more["igloo"] = "bobs-on"; return more }

	if got := did[struct {
		Kind string `json:"workspace_kind"`
	}](t, c, "igloo_status", in(map[string]any{})); got.Kind != "vm_windows" {
		t.Errorf("the assistant is told that the igloo is %q", got.Kind)
	}
	type file struct{ Path, Folder, Text string }
	for _, name := range []string{`src\app.ps1`, "src/app.ps1", `C:\Users\iglu\work\src\app.ps1`, "c:/users/iglu/work/src/app.ps1", `~\work\src\app.ps1`} {
		if got := did[file](t, c, "write_file", in(map[string]any{"path": name, "content": name})); got.Path != `C:\Users\iglu\work\src\app.ps1` {
			t.Errorf("%s is %s", name, got.Path)
		}
		if got := did[file](t, c, "read_file", in(map[string]any{"path": name})); got.Text != name || got.Path != `C:\Users\iglu\work\src\app.ps1` {
			t.Errorf("%s has %+v", name, got)
		}
	}
	if got := did[file](t, c, "list_files", in(map[string]any{"folder": "~"})); got.Folder != `C:\Users\iglu` {
		t.Errorf("listed %+v", got)
	}
	for _, name := range []string{`C:\Windows\win.ini`, `..\..\..\Windows\win.ini`, `\\server\share\x`} {
		not(t, c, "read_file", in(map[string]any{"path": name}), "outside the igloo's home folder")
	}
	got := did[struct {
		Result string
		Code   int `json:"exit_code"`
	}](t, c, "run_command", in(map[string]any{"command": "exit 3", "folder": `C:\Users\iglu\work\src`}))
	if got.Result != "failed" || got.Code != 3 || started.Argv[0] != "powershell" || agentapi.CommandLine(started.Argv) != "exit 3" || started.Workdir != "/home/dev/work/src" {
		t.Errorf("ran %+v as %+v", got, started)
	}
}

func TestAnAssistantMakesAnIgloo(t *testing.T) {
	s, pool := authServer(t)
	alice := signIn(t, s, "microsoft", "alice")
	s.igloos = igloos.New(pool, proxmox.NewFake(9000), s.audit, nil, 20000, 29999)
	everyone(t, s, pool, map[string]string{"ai.mcp": `"full"`, "igloos.max_igloos": "3", "igloos.max_running_igloos": "3", "igloos.cores": "4", "igloos.allowed_templates": `["base"]`})
	if _, err := pool.Exec(t.Context(), "INSERT INTO templates (id, version, name, flavour, status, vmid) VALUES ('base', '1', 'Base', 'base', 'current', 9000)"); err != nil {
		t.Fatal(err)
	}
	c := assistant(t, s, alice, "mcp", "mcp:work")
	options := did[struct {
		Templates []struct{ ID, Kind string }
		Settings  []struct {
			Key            string
			Start, Allowed any
		}
		Counts struct{ Igloos int }
	}](t, c, "igloo_options", nil)
	i := slices.IndexFunc(options.Settings, func(s struct {
		Key            string
		Start, Allowed any
	}) bool {
		return s.Key == "igloos.cores"
	})
	if len(options.Templates) == 0 || i < 0 || options.Settings[i].Start == nil || options.Settings[i].Allowed == nil {
		t.Fatalf("options = %+v", options)
	}
	not(t, c, "create_igloo", map[string]any{"name": "from-chat", "template": options.Templates[0].ID, "settings": map[string]any{"igloos.cores": 4000}}, "igloos.cores")
	not(t, c, "create_igloo", map[string]any{"name": "From Chat", "template": options.Templates[0].ID}, "does not take these arguments")
	made := did[struct {
		Igloo   mcpIgloo
		Address string
	}](t, c, "create_igloo", map[string]any{"name": "from-chat", "template": options.Templates[0].ID, "description": "Made by an assistant"})
	if made.Igloo.Name != "from-chat" || made.Address != s.baseURL+"/igloos/"+made.Igloo.ID.String() {
		t.Errorf("made %+v", made)
	}
	if got := did[struct{ Description string }](t, c, "igloo_status", map[string]any{"igloo": "from-chat"}); got.Description != "Made by an assistant" {
		t.Errorf("status %+v", got)
	}
	not(t, c, "create_igloo", map[string]any{"name": "from-chat", "template": options.Templates[0].ID}, "already")
}
