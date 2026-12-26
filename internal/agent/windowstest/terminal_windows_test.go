package windowstest

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
)

var terminalAddress = net.JoinHostPort("127.0.0.1", strconv.Itoa(agentapi.AppPorts["terminal"]))

// escapes are what the terminal puts between the text, also in the middle of a word.
var escapes = regexp.MustCompile(`\x1b(\[[0-?]*[ -/]*[@-~]|\][^\a]*\a)`)

// typed opens the terminal in the browser as its page does. It waits for the first
// step to appear, types the second one, waits for the third, and so on, and gives
// what the terminal shows from the last step that it typed. The last step may be
// empty, for the shell to end.
func typed(t *testing.T, steps ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	ws, _, err := websocket.Dial(ctx, "ws://"+terminalAddress+"/ws", &websocket.DialOptions{Subprotocols: []string{"tty"}, HTTPHeader: http.Header{"Origin": {"http://" + terminalAddress}}}) //nolint:bodyclose // the library closes it
	must(t, err)
	defer func() { _ = ws.CloseNow() }()
	ws.SetReadLimit(1 << 20)
	hello, err := json.Marshal(map[string]any{"AuthToken": "", "columns": 200, "rows": 50})
	must(t, errors.Join(err, ws.Write(ctx, websocket.MessageBinary, hello)))
	raw, shown := "", ""
	for {
		_, b, err := ws.Read(ctx)
		if err != nil && (steps[0] != "" || ctx.Err() != nil) {
			t.Fatalf("the terminal ends, waiting for %q: %v\n%q", steps[0], err, shown)
		}
		if err != nil {
			return shown
		}
		if len(b) == 0 || b[0] != '0' {
			continue
		}
		raw += string(b[1:])
		shown = escapes.ReplaceAllString(raw, "")
		if steps[0] == "" || !regexp.MustCompile(steps[0]).MatchString(shown) {
			continue
		}
		if len(steps) == 1 {
			return shown
		}
		raw, shown = "", ""
		must(t, ws.Write(ctx, websocket.MessageBinary, []byte("0"+steps[1])))
		steps = steps[2:]
	}
}

// terminal tries PowerShell in the browser while nobody is signed in to the
// desktop (spec §12.15), and the recording of its commands (§12.13).
func terminal(t *testing.T, i *iglu, c *agentapi.Client, settings agentapi.Config) {
	t.Helper()
	ctx := t.Context()
	const prompt = `work>`
	t.Run("a terminal", func(t *testing.T) {
		_, err := c.ApplyApps(ctx, agentapi.AppsRequest{Apps: []string{"desktop", "terminal"}})
		must(t, err)
		until(t, 30*time.Second, "it does not answer", func() error {
			got, err := c.ApplyApps(ctx, agentapi.AppsRequest{Apps: []string{"desktop", "terminal"}})
			if err == nil && !slices.Equal(got.Apps, []agentapi.AppState{{App: "desktop", Active: true}, {App: "terminal", Active: true}}) {
				t.Log(got)
				err = errors.New("not all are active")
			}
			return err
		})
		got := typed(t, prompt, "'who='+$env:USERNAME; 'stage='+$env:STAGE; 'key='+$env:API_KEY; 'file='+(Get-Content C:\\ProgramData\\Iglu\\run\\personal\\KEY_FILE); 'end='+(1+1)\r", "end=2")
		for _, want := range []string{"who=iglu", "stage=dev", `key=s3cret & "quoted" %PATH%`, "file=s3cret in a file"} {
			if !strings.Contains(got, want) {
				t.Errorf("it lacks %s: %q", want, got)
			}
		}
		if strings.Contains(got, "recorded") {
			t.Errorf("it says that it records: %q", got)
		}
		if got := typed(t, prompt, "'admin='+([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole(544)\r", "admin=(True|False)"); !strings.Contains(got, "admin=False") {
			t.Errorf("the user has too many rights: %q", got)
		}
		if ws, _, err := websocket.Dial(ctx, "ws://"+terminalAddress+"/ws", &websocket.DialOptions{Subprotocols: []string{"tty"}, HTTPHeader: http.Header{"Origin": {"https://evil.example"}}}); err == nil { //nolint:bodyclose // the library closes it
			_, _, err = ws.Read(ctx)
			t.Errorf("a website on the desktop opens it: %v", err)
		}
		typed(t, prompt, "Start-Sleep 80\r", "80", "\x03", prompt, "'still='+(2+2)\r", "still=4", "exit\r", "") // Ctrl+C
	})

	t.Run("typed commands are recorded", func(t *testing.T) {
		settings.CommandAudit = true
		_, err := c.ApplyConfig(ctx, settings)
		must(t, err)
		if got := typed(t, prompt, "cmd /c 'exit 7'\r", prompt, "cd ..\r", "iglu>", "echo 's3cret in a file' --password=hunter2\r", "iglu>", "Get-Item nothing-here\r", "iglu>", "exit\r", ""); strings.Contains(got, "rror") {
			t.Errorf("the hook fails: %q", got)
		}
		want := []agentapi.CommandEvent{{Command: "cmd /c 'exit 7'", ExitCode: 7, Dir: agentapi.WindowsHome + `\work`}, {Command: "cd ..", Dir: agentapi.WindowsHome + `\work`},
			{Command: "echo '" + agentapi.Masked + "' --password=" + agentapi.Masked, Dir: agentapi.WindowsHome}, {Command: "Get-Item nothing-here", ExitCode: 1, Dir: agentapi.WindowsHome}, {Command: "exit", Dir: agentapi.WindowsHome}}
		var got []agentapi.CommandEvent
		until(t, 30*time.Second, "they do not arrive", func() error {
			i.mu.Lock()
			defer i.mu.Unlock()
			if got = i.commands; len(got) < len(want) {
				return errors.New("some are missing")
			}
			return nil
		})
		for n, e := range got {
			if time.Since(e.At) > 2*time.Minute || !strings.HasPrefix(e.TTY, "terminal ") {
				t.Errorf("a command has %+v", e)
			}
			got[n] = agentapi.CommandEvent{Command: e.Command, ExitCode: e.ExitCode, Dir: e.Dir}
		}
		if !slices.Equal(got, want) {
			t.Errorf("recorded:\n%+v\nnot\n%+v", got, want)
		}
		if got := powershell(t, "'only this'"); got != "only this" {
			t.Errorf("a script prints %q", got)
		}
	})
}

// listener is the process that serves the terminal, if any.
func listener(t *testing.T) string {
	t.Helper()
	return powershell(t, "(Get-NetTCPConnection -State Listen | Where-Object LocalPort -eq "+strconv.Itoa(agentapi.AppPorts["terminal"])+").OwningProcess")
}
