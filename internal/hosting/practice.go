package hosting

import (
	"context"
	"regexp"
	"strings"

	"github.com/mchrisgm/iglu-code/internal/store"
)

// practiceName is the start every practice site name has and no other
// site may (spec §29.3).
const practiceName = "practice-"

var notNameChar = regexp.MustCompile(`[^a-z0-9]+`)

// PracticePrefix is the start of a person's practice site names,
// practice-<user>-, from their sign-in name (upn): the part before any @,
// in name characters, at most 12 of them.
func PracticePrefix(upn string) string {
	user, _, _ := strings.Cut(strings.ToLower(upn), "@")
	user = strings.Trim(notNameChar.ReplaceAllString(user, "-"), "-")
	if len(user) > 12 {
		user = strings.TrimRight(user[:12], "-")
	}
	if user == "" {
		user = "user"
	}
	return practiceName + user + "-"
}

// practiceProblem is why a site on ig may not have the name, by the
// practice rules, or empty: practice igloos' sites are named
// practice-<user>-<name>, and only theirs.
func practiceProblem(ctx context.Context, q *store.Queries, ig store.Igloo, name string) (string, error) {
	if !ig.Practice {
		if strings.HasPrefix(name, practiceName) {
			return "Names starting with practice- are kept for practice igloos. Choose another name.", nil
		}
		return "", nil
	}
	upn, err := q.UserPrincipalName(ctx, ig.OwnerID)
	if err != nil {
		return "", err
	}
	prefix := PracticePrefix(upn)
	if !strings.HasPrefix(name, prefix) || len(name) == len(prefix) {
		return "A practice igloo's sites are named " + prefix + "<name>.", nil
	}
	return "", nil
}
