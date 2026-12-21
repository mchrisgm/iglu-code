package accessreviews

import (
	"sort"
	"time"
)

// Summary is what a campaign report leads with (spec §13.3): how much a
// person answered, what was removed, and who left items unanswered past the
// due date.
type Summary struct {
	// ToDecide leaves out members a linked group makes, listed for information.
	ToDecide, Answered int
	// AutoDecided followed the campaign's rule because nobody answered.
	AutoDecided, Kept, Removed int
	// Applied and Failed count removals taken away, or tried and refused.
	Applied, Failed int
	Overdue         []OverdueReviewer
}

// OverdueReviewer is a reviewer, or a pool when nobody in particular, with
// items they had not answered by the due date.
type OverdueReviewer struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Items int    `json:"items"`
}

// CompletionPercent is the share of items to decide that a person answered.
func (s Summary) CompletionPercent() int {
	if s.ToDecide == 0 {
		return 100
	}
	return s.Answered * 100 / s.ToDecide
}

// Summarize reports on a campaign's items as of now.
func Summarize(c Campaign, items []Item, now time.Time) Summary {
	var s Summary
	pastDue := !now.Before(c.DueAt) || c.Status == "closed"
	overdue := map[string]*OverdueReviewer{}
	for _, i := range items {
		if i.SubjectType == "external_member" {
			continue
		}
		s.ToDecide++
		answered := i.DecidedBy != ""
		switch {
		case answered:
			s.Answered++
		case i.Decision != "":
			s.AutoDecided++
		}
		switch i.Decision {
		case "keep":
			s.Kept++
		case "remove":
			s.Removed++
		}
		switch {
		case i.AppliedAt != nil && i.ApplyError == "":
			s.Applied++
		case i.ApplyError != "":
			s.Failed++
		}
		if answered || !pastDue {
			continue
		}
		key, name := i.ReviewerID, i.ReviewerName
		if key == "" {
			key, name = "pool:"+i.ReviewerPool, PoolName(i.ReviewerPool)
		}
		o := overdue[key]
		if o == nil {
			o = &OverdueReviewer{ID: i.ReviewerID, Name: name}
			overdue[key] = o
		}
		o.Items++
	}
	for _, o := range overdue {
		s.Overdue = append(s.Overdue, *o)
	}
	sort.Slice(s.Overdue, func(a, b int) bool {
		if s.Overdue[a].Items != s.Overdue[b].Items {
			return s.Overdue[a].Items > s.Overdue[b].Items
		}
		return s.Overdue[a].Name < s.Overdue[b].Name
	})
	return s
}

// PoolName says who decides an item left to a permission.
func PoolName(pool string) string {
	switch pool {
	case PoolHelpdesk:
		return "Helpdesk"
	case PoolAdmins:
		return "Admins"
	case PoolCompliance:
		return "Compliance"
	}
	return pool
}
