package hosting

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/barriers"
	"github.com/mchrisgm/iglu-code/internal/store"
)

// everyone is the built-in group; sharing it says nothing about a person.
const everyone = "Everyone"

// maxAudience bounds the people and groups one site names.
const maxAudience = 100

// checkAudience checks the people and groups an iglu_users site names
// against the entitlement's audience (spec §24.3): the owner's own groups,
// the listed audience groups, or anyone who uses Iglu.
func (s *Service) checkAudience(ctx context.Context, owner string, l Limits, exposure string, a Audience) (Audience, error) {
	out := Audience{Users: dedupe(a.Users), Groups: dedupe(a.Groups)}
	if exposure != "iglu_users" {
		return Audience{Users: []string{}, Groups: []string{}}, nil
	}
	if len(out.Users)+len(out.Groups) > maxAudience {
		return Audience{}, refuse("audience", "Name at most %d people and groups. Use a group for more.", maxAudience)
	}
	users, groups, err := uuids(out.Users), uuids(out.Groups), error(nil)
	if users == nil || groups == nil {
		return Audience{}, refuse("audience", "The audience names someone Iglu does not know.")
	}
	q := store.New(store.Route(s.pool)) // in the caller's transaction, see locked
	if n, err := q.CountActiveUsersIn(ctx, users); err != nil || int(n) != len(users) {
		return Audience{}, firstErr(err, refuse("audience", "The audience names someone who does not use Iglu or is suspended."))
	}
	if n, err := q.CountGroupsIn(ctx, groups); err != nil || int(n) != len(groups) {
		return Audience{}, firstErr(err, refuse("audience", "The audience names a group that does not exist."))
	}
	var pool []string // the groups people and groups must come from
	switch l.Audience {
	case "any_user":
		return out, nil
	case "groups":
		pool = l.AudienceGroups
	default:
		mine, err := s.Groups(ctx, owner)
		if err != nil {
			return Audience{}, err
		}
		for _, g := range mine {
			if g.Name != everyone {
				pool = append(pool, g.ID)
			}
		}
	}
	for _, g := range out.Groups {
		if !slices.Contains(pool, g) {
			return Audience{}, refuse("audience", "Your policies let you share with %s only.", audienceWords[l.Audience])
		}
	}
	for _, u := range out.Users {
		theirs, err := s.Groups(ctx, u)
		if err != nil {
			return Audience{}, err
		}
		if !slices.ContainsFunc(theirs, func(g GroupRef) bool { return slices.Contains(pool, g.ID) }) {
			return Audience{}, refuse("audience", "Your policies let you share with %s only.", audienceWords[l.Audience])
		}
	}
	return out, err
}

// crossing is the refusal of an audience that reaches across a barrier.
type crossing struct {
	error
	owner, other string
}

func (c *crossing) Unwrap() error { return c.error }

// crossed records the attempt when err is a crossing. The transaction that
// refused it is over by then: it would have taken the record with it.
func (s *Service) crossed(ctx context.Context, err error) {
	var c *crossing
	if errors.As(err, &c) && s.Blocked != nil {
		s.Blocked(ctx, c.owner, c.other, barriers.SiteShare)
	}
}

// barredAdditions refuses an audience that newly names someone across an
// information barrier from the owner (spec §5.9). Those old already names
// stay: MayView refuses them, and taking them out would end the site's
// sharing when a barrier goes up. The words do not say why.
func (s *Service) barredAdditions(ctx context.Context, owner string, old store.Site, a Audience) error {
	if s.Barred == nil {
		return nil
	}
	var had Audience
	_ = json.Unmarshal(old.AudienceJson, &had) // written by check; empty for a new site
	for _, u := range a.Users {
		if slices.Contains(had.Users, u) {
			continue
		}
		barred, err := s.Barred(ctx, owner, u, old.ID.String())
		if err != nil {
			return err
		}
		if barred {
			return &crossing{refuse("audience", "The audience names someone you cannot share with."), owner, u}
		}
	}
	return nil
}

var audienceWords = map[string]string{"same_group": "people in your own groups", "groups": "the groups your policies list", "any_user": "anyone who uses Iglu"}

func dedupe(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// uuids parses ids, or returns nil if any is not one.
func uuids(ids []string) []pgtype.UUID {
	out := make([]pgtype.UUID, 0, len(ids))
	for _, id := range ids {
		var u pgtype.UUID
		if u.Scan(id) != nil {
			return nil
		}
		out = append(out, u)
	}
	return out
}

func firstErr(err, otherwise error) error {
	if err != nil {
		return err
	}
	return otherwise
}

// Candidate is a person or group an owner may name in a site's audience.
type Candidate struct{ ID, Name, Kind string }

// maxCandidates bounds one search's answers of each kind.
const maxCandidates = 20

// Candidates are the people and groups ig's owner may share its sites with
// (spec §24.3) whose names contain q, and the people and groups in named
// whoever they are, so a picker can show what a site already names.
func (s *Service) Candidates(ctx context.Context, iglooID pgtype.UUID, q string, named []string) ([]Candidate, error) {
	db := store.New(s.pool)
	ig, err := db.IglooByID(ctx, iglooID)
	if err != nil {
		return nil, err
	}
	l, err := s.limits(ctx, db, ig)
	if err != nil {
		return nil, err
	}
	all, err := db.ListGroups(ctx)
	if err != nil {
		return nil, err
	}
	var pool []string
	switch l.Audience {
	case "any_user":
	case "groups":
		pool = l.AudienceGroups
	default:
		mine, err := s.Groups(ctx, ig.OwnerID.String())
		if err != nil {
			return nil, err
		}
		for _, g := range mine {
			if g.Name != everyone {
				pool = append(pool, g.ID)
			}
		}
	}
	out := []Candidate{}
	low := strings.ToLower(q)
	for _, g := range all {
		id := g.ID.String()
		if slices.Contains(named, id) || g.Name != everyone && strings.Contains(strings.ToLower(g.Name), low) &&
			(l.Audience == "any_user" || slices.Contains(pool, id)) && len(out) < maxCandidates {
			out = append(out, Candidate{ID: id, Name: g.Name, Kind: "group"})
		}
	}
	mine, err := db.SitesOfIgloo(ctx, ig.ID)
	if err != nil {
		return nil, err
	}
	sites := make([]string, len(mine))
	for i, site := range mine {
		sites[i] = site.ID.String()
	}
	people, err := db.ListUsers(ctx, store.ListUsersParams{Everywhere: l.Audience == "any_user", Groups: uuids(pool), Status: "active", Query: q, MaxRows: maxCandidates})
	if err != nil {
		return nil, err
	}
	for _, p := range people {
		if p.ID == ig.OwnerID {
			continue
		}
		if s.Barred != nil { // hidden, not refused: finding someone is no attempt (D-228)
			if barred, err := s.Barred(ctx, ig.OwnerID.String(), p.ID.String(), sites...); err != nil {
				return nil, err
			} else if barred {
				continue
			}
		}
		out = append(out, Candidate{ID: p.ID.String(), Name: p.DisplayName, Kind: "person"})
	}
	if ids := uuids(named); len(ids) > 0 {
		// shortcut: reads every user's name; add a by-ids query past some 50,000 users.
		names, err := db.ListUserNames(ctx)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			id := n.ID.String()
			if slices.Contains(named, id) && !slices.ContainsFunc(out, func(c Candidate) bool { return c.ID == id }) {
				out = append(out, Candidate{ID: id, Name: n.DisplayName, Kind: "person"})
			}
		}
	}
	return out, nil
}
