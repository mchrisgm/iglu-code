package hosting

import (
	"bytes"
	"html/template"
	"net/http"
	"strconv"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// The edge's own pages, for viewers of a site that is not live (spec §24.6).
// They are self-contained: a site's origin serves none of Iglu's files.
const frame = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{block "title" .}}{{end}} · Iglu</title>{{block "head" .}}{{end}}
<style>
body{margin:0;min-height:100vh;display:grid;place-items:center;background:#f8fafd;color:#0b1e33;font:16px/1.5 system-ui,sans-serif}
main{max-width:28rem;margin:1.5rem;padding:2rem;background:#fff;border:1px solid #dde5ec;border-radius:12px}
h1{margin:0 0 .5rem;font-size:1.375rem;line-height:1.3}p{margin:0 0 1rem;color:#5e7186}
a{display:inline-block;padding:.625rem 1rem;border-radius:8px;background:#0b1e33;color:#fff;text-decoration:none;font-weight:500}
a:focus-visible{outline:3px solid #2c8fc0;outline-offset:2px}
</style></head><body><main>{{block "body" .}}{{end}}</main></body></html>`

func page(body string) *template.Template {
	return template.Must(template.Must(template.New("page").Parse(frame)).Parse(body))
}

var (
	pageNotFound = page(`{{define "title"}}Nothing here{{end}}{{define "body"}}<h1>There is nothing here</h1>
<p>No site has this name, or it is not shared with you. Check the address, or ask whoever sent it to share it with you.</p>
<a href="{{.Iglu}}/">Go to Iglu</a>{{end}}`)

	pageAsleep = page(`{{define "title"}}{{.Name}} is asleep{{end}}{{define "body"}}<h1>This app is asleep</h1>
<p>{{.Name}} runs in an igloo that is stopped just now. It comes back when its owner starts the igloo.</p>{{end}}`)

	pageWaking = page(`{{define "title"}}Waking {{.Name}}{{end}}{{define "head"}}<meta http-equiv="refresh" content="5">{{end}}
{{define "body"}}<h1>This app is asleep. Waking it up…</h1><p>{{.Name}}'s igloo is starting. This page tries again every few seconds.</p>{{end}}`)

	pageStarting = page(`{{define "title"}}{{.Name}} is starting{{end}}{{define "head"}}<meta http-equiv="refresh" content="5">{{end}}
{{define "body"}}<h1>{{.Name}} is starting</h1><p>Nothing answers yet. This page tries again every few seconds.</p>{{end}}`)

	pageDown = page(`{{define "title"}}{{.Name}} is down{{end}}{{define "head"}}<meta http-equiv="refresh" content="15">{{end}}
{{define "body"}}<h1>{{.Name}} is not answering</h1><p>Its igloo runs, but nothing answers on the site's port. Its owner has been shown this too.</p>{{end}}`)

	pageBusy = page(`{{define "title"}}{{.Name}} is busy{{end}}{{define "head"}}<meta http-equiv="refresh" content="30">{{end}}
{{define "body"}}<h1>This file is large, and others are being sent</h1><p>This page tries again in 30 seconds.</p>{{end}}`)

	pagePaused = page(`{{define "title"}}{{.Name}} is paused{{end}}{{define "body"}}<h1>{{.Name}} is paused</h1>
<p>Its owner has taken it offline for now.</p>{{end}}`)

	pageSuspended = page(`{{define "title"}}{{.Name}} is suspended{{end}}{{define "body"}}<h1>{{.Name}} is suspended</h1>
<p>It is offline while Iglu's administrators or its igloo's rules hold it.</p>{{end}}`)

	pageEnded = page(`{{define "title"}}{{.Name}} has ended{{end}}{{define "body"}}<h1>{{.Name}} has ended</h1>
<p>This site is no longer shared.</p>{{end}}`)
)

func render(w http.ResponseWriter, status int, t *template.Template, data map[string]string) {
	var body bytes.Buffer
	if err := t.Execute(&body, data); err != nil {
		http.Error(w, http.StatusText(status), status)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Length", strconv.Itoa(body.Len()))
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

var mockSite = page(`{{define "title"}}{{.Name}}{{end}}{{define "body"}}<h1 data-tour="site-mock">{{.Name}}</h1>
<p>This is mock mode, so no app runs here. A real igloo's app answers at this address.</p>
<p>You asked for <code>{{.Path}}</code>{{if .Viewer}} as {{.Viewer}}{{end}}.</p>{{end}}`)

// Mock stands in for a site's app in mock mode (spec §30): a page naming the
// site, the path asked for and, when the site asks for it, the viewer.
func Mock(site store.Site, _ store.Igloo) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		render(w, http.StatusOK, mockSite, map[string]string{"Name": site.Name, "Path": r.URL.Path, "Viewer": r.Header.Get("X-Iglu-Viewer")})
	})
}
