package pending

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// CSVColumns are the columns an invitation import may have (spec §4.2);
// email is required. Groups and roles are names, separated by semicolons.
// note is the welcome note the person reads (welcome_note says the same);
// admin_note is for admins only.
var CSVColumns = []string{"email", "groups", "roles", "persona", "active_from", "expires_at", "github_login", "note", "admin_note"}

// MaxCSVRows bounds one import: each row is looked up in the directory.
const MaxCSVRows = 500

// CSVRow is one person from an import, as written.
type CSVRow struct {
	Line                                               int
	Email, Persona, ActiveFrom, ExpiresAt, GitHubLogin string
	WelcomeNote, Note                                  string
	Groups, Roles                                      []string
}

// ParseCSV reads an import: a header row naming columns from CSVColumns,
// then one person per row. A broken file is a Problem; a bad value is left
// for the row's own checks.
func ParseCSV(text string) ([]CSVRow, error) {
	r := csv.NewReader(strings.NewReader(text))
	r.TrimLeadingSpace = true
	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return nil, invalid("csv", "The file is empty. Start with a header row, such as email,groups,persona.")
	}
	if err != nil {
		return nil, invalid("csv", "The file is not valid CSV: "+csvReason(err))
	}
	at := map[string]int{}
	for i, h := range header {
		h = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		if h == "welcome_note" {
			h = "note"
		}
		if !slices.Contains(CSVColumns, h) {
			return nil, invalid("csv", fmt.Sprintf("%q is not a column. Use %s.", h, strings.Join(CSVColumns, ", ")))
		}
		if _, twice := at[h]; twice {
			return nil, invalid("csv", fmt.Sprintf("The %s column appears twice.", h))
		}
		at[h] = i
	}
	if _, ok := at["email"]; !ok {
		return nil, invalid("csv", "The header row needs an email column.")
	}
	var rows []CSVRow
	for {
		record, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, invalid("csv", "The file is not valid CSV: "+csvReason(err))
		}
		if len(rows) == MaxCSVRows {
			return nil, invalid("csv", fmt.Sprintf("Import at most %d people at a time.", MaxCSVRows))
		}
		line, _ := r.FieldPos(0)
		get := func(col string) string {
			if i, ok := at[col]; ok && i < len(record) {
				return strings.TrimSpace(record[i])
			}
			return ""
		}
		rows = append(rows, CSVRow{Line: line, Email: get("email"), Persona: get("persona"), ActiveFrom: get("active_from"),
			ExpiresAt: get("expires_at"), GitHubLogin: get("github_login"), WelcomeNote: get("note"), Note: get("admin_note"),
			Groups: names(get("groups")), Roles: names(get("roles"))})
	}
	if len(rows) == 0 {
		return nil, invalid("csv", "The file has a header row but nobody in it.")
	}
	return rows, nil
}

// names splits a semicolon-separated list, dropping blanks.
func names(list string) []string {
	var out []string
	for _, n := range strings.Split(list, ";") {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// csvReason is the reader's complaint with its position, never the input.
func csvReason(err error) string {
	var pe *csv.ParseError
	if errors.As(err, &pe) {
		return fmt.Sprintf("line %d: %s", pe.Line, pe.Err)
	}
	return "it could not be read"
}
