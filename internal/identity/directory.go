package identity

import (
	"context"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Directory is what the firm's directory says about a person's place in the
// firm (spec §4). Only the company sign-in's counts. An empty field means the
// directory says nothing.
type Directory struct {
	Department string
	JobTitle   string
	CostCentre string
	// ManagerSubject is the manager's permanent account id at the provider.
	ManagerSubject string
	// UserType is Member or Guest; PrincipalName and Mail are the
	// account's UPN and primary mail. Only an invitation's claim reads
	// them (spec §4.2); they are not stored.
	UserType, PrincipalName, Mail string
}

// directoryValueMax bounds a stored directory value. Graph's own limits are
// lower; this only keeps a surprising answer from filling the table.
const directoryValueMax = 256

func directoryValue(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > directoryValueMax {
		return string(r[:directoryValueMax])
	}
	return s
}

// setDirectory stores what the directory has just said about the user who
// holds the account. Nil means the provider has no directory, so what
// another provider stored stays.
func setDirectory(ctx context.Context, q *store.Queries, provider Provider, subject string, d *Directory) error {
	if d == nil {
		return nil
	}
	return q.SetDirectory(ctx, store.SetDirectoryParams{
		Provider: string(provider), Subject: subject,
		Department: directoryValue(d.Department), JobTitle: directoryValue(d.JobTitle), CostCentre: directoryValue(d.CostCentre),
		ManagerSubject: d.ManagerSubject,
	})
}
