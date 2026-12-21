package learning

import (
	"encoding/json"
	"slices"
)

// Required is a tutorial a person's policies require them to pass, due a
// number of days after their first sign-in (spec §29.3, learning.required_tutorials).
type Required struct {
	ID      string `json:"id"`
	DueDays int    `json:"due_days"`
}

// RequiredOf reads the required tutorials from a person's entitlements.
func RequiredOf(f Facts) []Required {
	var out []Required
	_ = json.Unmarshal(f.Entitlements["learning.required_tutorials"], &out) // absent or empty: none
	return out
}

// PathStep is one tutorial on a first-day path, with whether it is on it
// and why.
type PathStep struct {
	ID       string
	Included bool
	Reason   string
}

// AudiencesOf is who a person is, for the tutorials written for them: their
// persona ("other" reads as analyst, the path for non-technical staff) and
// the roles they hold. Tutorials for admins and compliance are gated by the
// permissions their requires names, so they are always in.
func AudiencesOf(persona string, ownsGroups bool, permissions []string) []string {
	out := []string{"everyone", "admin", "compliance", "privacy_officer"}
	switch persona {
	case "developer":
		out = append(out, "developer")
	case "analyst", "other":
		out = append(out, "analyst")
	}
	if ownsGroups {
		out = append(out, "group_owner")
	}
	if slices.ContainsFunc(permissions, func(p string) bool {
		return p == "access_requests.decide" || p == "downloads.approve_any" || p == "changes.approve"
	}) {
		out = append(out, "approver")
	}
	return out
}

// Path is the first-day path (spec §4.2, §29.3): the tutorials a person's
// policies require first, then those their groups pin, then every other
// tutorial written for them that their entitlements offer, in learning
// order. Each tutorial appears once; one that cannot be taken is listed as
// skipped with the reason. Tutorials already passed are skipped too.
func (c Catalogue) Path(f Facts, audiences []string, pinned []PathStep, passed func(id string) bool) []PathStep {
	seen := map[string]bool{}
	var out []PathStep
	add := func(id, reason string) {
		if seen[id] {
			return
		}
		seen[id] = true
		t, ok := c[id]
		switch {
		case !ok:
			out = append(out, PathStep{ID: id, Reason: "Not in the tutorial library"})
		case !t.Offered(f):
			out = append(out, PathStep{ID: id, Reason: "Needs access this person does not have"})
		case passed(id):
			out = append(out, PathStep{ID: id, Reason: "Already passed"})
		default:
			out = append(out, PathStep{ID: id, Included: true, Reason: reason})
		}
	}
	for _, r := range RequiredOf(f) {
		add(r.ID, "Required by policy")
	}
	for _, p := range pinned {
		add(p.ID, p.Reason)
	}
	for _, id := range c.Ordered() {
		t := c[id]
		if !t.ForAudience(audiences) || !t.Offered(f) || seen[id] {
			continue
		}
		reason := "For everyone"
		if !slices.Contains(t.Audience, "everyone") {
			reason = "For what you can use"
		}
		add(id, reason)
	}
	if out == nil {
		out = []PathStep{}
	}
	return out
}
