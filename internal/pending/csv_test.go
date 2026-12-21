package pending

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestParseCSVReadsPeopleByHeader(t *testing.T) {
	rows, err := ParseCSV("\ufeffEmail, groups ,roles,active_from\nsam@firm.example,Analysts; Research ,,2027-01-06\n\"tess@firm.example\",,viewer,\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Line != 2 || !slices.Equal(rows[0].Groups, []string{"Analysts", "Research"}) || rows[0].ActiveFrom != "2027-01-06" ||
		rows[1].Email != "tess@firm.example" || !slices.Equal(rows[1].Roles, []string{"viewer"}) || rows[1].Groups != nil {
		t.Errorf("rows %+v", rows)
	}
	for text, want := range map[string]string{
		"":                      "empty",
		"name\nx":               `"name" is not a column`,
		"groups\nAnalysts":      "needs an email column",
		"email,email\na,b":      "appears twice",
		"email\n":               "nobody in it",
		"email,groups\na@b.c\n": "line 2",
		"email\n" + strings.Repeat("a@b.c\n", MaxCSVRows+1): "at most",
	} {
		_, err := ParseCSV(text)
		var p *Problem
		if !errors.As(err, &p) || !strings.Contains(p.Message, want) || p.Field != "csv" {
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
}

// Spec §4.2: the note column is the person's welcome note.
func TestParseCSVReadsNoteAsTheWelcomeNote(t *testing.T) {
	rows, err := ParseCSV("email,note,admin_note\nsam@firm.example,Welcome Sam,Ticket 12\n")
	if err != nil || rows[0].WelcomeNote != "Welcome Sam" || rows[0].Note != "Ticket 12" {
		t.Fatalf("rows %+v (%v)", rows, err)
	}
	if rows, err = ParseCSV("email,welcome_note\nsam@firm.example,Hello\n"); err != nil || rows[0].WelcomeNote != "Hello" {
		t.Errorf("alias: %+v (%v)", rows, err)
	}
	if _, err = ParseCSV("email,note,welcome_note\na@b.c,x,y\n"); err == nil {
		t.Error("both names for one column were accepted")
	}
}
