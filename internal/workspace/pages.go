package workspace

import (
	"html/template"
	"net/http"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/agentapi"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// The workspace host's own pages, for when there is nothing to proxy to.
// They are self-contained: the workspace origin serves none of Iglu's files.
const frame = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{block "title" .}}{{end}} · Iglu</title>{{block "head" .}}{{end}}
<style>
body{margin:0;min-height:100vh;display:grid;place-items:center;background:#f8fafd;color:#0b1e33;font:16px/1.5 system-ui,sans-serif}
main{max-width:28rem;margin:1.5rem;padding:2rem;background:#fff;border:1px solid #dde5ec;border-radius:12px}
h1{margin:0 0 .5rem;font-size:1.375rem;line-height:1.3}h2{margin:0 0 .5rem;font-size:1rem}code{overflow-wrap:anywhere}ul{margin:0 0 1rem;padding-left:1.25rem}p{margin:0 0 1rem;color:#5e7186}
a,button{display:inline-block;padding:.625rem 1rem;border:0;border-radius:8px;background:#0b1e33;color:#fff;font:inherit;text-decoration:none;font-weight:500}
textarea{box-sizing:border-box;width:100%;font:.875rem/1.5 ui-monospace,monospace}
a:focus-visible,button:focus-visible{outline:3px solid #2c8fc0;outline-offset:2px}
</style></head><body><main>{{block "body" .}}{{end}}</main></body></html>`

func page(body string) *template.Template {
	return template.Must(template.Must(template.New("page").Parse(frame)).Parse(body))
}

var (
	notFound = page(`{{define "title"}}Nothing to open{{end}}{{define "body"}}<h1>Nothing to open here</h1>
<p>This workspace does not exist, is not yours, or your sign-in to it ended. Open it again from Iglu.</p>
<a href="{{.Iglu}}/">Go to Iglu</a>{{end}}`)

	notRunning = page(`{{define "title"}}{{.Name}}{{end}}{{define "head"}}{{if not (or (eq .Status "stopped") (eq .Status "saved") (eq .Status "archived"))}}<meta http-equiv="refresh" content="5">{{end}}{{end}}
{{define "body"}}{{if .Session}}<h1>{{.Name}} is not running</h1><p>It is {{.Status}} just now, and only its owner starts it.</p>
<a href="{{.Session}}">Go to the session</a>{{else if or (eq .Status "stopped") (eq .Status "saved") (eq .Status "archived")}}<h1>{{.Name}} is {{.Status}}</h1>
<p>Start it from your dashboard, then open it again.</p><a href="{{.Dashboard}}">Start it?</a>
{{else}}<h1>{{.Name}} is not ready</h1><p>It is {{.Status}} just now. This page tries again every few seconds.</p>
<a href="{{.Dashboard}}">Go to the dashboard</a>{{end}}{{end}}`)

	starting = page(`{{define "title"}}{{.Name}}{{end}}{{define "head"}}<meta http-equiv="refresh" content="3">{{end}}
{{define "body"}}<h1>Your {{.App}} is starting</h1><p>You get one of your own in {{.Name}}. This page opens it as soon as it is there.</p>{{end}}`)

	unreachable = page(`{{define "title"}}Can’t reach {{.Name}}{{end}}{{define "body"}}<h1>Can’t reach {{.Name}}</h1>
<p>Its workspace is not answering. It may still be starting; try again in a moment.</p>
<a href="">Try again</a>{{end}}`)
)

var blocked = page(`{{define "title"}}Not available{{end}}{{define "body"}}<h1>Not available here</h1>
<p>{{.Why}}</p>{{end}}`)

var mockPage = page(`{{define "title"}}{{.Name}}{{end}}{{define "head"}}<script src="{{.Up}}__iglu/together.js" defer></script>{{end}}{{define "body"}}<h1 data-tour="workspace-mock">{{.Name}}</h1>
<p>This is mock mode, so no app runs here. A real igloo shows its {{.App}} at this address.</p>
<p>You asked for <code>{{.Path}}</code>.</p>
{{with .Note}}<form method="post" data-tour="workspace-mock-note"><h2><label for="note">notes.md, open in everybody’s editor</label></h2>
<textarea id="note" name="note" rows="5" maxlength="4000"{{if .Reads}} readonly{{end}}>{{.Text}}</textarea>
{{if .Reads}}<p>You watch, so your editor only shows it.</p>{{else}}<p><button>Save notes.md</button></p>{{end}}</form>{{end}}
{{with .Editor}}<h2>In the editor’s Iglu panel</h2>
<ul>{{if .CommandsRecorded}}<li>Status bar: Commands recorded</li>{{end}}
{{range .Sources}}<li>Data: {{.Name}} ({{.Environment}}, {{.Mode}}, {{.Status}})</li>{{else}}<li>No data sources are attached.</li>{{end}}
{{range .Ports}}<li>Port {{.Port}}: {{.Process}}</li>{{end}}
{{range .Sites}}<li>Site {{.Name}}: {{.State}}</li>{{end}}
{{range .Tutorials}}<li>Tutorial: {{.Title}}</li>{{end}}</ul>
<p>To try the real extension or sidebar against it, set <code>IGLU_AGENT_SOCKET={{$.Socket}}</code> where the server runs.</p>{{end}}{{end}}`)

// MockApp is what a mock app's page shows beside the igloo's name.
type MockApp struct {
	Editor *agentapi.EditorInfo // what the editor socket holds, if any
	Socket string
	Note   *MockNote
}

// MockNote is the file that a session has open together. Who Reads cannot
// change it.
type MockNote struct {
	Text  string
	Reads bool
}

// Mock stands in for an igloo's app in mock mode (spec §30): a page naming the
// igloo and the path asked for, with who else is there.
func Mock(ig store.Igloo, app string, shown MockApp) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		renderAs(w, http.StatusOK, mockPage, map[string]any{"Name": ig.Name, "App": appNames[app], "Path": r.URL.Path, "Editor": shown.Editor, "Socket": shown.Socket,
			"Note": shown.Note, "Up": strings.Repeat("../", strings.Count(r.URL.Path, "/")-1)}, "script-src 'self'; connect-src 'self'; ")
	})
}

// Starting answers a guest whose own app does not run yet.
func Starting(w http.ResponseWriter, ig store.Igloo, app string) {
	render(w, http.StatusServiceUnavailable, starting, map[string]string{"Name": ig.Name, "App": map[string]string{"vscode": "editor", "terminal": "terminal"}[app]})
}

// appNames are the apps as people know them.
var appNames = map[string]string{"vscode": "code-server", "jupyterlab": "JupyterLab", "rstudio": "RStudio", "terminal": "terminal"}
