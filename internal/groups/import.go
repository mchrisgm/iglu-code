package groups

import (
	"context"
	"encoding/csv"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// ImportRow is one entry of a pasted list or a CSV file, and what becomes of it.
type ImportRow struct {
	Input  string
	Status string // ok, already_member, duplicate, not_found or ambiguous
	User   Ref    // the person it matched, when it matched one
}

// csvHeaders are the first cells that mark a CSV file's first row as a header.
var csvHeaders = []string{"upn", "email", "e-mail", "mail", "login", "user", "username", "github", "name", "member"}

// entries takes the names out of a pasted list or the first column of a CSV file.
func entries(format, text string) ([]string, error) {
	var out []string
	switch format {
	case "list":
		out = strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	case "csv":
		r := csv.NewReader(strings.NewReader(text))
		r.FieldsPerRecord = -1 // rows may differ in length; only the first column counts
		rows, err := r.ReadAll()
		if err != nil {
			return nil, &Problem{"invalid", "This is not a CSV file Iglu can read: " + strings.TrimPrefix(err.Error(), "record on ") + "."}
		}
		for i, row := range rows {
			name := strings.TrimSpace(row[0])
			if name == "" || i == 0 && slices.Contains(csvHeaders, strings.ToLower(name)) {
				continue
			}
			out = append(out, name)
		}
	default:
		return nil, &Problem{"invalid", "People are imported from a pasted list or a CSV file."}
	}
	if len(out) == 0 || len(out) > maxAtOnce {
		return nil, &Problem{"invalid", fmt.Sprintf("Add 1 to %d people at a time.", maxAtOnce)}
	}
	return out, nil
}

// Import matches the entries of a pasted list ("list") or the first column
// of a CSV file ("csv") to people by UPN, email address or GitHub login,
// whatever the case. With apply it adds those that matched to the group and
// says how many; without, it changes nothing (spec §5.1, validation preview).
func (s *Service) Import(ctx context.Context, group, actor, format, text string, expiresAt *time.Time, apply bool) ([]ImportRow, int, error) {
	if expiresAt != nil && !expiresAt.After(time.Now()) {
		return nil, 0, &Problem{"invalid", "A membership must end in the future."}
	}
	if _, _, _, err := s.find(ctx, group, true); err != nil {
		return nil, 0, err
	}
	names, err := entries(format, text)
	if err != nil {
		return nil, 0, err
	}
	lower := make([]string, len(names))
	for i, n := range names {
		lower[i] = strings.ToLower(n)
	}
	found, err := store.New(s.pool).FindUsersByNames(ctx, lower)
	if err != nil {
		return nil, 0, fmt.Errorf("groups: %w", err)
	}
	people := map[string][]Ref{}
	for _, f := range found {
		people[f.Name] = append(people[f.Name], Ref{ID: f.ID.String(), Name: f.DisplayName})
	}
	members, err := s.Members(ctx, group)
	if err != nil {
		return nil, 0, err
	}
	direct := map[string]bool{}
	for _, m := range members {
		direct[m.User.ID] = m.Direct
	}
	rows := make([]ImportRow, len(names))
	var add []string
	for i, n := range names {
		rows[i] = ImportRow{Input: n, Status: "not_found"}
		switch matched := people[lower[i]]; {
		case len(matched) > 1:
			rows[i].Status = "ambiguous"
		case len(matched) == 1:
			rows[i].User = matched[0]
			switch {
			case slices.Contains(add, matched[0].ID):
				rows[i].Status = "duplicate"
				continue
			case direct[matched[0].ID]:
				rows[i].Status = "already_member"
			default:
				rows[i].Status = "ok"
			}
			add = append(add, matched[0].ID)
		}
	}
	if !apply || len(add) == 0 {
		return rows, 0, nil
	}
	return rows, len(add), s.AddMembers(ctx, group, actor, add, expiresAt)
}
