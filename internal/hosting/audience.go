package hosting

import (
	"context"
	"regexp"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// envName is an environment variable a managed process may be given.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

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
	q := store.New(s.pool)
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
