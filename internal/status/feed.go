package status

import (
	"encoding/xml"
	"html/template"
	"io"
	"slices"
	"strings"
	"time"
)

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr,omitempty"`
}

type atomContent struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

type atomEntry struct {
	ID        string      `xml:"id"`
	Title     string      `xml:"title"`
	Updated   string      `xml:"updated"`
	Published string      `xml:"published"`
	Link      atomLink    `xml:"link"`
	Content   atomContent `xml:"content"`
}

type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Title   string      `xml:"title"`
	ID      string      `xml:"id"`
	Updated string      `xml:"updated"`
	Author  string      `xml:"author>name"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

// changed is when a post last changed: an edit or its newest update.
func changed(i Incident) time.Time {
	at := i.UpdatedAt
	for _, u := range i.Updates {
		if u.At.After(at) {
			at = u.At
		}
	}
	return at
}

// Feed writes the posts as an Atom feed (RFC 4287) that monitoring and chat
// channels can follow (spec §19.6). base is Iglu's address, such as
// https://iglu.firm.example; links point at its status page.
func Feed(w io.Writer, s Status, base string) error {
	page := strings.TrimSuffix(base, "/") + "/status"
	f := atomFeed{Title: "Iglu status", ID: page, Author: "Iglu", Updated: s.UpdatedAt.UTC().Format(time.RFC3339),
		Links: []atomLink{{Href: page}, {Href: page + "/feed.atom", Rel: "self"}}}
	posts := slices.Concat(s.Active, s.Upcoming, s.Past)
	slices.SortFunc(posts, func(a, b Incident) int { return changed(b).Compare(changed(a)) })
	if len(posts) > 0 {
		f.Updated = changed(posts[0]).UTC().Format(time.RFC3339)
	}
	for _, i := range posts {
		var body strings.Builder
		body.WriteString("<p>" + template.HTMLEscapeString(span(i)) + "</p>")
		body.WriteString(string(Markdown(i.Body)))
		for _, u := range i.Updates {
			body.WriteString("<p><strong>" + template.HTMLEscapeString(when(u.At)) + "</strong></p>")
			body.WriteString(string(Markdown(u.Body)))
		}
		f.Entries = append(f.Entries, atomEntry{
			ID: "urn:uuid:" + i.ID, Title: i.Title + " (" + kindWord(i) + ")", Link: atomLink{Href: page},
			Updated: changed(i).UTC().Format(time.RFC3339), Published: i.CreatedAt.UTC().Format(time.RFC3339),
			Content: atomContent{Type: "html", Body: body.String()},
		})
	}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	return enc.Encode(f)
}
