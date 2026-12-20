package accessreviews

import (
	"testing"
	"time"
)

func TestSummarizeCountsWhatPeopleAnsweredAndWhoIsOverdue(t *testing.T) {
	due := time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC)
	applied := due.Add(time.Hour)
	c := Campaign{DueAt: due, Status: "open"}
	items := []Item{
		{SubjectType: "membership", ReviewerID: "f", ReviewerName: "Fiona Fox", Decision: "keep", DecidedBy: "f"},
		{SubjectType: "membership", ReviewerID: "f", ReviewerName: "Fiona Fox", Decision: "remove", DecidedBy: "f", AppliedAt: &applied},
		{SubjectType: "membership", ReviewerID: "f", ReviewerName: "Fiona Fox"},
		{SubjectType: "override", ReviewerPool: PoolHelpdesk},
		{SubjectType: "role_assignment", ReviewerPool: PoolAdmins, Decision: "remove", AppliedAt: &applied, ApplyError: "last admin"},
		{SubjectType: "external_member", ReviewerID: "f", ReviewerName: "Fiona Fox"},
	}

	before := Summarize(c, items, due.Add(-time.Hour))
	if before.ToDecide != 5 || before.Answered != 2 || before.CompletionPercent() != 40 || len(before.Overdue) != 0 {
		t.Fatalf("before the due date: %+v", before)
	}

	after := Summarize(c, items, due)
	if after.Kept != 1 || after.Removed != 2 || after.AutoDecided != 1 || after.Applied != 1 || after.Failed != 1 {
		t.Fatalf("counts: %+v", after)
	}
	want := []OverdueReviewer{{Name: "Admins", Items: 1}, {ID: "f", Name: "Fiona Fox", Items: 1}, {Name: "Helpdesk", Items: 1}}
	if len(after.Overdue) != len(want) {
		t.Fatalf("overdue: %+v", after.Overdue)
	}
	for i := range want {
		if after.Overdue[i] != want[i] {
			t.Fatalf("overdue[%d] = %+v, want %+v", i, after.Overdue[i], want[i])
		}
	}

	if got := Summarize(Campaign{DueAt: due}, nil, due).CompletionPercent(); got != 100 {
		t.Fatalf("an empty review is complete, got %d", got)
	}
}
