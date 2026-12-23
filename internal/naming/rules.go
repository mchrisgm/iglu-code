package naming

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// Stored is a naming rule as the catalogue keeps it.
type Stored struct {
	Rule
	ID, Name, Description string
	Version               int
	UpdatedAt             time.Time
}

// Draft is a rule as someone wants it to be.
type Draft struct {
	Rule
	Name, Description string
}

// Problem is a refusal the caller can show, with the field it is about.
type Problem struct{ Code, Message, Field string }

func (p *Problem) Error() string { return "naming: " + p.Code + ": " + p.Message }

var (
	errNotFound = &Problem{Code: "not_found", Message: "There is no naming rule with that id."}
	ruleID      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}[a-z0-9]$`)
)

// Rules reads and changes the naming rule catalogue.
type Rules struct{ pool *store.DB }

// NewRules returns Rules on pool.
func NewRules(pool *pgxpool.Pool) *Rules { return &Rules{pool: store.Route(pool)} }

// List returns every rule by name.
func (s *Rules) List(ctx context.Context) ([]Stored, error) {
	rows, err := store.New(s.pool).NamingRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("naming: rules: %w", err)
	}
	out := make([]Stored, len(rows))
	for i, r := range rows {
		out[i] = storedOf(r)
	}
	return out, nil
}

// Get returns one rule.
func (s *Rules) Get(ctx context.Context, id string) (Stored, error) {
	r, err := store.New(s.pool).NamingRule(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Stored{}, errNotFound
	}
	if err != nil {
		return Stored{}, fmt.Errorf("naming: rule: %w", err)
	}
	return storedOf(r), nil
}

// Create stores a new rule under id.
func (s *Rules) Create(ctx context.Context, id string, d Draft) (Stored, error) {
	if !ruleID.MatchString(id) {
		return Stored{}, invalid("id", "The id must be 2 to 64 lower-case letters, digits and dashes, such as quant-repos.")
	}
	d, err := checkDraft(d)
	if err != nil {
		return Stored{}, err
	}
	err = store.New(s.pool).InsertNamingRule(ctx, store.InsertNamingRuleParams{ID: id, Name: d.Name, AppliesTo: d.AppliesTo,
		Template: d.Template, AllowedPattern: d.AllowedPattern, MinLen: int32(d.MinLen), MaxLen: int32(d.MaxLen), //nolint:gosec // G115: checked to at most 100
		LetterCase: d.Case, Separator: d.Separator, ReservedWords: d.ReservedWords, Uniqueness: d.Uniqueness,
		UserEditable: d.UserEditable, Description: d.Description})
	if err != nil {
		return Stored{}, writeError(err)
	}
	return s.Get(ctx, id)
}

// Change replaces a rule with d, at the version the caller read.
func (s *Rules) Change(ctx context.Context, id string, version int, d Draft) (Stored, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return Stored{}, err
	}
	d, err := checkDraft(d)
	if err != nil {
		return Stored{}, err
	}
	_, err = store.New(s.pool).UpdateNamingRule(ctx, store.UpdateNamingRuleParams{ID: id, Name: d.Name, AppliesTo: d.AppliesTo,
		Template: d.Template, AllowedPattern: d.AllowedPattern, MinLen: int32(d.MinLen), MaxLen: int32(d.MaxLen), //nolint:gosec // G115: checked to at most 100
		LetterCase: d.Case, Separator: d.Separator, ReservedWords: d.ReservedWords, Uniqueness: d.Uniqueness,
		UserEditable: d.UserEditable, Description: d.Description,
		Version: int32(version)}) //nolint:gosec // G115: a version the caller read back, far below 2^31
	if errors.Is(err, pgx.ErrNoRows) {
		return Stored{}, &Problem{Code: "conflict", Message: "Someone else changed this naming rule. Reload it and make your change again."}
	}
	if err != nil {
		return Stored{}, writeError(err)
	}
	return s.Get(ctx, id)
}

// Delete removes a rule that no policy names.
func (s *Rules) Delete(ctx context.Context, id string) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	n, err := store.New(s.pool).DeleteNamingRule(ctx, id)
	if err != nil {
		return fmt.Errorf("naming: delete: %w", err)
	}
	if n == 0 {
		return &Problem{Code: "in_use", Message: "A policy names this rule. Take it out of every policy first."}
	}
	return nil
}

// checkDraft fills defaults and refuses a rule that could not be used.
func checkDraft(d Draft) (Draft, error) {
	if l := len([]rune(d.Name)); l < 1 || l > 100 {
		return d, invalid("name", "Give the rule a name of up to 100 characters.")
	}
	if len([]rune(d.Description)) > 500 {
		return d, invalid("description", "Keep the description to 500 characters.")
	}
	if !slices.Contains([]string{"repo", "project", "igloo", "site", "template"}, d.AppliesTo) {
		return d, invalid("applies_to", "Choose what the rule names: repo, project, igloo, site or template.")
	}
	if l := len(d.Template); l < 1 || l > 200 {
		return d, invalid("template", "Write a template of up to 200 characters.")
	}
	if _, err := Render(d.Template, Vars{Project: "p", Name: "n", User: "u", Group: "g", CostCentre: "c", Now: time.Now(), Seq: 1}); err != nil {
		return d, invalid("template", "The template cannot be used: "+strings.TrimPrefix(err.Error(), "naming: ")+".")
	}
	if d.AllowedPattern == "" {
		d.AllowedPattern = DefaultPattern
	}
	if _, err := regexp.Compile(d.AllowedPattern); err != nil || len(d.AllowedPattern) > 200 {
		return d, invalid("allowed_pattern", "The allowed pattern is not a valid regular expression of up to 200 characters.")
	}
	if d.MinLen == 0 {
		d.MinLen = 3
	}
	if d.MaxLen == 0 {
		d.MaxLen = 64
	}
	if d.MinLen < 1 || d.MaxLen < d.MinLen || d.MaxLen > 100 {
		return d, invalid("max_len", "The lengths must run from at least 1 up to at most 100.")
	}
	for field, check := range map[string]struct {
		v   *string
		def string
		ok  []string
	}{
		"case":          {&d.Case, "lower", []string{"lower", "any"}},
		"uniqueness":    {&d.Uniqueness, "provider_org", []string{"provider_org", "global"}},
		"user_editable": {&d.UserEditable, Locked, []string{Locked, Editable}},
	} {
		if *check.v == "" {
			*check.v = check.def
		}
		if !slices.Contains(check.ok, *check.v) {
			return d, invalid(field, "Choose one of: "+fmt.Sprint(check.ok))
		}
	}
	if !slices.Contains([]string{"-", "_", ".", ""}, d.Separator) {
		return d, invalid("separator", "The separator is -, _, . or nothing.")
	}
	if d.ReservedWords == nil {
		d.ReservedWords = []string{}
	}
	return d, nil
}

func invalid(field, msg string) error { return &Problem{Code: "invalid", Message: msg, Field: field} }

func writeError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		if pg.ConstraintName == "naming_rules_pkey" {
			return &Problem{Code: "id_taken", Message: "Another naming rule has that id.", Field: "id"}
		}
		return &Problem{Code: "name_taken", Message: "Another naming rule has that name.", Field: "name"}
	}
	return fmt.Errorf("naming: write: %w", err)
}

func storedOf(r store.NamingRule) Stored {
	return Stored{ID: r.ID, Name: r.Name, Description: r.Description, Version: int(r.Version), UpdatedAt: r.UpdatedAt.Time,
		Rule: Rule{AppliesTo: r.AppliesTo, Template: r.Template, AllowedPattern: r.AllowedPattern, MinLen: int(r.MinLen),
			MaxLen: int(r.MaxLen), Case: r.Case, Separator: r.Separator, ReservedWords: r.ReservedWords,
			Uniqueness: r.Uniqueness, UserEditable: r.UserEditable}}
}

// Group is a group a person is in, as {group} may name it.
type Group struct{ ID, Name, CostCentre string }

// Person gives what fills {user} and {costcentre} for a person, and their
// groups with their own groups first.
func (s *Rules) Person(ctx context.Context, userID string) (Vars, []Group, error) {
	id, err := uuid.Parse(userID)
	if err != nil {
		return Vars{}, nil, errNoPerson
	}
	q := store.New(s.pool)
	u, err := q.NamingUser(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if errors.Is(err, pgx.ErrNoRows) {
		return Vars{}, nil, errNoPerson
	}
	if err != nil {
		return Vars{}, nil, fmt.Errorf("naming: person: %w", err)
	}
	rows, err := q.NamingGroups(ctx, pgtype.UUID{Bytes: id, Valid: true})
	if err != nil {
		return Vars{}, nil, fmt.Errorf("naming: groups: %w", err)
	}
	groups := make([]Group, len(rows))
	for i, g := range rows {
		groups[i] = Group{ID: uuid.UUID(g.ID.Bytes).String(), Name: g.Name, CostCentre: g.CostCentre}
	}
	return Vars{User: ShortUser(u.Email, u.Login, u.DisplayName), CostCentre: u.CostCentre}, groups, nil
}

var errNoPerson = &Problem{Code: "not_found", Message: "There is no such person."}

// ShortUser is the short username {user} renders: the part of the email
// before the @, else the sign-in login, else the display name, in lower case
// letters and digits.
func ShortUser(email, login, display string) string {
	for _, s := range []string{email, login, display} {
		local, _, _ := strings.Cut(s, "@")
		if out := strings.Map(func(r rune) rune {
			r = unicode.ToLower(r)
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				return r
			}
			return -1
		}, ascii(local)); out != "" {
			return out
		}
	}
	return ""
}

// Taken says whether name is already in use where the rule's kind of name
// must be unique: a person's igloos, or live sites. Repository and project
// names are checked elsewhere.
func (s *Rules) Taken(ctx context.Context, appliesTo, ownerID, name string) (bool, error) {
	q := store.New(s.pool)
	switch appliesTo {
	case "igloo":
		id, err := uuid.Parse(ownerID)
		if err != nil {
			return false, errNoPerson
		}
		return q.IglooNameTaken(ctx, store.IglooNameTakenParams{OwnerID: pgtype.UUID{Bytes: id, Valid: true}, Name: name})
	case "site":
		return q.SiteNameTaken(ctx, name)
	}
	return false, nil
}

// Problem is why name follows none of the named rules of one kind, or
// empty. A person with several may follow any one, and with none any name
// will do (D-191). The names are ones people type whole, so a locked rule
// asks for the whole template and an editable one for its leading text.
func (s *Rules) Problem(ctx context.Context, ids []string, kind, owner, name string, now time.Time) (string, error) {
	first := ""
	for _, id := range ids {
		rule, err := s.Get(ctx, id)
		var gone *Problem
		if errors.As(err, &gone) || err == nil && rule.AppliesTo != kind {
			continue
		}
		if err != nil {
			return "", err
		}
		why, err := s.breaks(ctx, rule.Rule, owner, name, now)
		if err != nil || why == "" {
			return "", err
		}
		if first == "" {
			first = why
		}
	}
	return first, nil
}

// breaks is how name breaks one rule, or empty.
func (s *Rules) breaks(ctx context.Context, rule Rule, owner, name string, now time.Time) (string, error) {
	check := rule.Check
	if rule.UserEditable == Editable {
		check = rule.CheckEdited
	}
	if violations := check(name, ""); len(violations) > 0 {
		return violations[0].Message, nil
	}
	if rule.UserEditable == Editable {
		return "", nil
	}
	v, groups, err := s.Person(ctx, owner)
	if err != nil {
		return "", err
	}
	v.Now = now
	if len(groups) == 0 {
		groups = []Group{{}}
	}
	cost := v.CostCentre
	for _, g := range groups {
		v.Group, v.CostCentre = g.Name, cmp.Or(cost, g.CostCentre)
		if rule.Follows(name, v) {
			return "", nil
		}
	}
	return "Your firm names " + rule.AppliesTo + "s " + rule.Template + ". Choose a name that follows it.", nil
}
