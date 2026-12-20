package status

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

var (
	//go:embed page.html
	pageHTML string
	//go:embed page.css
	pageCSS string

	page = template.Must(template.New("status").Funcs(template.FuncMap{
		"summary": func(s State) string { return summaries[s] },
		"word":    func(s State) string { return words[s] },
		"icon":    func(s State) string { return icons[s] },
		"when":    when,
		"date":    func(t time.Time) string { return t.UTC().Format("2 Jan 2006") },
		"dayWord": func(s State) string { return cmp.Or(words[s], "Not measured") },
		"uptime": func(u *float64) string {
			if u == nil {
				return "Not measured yet"
			}
			return strconv.FormatFloat(math.Floor(*u*100)/100, 'f', 2, 64) + "% up over 90 days"
		},
		"daysSummary": daysSummary,
		"kindWord":    kindWord,
		"span":        span,
		"markdown":    Markdown,
		"affects":     func([]string) string { return "" }, // replaced per page
	}).Parse(pageHTML))

	// StyleHash is the page's inline style for its Content-Security-Policy.
	StyleHash = func() string {
		sum := sha256.Sum256([]byte(pageCSS))
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}()
)

var (
	summaries = map[State]string{
		Operational: "Iglu is working normally.",
		Maintenance: "Some parts of Iglu are under maintenance.",
		Degraded:    "Some parts of Iglu are slow or partly working.",
		Outage:      "Some parts of Iglu are not working.",
	}
	words = map[State]string{Operational: "Working", Maintenance: "Maintenance", Degraded: "Degraded", Outage: "Down"}
	// The design system's icons: a status is an icon and a word, never colour alone.
	icons = map[State]string{
		Operational: "M3.5 8.5l3 3 6-7",
		Maintenance: "M8 14A6 6 0 1 0 8 2a6 6 0 0 0 0 12zM8 7.5v3.5M8 5v.1",
		Degraded:    "M8 2.5 14 13H2zM8 6.5v3M8 11.2v.1",
		Outage:      "M8 2.5 14 13H2zM8 6.5v3M8 11.2v.1",
	}
)

type links struct{ JSON, Feed string }

// Render writes the page. signedOut shows only a request to sign in.
func Render(w io.Writer, s Status, signedOut bool) error {
	return render(w, s, signedOut, false)
}

// RenderStatic writes the page for the static copy, with links to the copy's
// own status.json and feed.atom beside it.
func RenderStatic(w io.Writer, s Status) error { return render(w, s, false, true) }

func render(w io.Writer, s Status, signedOut, static bool) error {
	names := map[string]string{}
	for _, c := range s.Components {
		names[c.ID] = c.Name
	}
	t, err := page.Clone()
	if err != nil {
		return err
	}
	t.Funcs(template.FuncMap{"affects": func(ids []string) string {
		var out []string
		for _, id := range ids {
			out = append(out, cmp.Or(names[id], id))
		}
		if len(out) == 0 {
			return "Iglu"
		}
		return strings.Join(out, ", ")
	}})
	var buf bytes.Buffer
	err = t.Execute(&buf, struct {
		CSS               template.CSS
		Status            Status
		SignedOut, Static bool
		Links             links
	}{template.CSS(pageCSS), s, signedOut, static, map[bool]links{false: {"/status.json", "/status/feed.atom"}, true: {"status.json", "feed.atom"}}[static]}) //nolint:gosec // G203: our own embedded stylesheet, not input
	if err != nil {
		return err
	}
	_, err = w.Write(buf.Bytes())
	return err
}

func when(t time.Time) string { return t.UTC().Format("2 Jan 2006, 15:04 MST") }

// daysSummary says in words what the day bars show.
func daysSummary(days []Day) string {
	count := map[State]int{}
	for _, d := range days {
		count[d.State]++
	}
	var parts []string
	for _, st := range []State{Outage, Degraded, Maintenance} {
		if n := count[st]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, plural(n, "day")+" "+strings.ToLower(dayWords[st])))
		}
	}
	if len(parts) == 0 {
		return "(no problems recorded)"
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

var dayWords = map[State]string{Outage: "with an outage", Degraded: "degraded", Maintenance: "with maintenance"}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func kindWord(i Incident) string {
	if i.Kind == KindMaintenance {
		return "Maintenance"
	}
	if i.ResolvedAt != nil {
		return "Resolved"
	}
	return words[i.Impact]
}

// span says when a post runs: start, then its end or resolution.
func span(i Incident) string {
	out := "From " + when(i.StartsAt)
	switch {
	case i.ResolvedAt != nil:
		out += " to " + when(*i.ResolvedAt)
	case i.EndsAt != nil:
		out += " to " + when(*i.EndsAt)
	}
	return out
}
