package learning

import (
	"regexp"
	"strings"
	"sync"

	"github.com/mchrisgm/iglu-code/docs"
)

// HelpSection is one section of the user guide as the help panel shows it
// (spec §29.1): its title, the pages it is about and its markdown body, which
// the page renders as text (paragraphs, lists, **bold** and `code`), never as
// HTML.
type HelpSection struct {
	ID     string
	Title  string
	Routes []string
	Body   string
	// For is "company" or "home" when the section is for one of them alone
	// (home spec §44.3).
	For string
}

var (
	routesComment = regexp.MustCompile(`(?m)^<!--\s*routes:([^>]*)-->\s*$`)
	forComment    = regexp.MustCompile(`(?m)^<!--\s*for: (company|home)\s*-->\s*$`)
)

// Help is the embedded user guide split into its "## " sections, parsed once.
var Help = sync.OnceValue(func() []HelpSection { return parseHelp(string(docs.UserGuide)) })

// HelpOf is the guide for a company, or for one person at home.
func HelpOf(home bool) []HelpSection {
	var out []HelpSection
	for _, s := range Help() {
		if s.For == "" || (s.For == "home") == home {
			out = append(out, s)
		}
	}
	return out
}

func parseHelp(guide string) []HelpSection {
	var out []HelpSection
	chunks := strings.Split("\n"+guide, "\n## ")
	for _, chunk := range chunks[1:] {
		title, body, _ := strings.Cut(chunk, "\n")
		s := HelpSection{ID: slug(title), Title: strings.TrimSpace(title)}
		if m := routesComment.FindStringSubmatch(body); m != nil {
			s.Routes = strings.Fields(m[1])
			body = strings.Replace(body, m[0], "", 1)
		}
		if m := forComment.FindStringSubmatch(body); m != nil {
			s.For = m[1]
			body = strings.Replace(body, m[0], "", 1)
		}
		s.Body = strings.TrimSpace(body)
		out = append(out, s)
	}
	return out
}

func slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimSuffix(b.String(), "-")
}

// HelpFor is the id of the section about route: an exact route wins over the
// longest "/prefix/*" route; "" when no section names the page.
func HelpFor(sections []HelpSection, route string) string {
	best, bestLen := "", -1
	for _, s := range sections {
		for _, r := range s.Routes {
			switch {
			case r == route:
				return s.ID
			case strings.HasSuffix(r, "/*") && strings.HasPrefix(route, strings.TrimSuffix(r, "*")) && len(r) > bestLen:
				best, bestLen = s.ID, len(r)
			}
		}
	}
	return best
}
