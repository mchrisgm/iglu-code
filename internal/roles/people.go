package roles

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Person is someone a role can be given to.
type Person struct {
	ID, Name string
	// Login is the sign-in name of their Microsoft account.
	Login string
}

// People finds up to 20 active people with a Microsoft account whose name
// or sign-in name contains query, for the "give a role" form. A query
// shorter than 2 characters finds nobody.
func (s *Service) People(ctx context.Context, query string) ([]Person, error) {
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) < 2 {
		return nil, nil
	}
	rows, err := store.New(s.pool).FindPeople(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("roles: find people: %w", err)
	}
	out := make([]Person, len(rows))
	for i, r := range rows {
		out[i] = Person{ID: r.ID.String(), Name: r.DisplayName, Login: r.Login}
	}
	return out, nil
}
