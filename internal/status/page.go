package status

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"html/template"
	"io"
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

// Render writes the page. signedOut shows only a request to sign in.
func Render(w io.Writer, s Status, signedOut bool) error {
	var buf bytes.Buffer
	err := page.Execute(&buf, struct {
		CSS       template.CSS
		Status    Status
		SignedOut bool
	}{template.CSS(pageCSS), s, signedOut}) //nolint:gosec // G203: our own embedded stylesheet, not input
	if err != nil {
		return err
	}
	_, err = w.Write(buf.Bytes())
	return err
}
