package ticketing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/accessrequests"
	"github.com/mchrisgm/iglu-code/internal/changes"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// detail is the part of ticket_requests that differs by kind.
type detail struct {
	Field   string          `json:"field"`
	Value   json.RawMessage `json:"value"`
	Days    int             `json:"days"`
	Mode    string          `json:"mode"`
	Kind    string          `json:"kind"`
	Files   int             `json:"files"`
	Bytes   int64           `json:"bytes"`
	Site    string          `json:"site"`
	From    string          `json:"from"`
	To      string          `json:"to"`
	Minutes int             `json:"minutes"`
	Method  string          `json:"method"`
	Target  string          `json:"target"`
	Name    string          `json:"name"`
	Groups  string          `json:"groups"`
	Barrier string          `json:"barrier"`
}

func (d detail) term() string {
	if d.Days == 1 {
		return ", for 1 day"
	}
	return fmt.Sprintf(", for %d days", d.Days)
}

func sumAccess(_ store.TicketRequestRow, d detail) string {
	return accessrequests.Summary(d.Field, d.Value) + d.term()
}

func sumData(r store.TicketRequestRow, d detail) string {
	mode := "Read"
	if d.Mode != "read" {
		mode = "Read and write"
	}
	return mode + " access to " + r.SourceName + d.term()
}

func sumDownload(r store.TicketRequestRow, d detail) string {
	switch {
	case d.Kind == "duplicate":
		return "A copy of " + r.IglooName
	case d.Kind == "work":
		return "An export of the work in " + r.IglooName
	case d.Site != "":
		return "The site " + d.Site + " from " + r.IglooName
	case d.Files == 1:
		return "1 file (" + size(d.Bytes) + ") from " + r.IglooName
	}
	return fmt.Sprintf("%d files (%s) from %s", d.Files, size(d.Bytes), r.IglooName)
}

func size(bytes int64) string {
	switch {
	case bytes < 1<<20:
		return "under 1 MB"
	case bytes < 1<<30:
		return fmt.Sprintf("%.0f MB", float64(bytes)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/(1<<30))
}

func sumTransfer(r store.TicketRequestRow, d detail) string {
	return r.IglooName + ", from " + d.From + " to " + d.To
}

func sumChange(_ store.TicketRequestRow, d detail) string {
	verb, object := changes.InWords(d.Kind, d.Method, d.Target)
	words := title(verb) + " " + object
	if d.Name != "" {
		words += ": " + d.Name
	}
	return words
}

func sumTemplate(_ store.TicketRequestRow, d detail) string {
	return d.Name + ", for " + d.Groups
}

func sumCollab(r store.TicketRequestRow, d detail) string {
	does := "to work in "
	if d.Mode == "watch" {
		does = "to watch in "
	}
	return fmt.Sprintf("%s, %s%s, for %d minutes", d.To, does, r.IglooName, d.Minutes)
}

func sumCrossing(_ store.TicketRequestRow, d detail) string { return d.Barrier + d.term() }

func sumProblem(r store.TicketRequestRow, _ detail) string {
	if r.IglooName == "" {
		return "A problem in Iglu"
	}
	return "A problem in " + r.IglooName
}

func title(word string) string {
	if word == "" {
		return ""
	}
	return strings.ToUpper(word[:1]) + word[1:]
}

func (s *Service) link(k Kind, id string) string {
	return s.BaseURL + strings.ReplaceAll(k.page, "ID", id)
}

// request reads one request. One that is gone is over.
func (s *Service) request(ctx context.Context, kind string, id pgtype.UUID) (Request, store.TicketRequestRow, error) {
	k, _ := kindOf(kind)
	r := Request{Kind: kind, ID: id.String(), Outcome: "Removed", Link: s.link(k, id.String())}
	row, err := store.New(s.pool).TicketRequest(ctx, store.TicketRequestParams{Kind: kind, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return r, row, nil
	}
	if err != nil {
		return r, row, fmt.Errorf("ticketing: read a request: %w", err)
	}
	var d detail
	if err := json.Unmarshal(row.Detail, &d); err != nil {
		return r, row, fmt.Errorf("ticketing: read a request: %w", err)
	}
	r.Summary, r.Justification = k.sum(row, d), row.Justification
	r.Requester = Requester{ID: row.RequesterID.String(), Name: row.RequesterName.String, UPN: row.RequesterUpn}
	r.Igloo, r.Source, r.Classification = row.IglooName, row.SourceName, row.Classification
	r.Outcome, r.DecidedBy, r.Comment = title(row.Outcome), row.DecidedBy, row.Note
	return r, row, nil
}
